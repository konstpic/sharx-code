package embedded

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/konstpic/sharx-code/v2/mesh/protocol"
)

// The panel seeds the MTU into config.json, so an agent comes up with the
// right MTU before etcd is reachable; a panel without the field keeps 1280.
func TestConfigureSeedsMTUIntoAgentConfig(t *testing.T) {
	bin := t.TempDir()
	pub := base64.StdEncoding.EncodeToString(make([]byte, 32))
	for name, script := range map[string]string{"ip": "#!/bin/sh\nif [ \"$1\" = '-j' ]; then echo '[]'; fi\n", "wg": "#!/bin/sh\nprintf '%s\\n' '" + pub + "'\n"} {
		if e := os.WriteFile(filepath.Join(bin, name), []byte(script), 0700); e != nil {
			t.Fatal(e)
		}
	}
	t.Setenv("PATH", bin+":"+os.Getenv("PATH"))
	t.Setenv("SHARX_MESH_FORCE_USERSPACE", "")
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	s := &Service{dir: filepath.Join(t.TempDir(), "mesh"), ctx: ctx, cancel: cancel}
	defer s.Close()
	ca, cert, key := pki(t)
	for _, tc := range []struct {
		mtu  int
		auto bool
		want int
	}{
		{1360, false, 1360},
		{1420, true, 1420},
		{0, false, 1280}, // legacy panel: no field -> the default is written out
		{9999, false, 0}, // rejected
	} {
		setup := Setup{Name: "n1", Overlay: "10.203.0.1", Nodes: map[string]protocol.Node{"n1": {Overlay: "10.203.0.1", Underlay: "192.0.2.1", Pubkey: pub}}, Etcd: []string{"https://10.203.0.1:2399"}, MTU: tc.mtu, MTUAuto: tc.auto, CA: ca, Cert: cert, Key: key}
		e := s.configure(context.Background(), setup)
		if tc.want == 0 {
			if e == nil {
				t.Fatalf("mtu %d accepted", tc.mtu)
			}
			continue
		}
		if e != nil {
			t.Fatal(e)
		}
		raw, _ := os.ReadFile(s.path("config.json"))
		var cfg struct {
			MTU     int  `json:"mtu"`
			MTUAuto bool `json:"mtu_auto"`
		}
		if e = json.Unmarshal(raw, &cfg); e != nil || cfg.MTU != tc.want || cfg.MTUAuto != tc.auto {
			t.Fatalf("config.json %s: %+v %v", raw, cfg, e)
		}
		if strings.Contains(string(raw), "mtu_auto") != tc.auto {
			t.Fatalf("mtu_auto must only be written when enabled: %s", raw)
		}
		s.haltAgent()
	}
}
