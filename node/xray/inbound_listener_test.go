package xray

import (
	"os"
	"path/filepath"
	"testing"

	core "github.com/konstpic/sharx-code/v2/xray"
)

func TestInboundListenerNeedsOwnedInode(t *testing.T) {
	root := t.TempDir()
	for _, d := range []string{"fd", "net"} {
		if err := os.Mkdir(filepath.Join(root, d), 0700); err != nil {
			t.Fatal(err)
		}
	}
	cfg := core.Config{InboundConfigs: []core.InboundConfig{{Tag: "user", Protocol: "vless", Port: 443, Listen: []byte(`"127.0.0.1"`)}, {Tag: "admin", Protocol: "tunnel", Port: 9000}}, API: []byte(`{"tag":"control"}`), RouterConfig: []byte(`{"rules":[{"inboundTag":["admin"],"outboundTag":"control"}]}`)}
	for _, table := range []string{"tcp", "tcp6", "udp", "udp6"} {
		row := "header\n"
		switch table {
		case "tcp":
			row += "0: 0100007F:01BB 00000000:0000 0A 0:0 00:0 0 0 0 42\n"
		case "udp":
			row += "0: 0100007F:01BB 00000000:0000 07 0:0 00:0 0 0 0 43\n"
		}
		if err := os.WriteFile(filepath.Join(root, "net", table), []byte(row), 0600); err != nil {
			t.Fatal(err)
		}
	}
	check := func(tag, config, socket, transport string) {
		t.Helper()
		want := InboundListenerStatus{ConfigStatus: config, SocketStatus: socket, Transport: transport}
		if got := inboundListenerStatus(&cfg, tag, root); got != want {
			t.Fatalf("%s: got %+v want %+v", tag, got, want)
		}
	}
	check("user", "present", "not_observed", "tcp")
	check("admin", "absent", "unknown", "")
	check("missing", "absent", "unknown", "")
	check("api", "absent", "unknown", "")
	if err := os.Symlink("socket:[42]", filepath.Join(root, "fd", "7")); err != nil {
		t.Fatal(err)
	}
	check("user", "present", "observed", "tcp")
	cfg.InboundConfigs[0].StreamSettings = []byte(`{"network":"kcp"}`)
	check("user", "present", "not_observed", "udp")
	if err := os.Symlink("socket:[43]", filepath.Join(root, "fd", "8")); err != nil {
		t.Fatal(err)
	}
	check("user", "present", "observed", "udp")
	cfg.InboundConfigs[0].Protocol = "wireguard"
	cfg.InboundConfigs[0].StreamSettings = nil
	check("user", "present", "observed", "udp")
	cfg.InboundConfigs[0].Protocol = "vless"
	cfg.InboundConfigs[0].StreamSettings = []byte(`{"network":"kcp"}`)
	cfg.InboundConfigs[0].Listen = []byte(`"127.0.0.2"`)
	check("user", "present", "not_observed", "udp")
	cfg.InboundConfigs[0].StreamSettings = []byte(`{"network":"new-transport"}`)
	check("user", "present", "unknown", "")
}
