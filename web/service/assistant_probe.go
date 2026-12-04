package service

import (
	"context"
	"crypto/tls"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"slices"
	"strconv"
	"time"

	"github.com/google/uuid"
	"github.com/konstpic/sharx-code/v2/database/model"
	"github.com/konstpic/sharx-code/v2/xray"
)

// Exercise the actual authenticated data path. The model cannot select the HTTP destination or executable.
func assistantProbe(ctx context.Context, owner int, s AssistantStep) (time.Duration, error) {
	ib, e := (&InboundService{}).GetInbound(s.InboundID)
	if e != nil {
		return 0, errors.New("probe_assignment: could not read the assigned client and inbound")
	}
	cl, e := (&ClientService{}).GetClient(s.ClientID)
	if e != nil {
		return 0, errors.New("probe_assignment: could not read the assigned client and inbound")
	}
	if ib.UserId != owner || cl.UserId != owner || !ib.Enable || !cl.Enable || !slices.Contains(cl.InboundIds, ib.Id) {
		return 0, errors.New("probe_assignment: an enabled client and its assigned enabled inbound are required")
	}
	target := "127.0.0.1"
	multi, e := (&SettingService{}).GetMultiNodeMode()
	if e != nil {
		return 0, errors.New("probe_node: could not read panel deployment mode")
	}
	if multi {
		nodes, e := (&NodeService{}).GetNodesForInbound(ib.Id)
		if e != nil {
			return 0, errors.New("probe_node: could not read assigned nodes")
		}
		var node *model.Node
		for _, n := range nodes {
			if n.Enable && (n.Id == s.NodeID || len(nodes) == 1 && s.NodeID == 0) {
				node = n
				break
			}
		}
		if node == nil {
			return 0, errors.New("probe_node: select an enabled registered node hosting this inbound")
		}
		u, e := url.Parse(node.Address)
		if e != nil || u.Hostname() == "" {
			return 0, errors.New("probe_node: invalid registered node address")
		}
		target = u.Hostname()
	} else if s.NodeID != 0 {
		return 0, errors.New("probe_node: remote node selected in standalone mode")
	} else if ib.Listen != "" && ib.Listen != "0.0.0.0" && ib.Listen != "::" {
		target = ib.Listen
	}
	outbound, e := assistantProbeOutbound(ib, cl, target)
	if e != nil {
		return 0, fmt.Errorf("probe_config: %w", e)
	}

	local, e := net.Listen("tcp4", "127.0.0.1:0")
	if e != nil {
		return 0, errors.New("probe_local_listener: could not allocate a loopback port")
	}
	port := local.Addr().(*net.TCPAddr).Port
	_ = local.Close()
	pw := uuid.NewString()
	config := map[string]any{"log": map[string]string{"loglevel": "none"}, "inbounds": []any{map[string]any{"listen": "127.0.0.1", "port": port, "protocol": "socks", "settings": map[string]any{"auth": "password", "accounts": []any{map[string]string{"user": "probe", "pass": pw}}}}}, "outbounds": []any{outbound}}
	f, e := os.CreateTemp("", "sharx-probe-*.json")
	if e != nil {
		return 0, errors.New("probe_config_file: could not create the temporary client configuration")
	}
	defer os.Remove(f.Name())
	e = json.NewEncoder(f).Encode(config)
	ce := f.Close()
	if e != nil || ce != nil {
		return 0, errors.New("probe_config_file: could not write the temporary client configuration")
	}
	ctx, cancel := context.WithTimeout(ctx, 18*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, xray.GetBinaryPath(), "run", "-config", f.Name())
	if e = cmd.Start(); e != nil {
		return 0, errors.New("probe_process_start: could not start the installed Xray client")
	}
	finished := make(chan error, 1)
	go func() { finished <- cmd.Wait(); close(finished) }()
	defer func() { cancel(); <-finished }()
	proxyURL := &url.URL{Scheme: "socks5", Host: net.JoinHostPort("127.0.0.1", strconv.Itoa(port)), User: url.UserPassword("probe", pw)}
	tr := &http.Transport{Proxy: http.ProxyURL(proxyURL), DisableKeepAlives: true}
	defer tr.CloseIdleConnections()
	client := http.Client{Transport: tr, Timeout: 5 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	for {
		select {
		case <-ctx.Done():
		case <-finished:
			if ctx.Err() == nil {
				return 0, errors.New("probe_process_exit: the local Xray client exited before the HTTPS check completed")
			}
		case <-time.After(300 * time.Millisecond):
			started := time.Now()
			retry, err := assistantProbeHTTPS(ctx, &client)
			if err != nil {
				return 0, err
			}
			if !retry {
				return time.Since(started), nil
			}
			continue
		}
		if errors.Is(ctx.Err(), context.Canceled) {
			return 0, errors.New("probe_canceled: check canceled before receiving HTTPS 204")
		}
		return 0, errors.New("probe_timeout: no HTTPS response before the check deadline")
	}
}

// A transient SOCKS or network error can occur while the local process is starting.
// Discard transport errors: they can contain credentials, certificate names and addresses.
func assistantProbeHTTPS(ctx context.Context, client *http.Client) (retry bool, err error) {
	req, _ := http.NewRequestWithContext(ctx, http.MethodGet, "https://www.gstatic.com/generate_204", nil)
	resp, err := client.Do(req)
	if err != nil {
		var certErr *tls.CertificateVerificationError
		if errors.As(err, &certErr) {
			return false, errors.New("probe_tls: could not verify the HTTPS endpoint certificate")
		}
		return true, nil
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusNoContent {
		return false, fmt.Errorf("probe_http_status: HTTPS endpoint returned %d (expected 204)", resp.StatusCode)
	}
	return false, nil
}

func assistantProbeOutbound(ib *model.Inbound, cl *model.ClientEntity, target string) (map[string]any, error) {
	var stream struct {
		Network, Security string
		RealitySettings   struct {
			ServerNames, ShortIDs []string
			Settings              struct{ PublicKey, Fingerprint, SpiderX, Mldsa65Verify string }
		}
	}
	var cfg struct{ Method, Password, Encryption string }
	if json.Unmarshal([]byte(ib.Settings), &cfg) != nil || json.Unmarshal([]byte(ib.StreamSettings), &stream) != nil {
		return nil, errors.New("Invalid saved transport settings")
	}
	if stream.Network != "tcp" && stream.Network != "raw" {
		return nil, errors.New("This transport requires a different client probe")
	}
	settings := map[string]any{"address": target, "port": ib.Port}
	outbound := map[string]any{"protocol": ib.Protocol, "settings": settings}
	switch stream.Security {
	case "", "none":
	case "reality":
		r := stream.RealitySettings
		if ib.Protocol != model.VLESS || len(r.ServerNames) == 0 || r.ServerNames[0] == "" || len(r.ShortIDs) == 0 || r.Settings.PublicKey == "" || r.Settings.Fingerprint == "" {
			return nil, errors.New("Incomplete saved VLESS REALITY client settings")
		}
		reality := map[string]any{"serverName": r.ServerNames[0], "password": r.Settings.PublicKey, "shortId": r.ShortIDs[0], "fingerprint": r.Settings.Fingerprint, "spiderX": r.Settings.SpiderX}
		if r.Settings.Mldsa65Verify != "" {
			reality["mldsa65Verify"] = r.Settings.Mldsa65Verify
		}
		outbound["streamSettings"] = map[string]any{"network": stream.Network, "security": stream.Security, "realitySettings": reality}
	default:
		return nil, errors.New("This transport requires a different client probe")
	}
	switch ib.Protocol {
	case model.VLESS:
		settings["id"], settings["encryption"] = cl.UUID, cfg.Encryption
		if flow := VLESSEffectiveFlow(ib.Settings, ib.StreamSettings, ib.Protocol); flow != "" {
			settings["flow"] = flow
		}
	case model.Shadowsocks:
		if cfg.Method != assistantSS {
			return nil, errors.New("This cipher requires a different client probe")
		}
		outbound["settings"] = map[string]any{"servers": []any{map[string]any{"address": target, "port": ib.Port, "method": cfg.Method, "password": cfg.Password + ":" + cl.Password}}}
	default:
		return nil, errors.New("This protocol requires a different client probe")
	}
	return outbound, nil
}
