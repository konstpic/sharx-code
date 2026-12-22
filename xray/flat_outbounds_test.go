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

func TestNovemberAndDecemberSettings(t *testing.T) {
	cfg := Config{OutboundConfigs: []byte(`[
 {"protocol":"vless","settings":{"vnext":[{"address":"127.0.0.1","port":443,"users":[{"id":"12345678-1234-4234-8234-123456789abc","encryption":"none"}]}]},"mux":{"enabled":true,"concurrency":8,"xudpConcurrency":5}},
 {"protocol":"vmess","settings":{"address":"127.0.0.1","port":443,"id":"12345678-1234-4234-8234-123456789abc","multiplex":{"maxInnerConns":200,"maxReuseTimes":15}}},
 {"protocol":"freedom","settings":{"firewall":[{"action":"block","ip":["192.0.2.0/24"]}]}},
 {"protocol":"vless","settings":{"address":"127.0.0.1","port":443},"mux":{"enabled":false}}
 ]`)}
	if err := FlattenLegacyOutbounds(&cfg); err != nil {
		t.Fatal(err)
	}
	var out []struct {
		Settings struct {
			Multiplex            *nativeMultiplex
			Firewall, FinalRules json.RawMessage
		}
		Mux muxSettings
	}
	if err := json.Unmarshal(cfg.OutboundConfigs, &out); err != nil {
		t.Fatal(err)
	}
	if m := out[0].Settings.Multiplex; m == nil || m.TCP != 128 || m.UDP != 5 || out[0].Mux.Concurrency != 8 {
		t.Fatal("old mux was not preserved")
	}
	if !out[1].Mux.Enabled || out[1].Mux.Concurrency != 200 {
		t.Fatal("missing fallback for native multiplex")
	}
	if string(out[2].Settings.FinalRules) != string(out[2].Settings.Firewall) || len(out[2].Settings.Firewall) == 0 {
		t.Fatal("missing finalRules")
	}
	if out[3].Settings.Multiplex != nil {
		t.Fatal("enabled disabled mux")
	}
}
