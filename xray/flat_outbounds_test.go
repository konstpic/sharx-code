package xray

import (
	"encoding/json"
	"testing"

	"github.com/xtls/xray-core/infra/conf"
)

func TestFlatOutbounds(t *testing.T) {
	cfg := Config{OutboundConfigs: []byte(`[
 {"protocol":"vless","streamSettings":{"security":"tls","tlsSettings":{}},"settings":{"vnext":[{"address":"example.org","port":443,"users":[{"id":"12345678-1234-4234-8234-123456789abc","encryption":"none"}]}]}},
 {"protocol":"socks","settings":{"servers":[{"address":"example.org","port":1080,"users":[{"user":"a","pass":"b"}]}]}},
 {"protocol":"freedom","settings":{}}
 ]`)}
	if err := FlattenLegacyOutbounds(&cfg); err != nil {
		t.Fatal(err)
	}
	var out []conf.OutboundDetourConfig
	if err := json.Unmarshal(cfg.OutboundConfigs, &out); err != nil {
		t.Fatal(err)
	}
	for _, o := range out {
		if _, err := o.Build(); err != nil {
			t.Fatal(err)
		}
	}
	original := string(cfg.OutboundConfigs)
	if err := FlattenLegacyOutbounds(&cfg); err != nil || string(cfg.OutboundConfigs) != original {
		t.Fatal("not idempotent", err)
	}
	cfg.OutboundConfigs = []byte(`[{"protocol":"vmess","settings":{"vnext":[{},{}]}}]`)
	if FlattenLegacyOutbounds(&cfg) == nil {
		t.Fatal("would discard endpoints")
	}
}
