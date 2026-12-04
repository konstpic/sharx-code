package service

import (
	"context"
	"crypto/sha256"
	"crypto/tls"
	"crypto/x509"
	"encoding/base64"
	"errors"
	"io"
	"net"
	"net/http"
	"net/url"
	"os"
	"strconv"
	"strings"
	"time"

	"github.com/konstpic/sharx-code/v2/database"
	"github.com/konstpic/sharx-code/v2/database/model"
)

type idleFeedRoute struct {
	outbound map[string]any
	digest   [32]byte
}

var errIdleFeed = errors.New("the assigned client’s ordinary subscription did not provide a unique supported VLESS route to this worker")

// Fetch the ordinary subscription from the panel's own listener, with the
// normal access checks. Use its configured virtual host for Host/TLS, while
// keeping the TCP connection local. Never log the URL, link or response body.
func readIdleFeed(ctx context.Context, owner int, s AssistantStep) (*idleFeedRoute, error) {
	db := database.GetDB().WithContext(ctx)
	var c model.ClientEntity
	if err := db.Table("client_entities c").Joins("JOIN client_inbound_mappings cm ON cm.client_id=c.id").Where("c.id=? AND c.user_id=? AND c.enable AND cm.inbound_id=?", s.ClientID, owner, s.InboundID).Select("c.id,c.uuid,c.sub_id,c.hwid_enabled").Take(&c).Error; err != nil || c.SubID == "" || c.HWIDEnabled || strings.ContainsAny(c.SubID, "/?#\\") || c.SubID == ".." || c.SubID == "." {
		return nil, errIdleFeed
	}
	var target struct {
		Address, PublishedAddress string
		Port, PublishedPort       int
	}
	if err := db.Table("inbound_node_mappings m").Joins("JOIN nodes n ON n.id=m.node_id AND n.enable").Joins("JOIN inbounds i ON i.id=m.inbound_id AND i.enable").Where("i.id=? AND i.user_id=? AND n.id=? AND i.protocol='vless'", s.InboundID, owner, s.NodeID).Select("n.address,i.port,m.published_address,m.published_port").Take(&target).Error; err != nil {
		return nil, errIdleFeed
	}
	addr := hostNodeAddress(target.Address)
	if target.PublishedAddress != "" {
		addr = target.PublishedAddress
	}
	port := target.Port
	if target.PublishedPort > 0 {
		port = target.PublishedPort
	}
	settings := SettingService{}
	on, err := settings.GetSubEnable()
	if err != nil || !on {
		return nil, errIdleFeed
	}
	listen, err := settings.GetSubListen()
	if err != nil {
		return nil, errIdleFeed
	}
	switch listen {
	case "", "0.0.0.0":
		listen = "127.0.0.1"
	case "::":
		listen = "::1"
	}
	if !idleFeedLocalIP(listen) {
		return nil, errIdleFeed
	}
	subPort, err := settings.GetSubPort()
	if err != nil || subPort < 1 || subPort > 65535 {
		return nil, errIdleFeed
	}
	endpoint := net.JoinHostPort(listen, strconv.Itoa(subPort))
	subPath, err := settings.GetSubPath()
	if err != nil {
		return nil, errIdleFeed
	}
	domain, err := settings.GetSubDomain()
	if err != nil {
		return nil, errIdleFeed
	}
	if domain == "" {
		domain = listen
		if base, err := settings.GetSubURI(); err == nil && base != "" {
			if u, e := url.Parse(base); e == nil && u.Hostname() != "" && u.User == nil {
				domain = u.Hostname()
			}
		}
	}
	cert, err := settings.GetSubCertFile()
	if err != nil {
		return nil, errIdleFeed
	}
	scheme := "http"
	if cert != "" {
		scheme = "https"
	}
	feed := url.URL{Scheme: scheme, Host: net.JoinHostPort(domain, strconv.Itoa(subPort)), Path: strings.TrimRight(subPath, "/") + "/" + c.SubID}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, feed.String(), nil)
	if err != nil {
		return nil, errIdleFeed
	}
	req.Header.Set("User-Agent", "SharX-Connection-Diagnostics")
	transport := &http.Transport{DisableKeepAlives: true, DialContext: func(ctx context.Context, network, _ string) (net.Conn, error) {
		return (&net.Dialer{}).DialContext(ctx, network, endpoint)
	}}
	if cert != "" {
		// This is the subscription listener's configured public certificate.
		// Its self-signed deployments have the same hostname verification as PKI deployments.
		pem, e := os.ReadFile(cert)
		if e != nil {
			return nil, errIdleFeed
		}
		roots, e := x509.SystemCertPool()
		if e != nil || roots == nil {
			roots = x509.NewCertPool()
		}
		if !roots.AppendCertsFromPEM(pem) {
			return nil, errIdleFeed
		}
		transport.TLSClientConfig = &tls.Config{RootCAs: roots, MinVersion: tls.VersionTLS12}
	}

	defer transport.CloseIdleConnections()
	client := &http.Client{Transport: transport, Timeout: 4 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	resp, err := client.Do(req)
	if err != nil {
		return nil, errIdleFeed
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, errIdleFeed
	}
	const limit = 1 << 20
	body, err := io.ReadAll(io.LimitReader(resp.Body, limit+1))
	if err != nil || len(body) > limit {
		return nil, errIdleFeed
	}
	return selectIdleFeedRoute(string(body), c.UUID, addr, port, feed.String())
}

