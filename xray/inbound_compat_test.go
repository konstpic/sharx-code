package xray

import (
	"bytes"
	"encoding/json"
	"testing"

	"github.com/xtls/xray-core/app/proxyman"
	"github.com/xtls/xray-core/infra/conf"
)

func TestInboundReceiverTransportCompatibility(t *testing.T) {
	for _, tc := range []struct {
		network, settings, modern, legacy, modernType, legacyType string
	}{
		{"tcp", `"tcpSettings":{"acceptProxyProtocol":true}`, "raw", "tcp", "raw", "tcp"},
		{"raw", `"rawSettings":{"acceptProxyProtocol":true}`, "raw", "tcp", "raw", "tcp"},
		{"xhttp", `"xhttpSettings":{"path":"/test"}`, "xhttp", "splithttp", "splithttp", "splithttp"},
		{"ws", `"wsSettings":{"path":"/test"}`, "websocket", "websocket", "websocket", "websocket"},
	} {
		t.Run(tc.network, func(t *testing.T) {
			var in conf.InboundDetourConfig
			if err := json.Unmarshal([]byte(`{"protocol":"vless","port":12345,"settings":{"clients":[],"decryption":"none"},"streamSettings":{"network":"`+tc.network+`",`+tc.settings+`}}`), &in); err != nil {
				t.Fatal(err)
			}
			cfg, err := in.Build()
			if err != nil {
				t.Fatal(err)
			}
			original, err := cfg.ReceiverSettings.GetInstance()
			if err != nil {
				t.Fatal(err)
			}
			payload := original.(*proxyman.ReceiverConfig).StreamSettings.TransportSettings[0].Settings.Value
			for _, version := range []string{"26.7.28", "26.11.9", "v26.9.9-sharx.1", "26.12.22", "v26.12.22-sharx.1", "27.1.1", "Unknown", ""} {
				wantName, wantType := tc.modern, tc.modernType
				switch version {
				case "26.7.28", "26.11.9", "v26.9.9-sharx.1":
					wantName, wantType = tc.legacy, tc.legacyType
				}
				encoded, err := inboundReceiverForVersion(cfg.ReceiverSettings, version)
				if err != nil {
					t.Fatal(err)
				}
				msg, err := encoded.GetInstance()
				if err != nil {
					t.Fatal(err)
				}
				stream := msg.(*proxyman.ReceiverConfig).StreamSettings
				tr := stream.TransportSettings[0]
				if stream.ProtocolName != wantName || tr.ProtocolName != wantName || tr.Settings.Type != "xray.transport.internet."+wantType+".Config" || !bytes.Equal(tr.Settings.Value, payload) {
					t.Errorf("%s: unexpected transport %s / %s / %s or changed settings", version, stream.ProtocolName, tr.ProtocolName, tr.Settings.Type)
				}
			}
		})
	}
}
