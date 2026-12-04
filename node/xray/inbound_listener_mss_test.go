package xray

import (
	core "github.com/konstpic/sharx-code/v2/xray"
	"testing"
)

func TestRunningListenerTCPMaxSeg(t *testing.T) {
	for _, tc := range []struct {
		raw, protocol string
		expected      int
	}{
		{`{"network":"tcp"}`, "vless", 0}, {`{"network":"raw","sockopt":{"tcpMaxSeg":1160}}`, "vless", 1160},
		{`{"network":"ws","sockopt":{"tcpMaxSeg":1160}}`, "vless", -1},
		{`{"network":"tcp","sockopt":{"tcpMaxSeg":1160}}`, "trojan", -1},
		{`{"network":"tcp","sockopt":{"tcpMaxSeg":"1160"}}`, "vless", -1},
		{`{"network":"tcp","sockopt":{"customSockopt":[{}]}}`, "vless", -1},
	} {
		cfg := core.Config{InboundConfigs: []core.InboundConfig{{Tag: "configured", Protocol: tc.protocol, StreamSettings: []byte(tc.raw)}}}
		val := runningListenerTCPMaxSeg(&cfg, "configured")
		if val == nil && tc.expected >= 0 || val != nil && *val != tc.expected {
			t.Fatal(tc, val)
		}
		if val := runningListenerTCPMaxSeg(&cfg, "absent"); val != nil {
			t.Fatal("missing tag should be unknown")
		}
		cfg.InboundConfigs = append(cfg.InboundConfigs, cfg.InboundConfigs[0])
		if v := runningListenerTCPMaxSeg(&cfg, "configured"); v != nil {
			t.Fatal("duplicate tag should be unknown")
		}
	}
}

func TestHotInboundSharesRunningProcessConfig(t *testing.T) {
	cfg := &core.Config{InboundConfigs: []core.InboundConfig{{Tag: "first", Protocol: "vless", StreamSettings: []byte(`{"network":"tcp"}`)}}}
	m := Manager{config: cfg, process: core.NewProcess(cfg)}
	if m.config != m.process.GetConfig() {
		t.Fatal("native process copied desired config")
	}
	// Manager.UpdateInbound replaces this entry only after the Xray API accepts
	// the listener. All Manager start/recovery paths pass this same pointer to NewProcess.
	m.config.InboundConfigs[0].StreamSettings = []byte(`{"network":"tcp","sockopt":{"tcpMaxSeg":1160}}`)
	v := runningListenerTCPMaxSeg(m.process.GetConfig(), "first")
	if v == nil || *v != 1160 {
		t.Fatal(v)
	}
}
