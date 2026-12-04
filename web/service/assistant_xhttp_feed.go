package service

import (
	"bytes"
	"encoding/json"
	"errors"
	"net"
	"net/url"
	"strings"

	"github.com/xtls/xray-core/infra/conf"
	"gorm.io/gorm"
)

var errXHTTPFeedUnsupported = errors.New("the ordinary subscription uses unsupported XHTTP client settings")

func sameFeedTransport(saved, delivered string) bool {
	switch saved {
	case "", "tcp", "raw":
		return delivered == "tcp" || delivered == "raw"
	case "xhttp", "splithttp":
		return delivered == "xhttp"
	default:
		return false
	}
}

// These optional client settings are not encoded by the panel's ordinary
// share-link generator. Do not claim to have tested a split download or custom
// headers using a single default connection.
func xhttpShareableSettings(raw string) bool {
	var stream struct {
		XHTTPSettings struct {
			DownloadSettings, H2Params, Extra map[string]json.RawMessage
			Headers                           map[string]string
		}
	}
	if json.Unmarshal([]byte(raw), &stream) != nil {
		return false
	}
	x := stream.XHTTPSettings
	if len(x.DownloadSettings) > 0 || len(x.H2Params) > 0 || len(x.Extra) > 0 {
		return false
	}
	for name := range x.Headers {
		if !strings.EqualFold(name, "host") {
			return false
		}
	}
	return true
}

// Translate only the parameters a conventional VLESS link delivers. Do not
// synthesize a separate download destination, headers, security or flow.
func xhttpSubscriptionStream(q url.Values) (map[string]any, error) {
	security := q.Get("security")
	for key, values := range q {
		if len(values) != 1 || strings.ContainsAny(values[0], "\x00\r\n") {
			return nil, errXHTTPFeedUnsupported
		}
		switch key {
		case "encryption", "type", "security", "path", "host", "mode", "extra", "x_padding_bytes":
		case "sni", "fp":
			if security != "tls" && security != "reality" {
				return nil, errXHTTPFeedUnsupported
			}
		case "pbk", "sid", "spx", "pqv":
			if security != "reality" {
				return nil, errXHTTPFeedUnsupported
			}
		case "pcs", "alpn", "vcn":
			if security != "tls" {
				return nil, errXHTTPFeedUnsupported
			}
		default:
			return nil, errXHTTPFeedUnsupported
		}
	}

	extra := make(map[string]json.RawMessage)
	if raw := q.Get("extra"); q.Has("extra") {
		if len(raw) > 8192 || json.Unmarshal([]byte(raw), &extra) != nil || extra == nil {
			return nil, errXHTTPFeedUnsupported
		}
	}
	for key, val := range extra {
		switch key {
		case "xPaddingBytes", "xPaddingObfsMode", "xPaddingKey", "xPaddingHeader", "xPaddingPlacement", "xPaddingMethod",
			"uplinkHTTPMethod", "sessionIDPlacement", "sessionIDKey", "seqPlacement", "seqKey", "uplinkDataPlacement", "uplinkDataKey",
			"uplinkChunkSize", "scMinPostsIntervalMs", "scMaxEachPostBytes", "xmux":
		default:
			return nil, errXHTTPFeedUnsupported
		}
		if string(val) == "null" {
			return nil, errXHTTPFeedUnsupported
		}
	}
	if padding := q.Get("x_padding_bytes"); padding != "" {
		if previous, ok := extra["xPaddingBytes"]; ok {
			var r conf.Int32Range
			var p conf.Int32Range
			plain, _ := json.Marshal(padding)
			if json.Unmarshal(previous, &r) != nil || json.Unmarshal(plain, &p) != nil || r != p {
				return nil, errXHTTPFeedUnsupported
			}
		} else {
			extra["xPaddingBytes"], _ = json.Marshal(padding)
		}
	}
	path := q.Get("path")
	if len(path) > 2048 || len(q.Get("host")) > 255 {
		return nil, errXHTTPFeedUnsupported
	}
	for _, k := range []string{"host", "path", "mode"} {
		extra[k], _ = json.Marshal(q.Get(k))
	}
	wire, _ := json.Marshal(extra)
	var x conf.SplitHTTPConfig
	dec := json.NewDecoder(bytes.NewReader(wire))
	dec.DisallowUnknownFields()
	if dec.Decode(&x) != nil || !boundedXHTTPOptions(x) {
		return nil, errXHTTPFeedUnsupported
	}
	if _, err := x.Build(); err != nil {
		return nil, errXHTTPFeedUnsupported
	}
	stream := map[string]any{"network": "xhttp", "xhttpSettings": json.RawMessage(wire)}
	switch security {
	case "", "none":
	case "reality":
		if q.Get("sni") == "" || q.Get("pbk") == "" || q.Get("fp") == "" {
			return nil, errXHTTPFeedUnsupported
		}
	case "tls":
		tls := map[string]any{}
		for key, field := range map[string]string{"sni": "serverName", "fp": "fingerprint", "pcs": "pinnedPeerCertSha256", "vcn": "verifyPeerCertByName"} {
			if q.Has(key) {
				tls[field] = q.Get(key)
			}
		}
		if alpn := q.Get("alpn"); alpn != "" {
			tls["alpn"] = strings.Split(alpn, ",")
		}
		wireTLS, _ := json.Marshal(tls)
		var config conf.TLSConfig
		if json.Unmarshal(wireTLS, &config) != nil {
			return nil, errXHTTPFeedUnsupported
		}
		if _, err := config.Build(); err != nil {
			return nil, errXHTTPFeedUnsupported
		}
		stream["security"], stream["tlsSettings"] = "tls", tls
	default:
		return nil, errXHTTPFeedUnsupported
	}
	return stream, nil
}

