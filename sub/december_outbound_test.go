package sub

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/konstpic/sharx-code/v2/database/model"
	"github.com/xtls/xray-core/infra/conf"
)

func TestDecemberOutboundFormats(t *testing.T) {
	s := SubJsonService{}
	ib := &model.Inbound{Listen: "example.org", Port: 443, Settings: `{"method":"aes-256-gcm"}`}
	c := model.Client{ID: "12345678-1234-4234-8234-123456789abc", Email: "alice", Password: "example", Security: "auto"}
	for _, protocol := range []model.Protocol{model.Masque, model.Mixed, model.Shadowsocks, model.Trojan, model.VMESS} {
		ib.Protocol = protocol
		var raw []byte
		switch protocol {
		case model.Masque:
			raw = s.genMasque(ib, map[string]any{"security": "tls", "tlsSettings": map[string]any{"certificates": "server-only"}, "masqueSettings": map[string]any{"path": "/custom/"}}, c)
			if strings.Contains(string(raw), "server-only") || !strings.Contains(string(raw), "/custom/") || !strings.Contains(string(raw), "alice") {
				t.Fatal("wrong client transport")
			}
		case model.Mixed:
			raw = s.genMixed(ib, []byte("{}"), c)
		case model.VMESS:
			raw = s.genVnext(ib, []byte("{}"), c)
		default:
			raw = s.genServer(ib, []byte(`{"security":"tls","tlsSettings":{}}`), c)
		}
		var ob conf.OutboundDetourConfig
		if err := json.Unmarshal(raw, &ob); err != nil {
			t.Fatal(protocol, err)
		}
		if _, err := ob.Build(); err != nil {
			t.Fatal(protocol, err)
		}
	}
}