func selectIdleFeedRoute(body, uuid, host string, port int, feed string) (*idleFeedRoute, error) {
	body = strings.TrimSpace(body)
	if !strings.Contains(body, "://") {
		for _, codec := range []*base64.Encoding{base64.StdEncoding, base64.RawStdEncoding, base64.URLEncoding, base64.RawURLEncoding} {
			if b, e := codec.DecodeString(body); e == nil {
				body = string(b)
				break
			}
		}
	}
	var route *idleFeedRoute
	for _, line := range strings.Split(body, "\n") {
		u, err := url.Parse(strings.TrimSpace(line))
		if err != nil || u.Scheme != "vless" || u.User == nil || u.User.Username() != uuid || uuid == "" || !strings.EqualFold(u.Hostname(), host) || u.Port() != strconv.Itoa(port) {
			continue
		}
		if route != nil {
			return nil, errIdleFeed
		}
		q, err := url.ParseQuery(u.RawQuery)
		if err != nil {
			return nil, errIdleFeed
		}
		for k, values := range q {
			switch k {
			case "type", "encryption", "security", "headerType", "flow", "sni", "pbk", "sid", "fp", "spx", "pqv":
			default:
				return nil, errIdleFeed
			}
			if len(values) != 1 {
				return nil, errIdleFeed
			}
		}
		network := q.Get("type")
		if network == "" {
			network = "tcp"
		}
		if network != "tcp" && network != "raw" || q.Get("headerType") != "" && q.Get("headerType") != "none" {
			return nil, errIdleFeed
		}
		enc := q.Get("encryption")
		if enc == "" {
			enc = "none"
		}
		settings := map[string]any{"address": u.Hostname(), "port": port, "id": uuid, "encryption": enc}
		if flow := q.Get("flow"); flow != "" {
			settings["flow"] = flow
		}
		stream := map[string]any{"network": network}
		switch q.Get("security") {
		case "", "none":
		case "reality":
			if q.Get("sni") == "" || q.Get("pbk") == "" || q.Get("fp") == "" {
				return nil, errIdleFeed
			}
			reality := map[string]string{"serverName": q.Get("sni"), "password": q.Get("pbk"), "shortId": q.Get("sid"), "fingerprint": q.Get("fp"), "spiderX": q.Get("spx")}
			if v := q.Get("pqv"); v != "" {
				reality["mldsa65Verify"] = v
			}
			stream["security"] = "reality"
			stream["realitySettings"] = reality
		default:
			return nil, errIdleFeed
		}
		// The fragment is a display name. REALITY can generate a different spider
		// path per download; the public key, transport and destination stay pinned.
		q.Del("spx")
		u.RawQuery = q.Encode()
		u.Fragment = ""
		u.RawFragment = ""
		route = &idleFeedRoute{outbound: map[string]any{"protocol": "vless", "settings": settings, "streamSettings": stream}, digest: sha256.Sum256([]byte(feed + "\x00" + u.String()))}
	}
	if route == nil {
		return nil, errIdleFeed
	}
	return route, nil
}

func idleFeedLocalIP(addr string) bool {
	ip := net.ParseIP(addr)
	if ip == nil {
		return false
	}
	if ip.IsLoopback() {
		return true
	}
	interfaces, e := net.InterfaceAddrs()
	if e != nil {
		return false
	}
	for _, iface := range interfaces {
		if subnet, ok := iface.(*net.IPNet); ok && subnet.IP.Equal(ip) {
			return true
		}
	}
	return false
}