// Bound per-request buffers and connection fanout before handing the
// subscription to the short-lived client. Unsupported values are never clipped.
func boundedXHTTPOptions(x conf.SplitHTTPConfig) bool {
	return x.XPaddingBytes.From >= 0 && x.XPaddingBytes.To <= 16<<10 &&
		x.UplinkChunkSize.From >= 0 && x.UplinkChunkSize.To <= 4<<20 &&
		x.ScMaxEachPostBytes.From >= 0 && x.ScMaxEachPostBytes.To <= 4<<20 &&
		x.ScMinPostsIntervalMs.From >= 0 && x.ScMinPostsIntervalMs.To <= 60000 &&
		x.Xmux.MaxConnections.From >= 0 && x.Xmux.MaxConnections.To <= 16 &&
		x.Xmux.MaxConcurrency.From >= 0 && x.Xmux.MaxConcurrency.To <= 128
}

// Pin the destination before reading any URI from the subscription. A worker
// mapping is authoritative only in multi-node mode. Standalone XHTTP without
// an explicit published host needs a known listener or subscription domain.
func transferFeedEndpoint(db *gorm.DB, owner int, s AssistantStep, domain string) (string, int, error) {
	if s.NodeID > 0 {
		var dest struct {
			Address, PublishedAddress string
			Port, PublishedPort       int
		}
		err := db.Table("inbound_node_mappings m").Joins("JOIN nodes n ON n.id=m.node_id AND n.enable").Joins("JOIN inbounds i ON i.id=m.inbound_id AND i.enable").Where("i.id=? AND i.user_id=? AND n.id=? AND m.include_in_subscription AND i.protocol='vless'", s.InboundID, owner, s.NodeID).Select("n.address,i.port,m.published_address,m.published_port").Take(&dest).Error
		if err != nil {
			return "", 0, errIdleFeed
		}
		addr := hostNodeAddress(dest.Address)
		if dest.PublishedAddress != "" {
			addr = dest.PublishedAddress
		}
		if dest.PublishedPort > 0 {
			dest.Port = dest.PublishedPort
		}
		return addr, dest.Port, nil
	}
	var ib struct {
		Listen, StreamSettings string
		Port                   int
	}
	if err := db.Table("inbounds").Select("listen,stream_settings,port").Where("id=? AND user_id=? AND enable AND protocol='vless'", s.InboundID, owner).Take(&ib).Error; err != nil {
		return "", 0, errIdleFeed
	}
	var saved struct{ Network string }
	if json.Unmarshal([]byte(ib.StreamSettings), &saved) != nil || !sameFeedTransport(saved.Network, "xhttp") {
		return "", 0, errIdleFeed
	}
	var hosts []struct {
		Address string
		Port    int
	}
	if err := db.Table("host_inbound_mappings m").Joins("JOIN hosts h ON h.id=m.host_id").Where("m.inbound_id=? AND h.user_id=? AND h.enable AND h.address<>'' AND coalesce(h.kind,'') IN ('','legacy','address')", s.InboundID, owner).Select("DISTINCT h.address,h.port").Limit(2).Scan(&hosts).Error; err != nil || len(hosts) > 1 {
		return "", 0, errIdleFeed
	}
	if len(hosts) == 1 {
		if hosts[0].Port > 0 {
			ib.Port = hosts[0].Port
		}
		return hosts[0].Address, ib.Port, nil
	}
	if ip := net.ParseIP(ib.Listen); ip != nil && !ip.IsUnspecified() && idleFeedLocalIP(ib.Listen) {
		return ib.Listen, ib.Port, nil
	}
	if domain != "" && (ib.Listen == "" || net.ParseIP(ib.Listen).IsUnspecified()) {
		return domain, ib.Port, nil
	}
	return "", 0, errIdleFeed
}
