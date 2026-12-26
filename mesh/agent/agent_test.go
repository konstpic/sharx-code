package agent

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"github.com/konstpic/sharx-code/v2/mesh/protocol"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"reflect"
	"sort"
	"strings"
	"sync/atomic"
	"testing"
)

func TestForwardRejectsInvalidPlanBeforeAnyFirewallCommand(t *testing.T) {
	for _, body := range []string{`{"rules":[{"id":"n1","source":"198.51.100.1","target":"10.203.0.2","maps":[]}]}`, `{"rules":[{"id":"n1","source":"10.203.0.2","target":"10.203.0.2","maps":[]}]}`, `{"rules":[{"id":"n1","target":"127.0.0.1","maps":[["tcp",55000,443]]}]}`, `{"rules":[{"id":"n1","target":"10.203.0.2","maps":[["tcp",55000,443],["tcp",55000,8443]]}]}`, `{"rules":[{"id":"n1;reboot","target":"10.203.0.2","maps":[]}]}`, `{"rules":[{"id":"n1","target":"10.203.0.2","maps":[["tcp",22,443]]}]}`} {
		p := filepath.Join(t.TempDir(), "rules.json")
		os.WriteFile(p, []byte(body), 0600)
		e := Forward(context.Background(), p)
		if e == nil || strings.Contains(e.Error(), "operation failed") {
			t.Fatal("validation did not precede firewall effects", e)
		}
	}
}

func TestLegacyForwardOnlyTranslatesRelayedConnections(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "rules.json")
	if err := os.WriteFile(path, []byte(`{"rules":[{"id":"n2","target":"10.203.0.2","maps":[["tcp",55702,55702],["udp",55701,443]]}]}`), 0600); err != nil {
		t.Fatal(err)
	}
	for name, body := range map[string]string{
		"iptables":         "#!/bin/sh\nexit 0\n",
		"iptables-restore": "#!/bin/sh\ncat > \"$FORWARD_TEST_RULES\"\n",
	} {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(body), 0700); err != nil {
			t.Fatal(err)
		}
	}
	out := filepath.Join(dir, "restore")
	t.Setenv("FORWARD_TEST_RULES", out)
	t.Setenv("PATH", dir+":"+os.Getenv("PATH"))
	if err := Forward(context.Background(), path); err != nil {
		t.Fatal(err)
	}
	rules, err := os.ReadFile(out)
	if err != nil {
		t.Fatal(err)
	}
	text := string(rules)
	for _, want := range []string{
		"-A SXMFWD -i sxm+ -j RETURN",
		"-A SXMFWD -d 10.203.0.0/24 -j RETURN",
		"-A SXMFWD_POST -m addrtype --src-type LOCAL -j RETURN",
		"--ctstate DNAT --ctorigdstport 55702 --ctdir ORIGINAL -d 10.203.0.2 --dport 55702 -j MASQUERADE",
		"--ctstate DNAT --ctorigdstport 55701 --ctdir ORIGINAL -d 10.203.0.2 --dport 443 -j MASQUERADE",
	} {
		if !strings.Contains(text, want) {
			t.Errorf("missing rule %q", want)
		}
	}
}

func TestPartialBootstrapPrefixCannotDeleteEstablishedLinks(t *testing.T) {
	key := base64.StdEncoding.EncodeToString(make([]byte, 32))
	nodes := map[string]protocol.Node{"n1": {Underlay: "172.30.203.11", Overlay: "10.203.0.1", Pubkey: key}, "n2": {Underlay: "172.30.203.12", Overlay: "10.203.0.2", Pubkey: key}}
	server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var q map[string]string
		json.NewDecoder(r.Body).Decode(&q)
		if q["key"] == protocol.B64(protocol.Prefix+"nodes/") {
			t.Error("agent read non-atomic node prefix")
		}
		w.Header().Set("Content-Type", "application/json")
		w.Write([]byte(`{"kvs":[]}`))
	}))
	defer server.Close()
	a := &Agent{cfg: Config{Name: "n2", Overlay: "10.203.0.2", NodesFile: filepath.Join(t.TempDir(), "nodes.json")}, nodes: nodes, store: &protocol.Store{Endpoints: []string{server.URL}, Client: server.Client()}}
	a.refresh(context.Background())
	if len(a.nodes) != 2 {
		t.Fatal("incomplete publication removed a peer")
	}
}

func TestJoiningAgentSeedsRoutesBeforeEtcdAndPreservesCachedTransit(t *testing.T) {
	dir := t.TempDir()
	logPath := filepath.Join(dir, "routes.log")
	script := `#!/bin/sh
case "$*" in
  "-j link show") echo '[]';;
  "-j route show exact 10.203.0.1/32") echo '[]';;
  "-j route show exact 10.203.0.2/32") echo '[{"dev":"sxm-n1"}]';;
  "route replace "*) echo "$*" >> "` + logPath + `";;
esac
exit 0
`
	if err := os.WriteFile(filepath.Join(dir, "ip"), []byte(script), 0700); err != nil {
		t.Fatal(err)
	}
	for _, bin := range []string{"wg", "sysctl", "iptables"} {
		if err := os.WriteFile(filepath.Join(dir, bin), []byte("#!/bin/sh\nexit 0\n"), 0700); err != nil {
			t.Fatal(err)
		}
	}
	t.Setenv("PATH", dir)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	checked := make(chan bool, 1)
	server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		raw, err := os.ReadFile(logPath)
		good := err == nil && strings.Contains(string(raw), "route replace 10.203.0.1/32 dev sxm-n1 src 10.203.0.5 metric 50") && !strings.Contains(string(raw), "route replace 10.203.0.2")
		select {
		case checked <- good:
		default:
		}
		cancel()
		w.Header().Set("Content-Type", "application/json")
		w.Write([]byte(`{"kvs":[]}`))
	}))
	defer server.Close()
	key := base64.StdEncoding.EncodeToString(make([]byte, 32))
	a := &Agent{cfg: Config{Name: "n5", Overlay: "10.203.0.5"}, nodes: map[string]protocol.Node{
		"n1": {Underlay: "172.30.203.11", Overlay: "10.203.0.1", Pubkey: key},
		"n2": {Underlay: "172.30.203.12", Overlay: "10.203.0.2", Pubkey: key},
		"n5": {Underlay: "172.30.203.15", Overlay: "10.203.0.5", Pubkey: key},
	}, endpoints: map[string]string{}, store: &protocol.Store{Endpoints: []string{server.URL}, Client: server.Client()}}
	_ = a.Round(ctx)
	select {
	case good := <-checked:
		if !good {
			t.Fatal("etcd requested before direct seed routes, or cached transit overwritten")
		}
	default:
		t.Fatal("etcd discovery was never reached")
	}
}

// Docker mounts /proc/sys read-only even with NET_ADMIN. Values which are
// already suitable must not cause a write and fail an otherwise usable mesh.
func TestSysctlDoesNotRewriteSuitableDockerDefaults(t *testing.T) {
	dir := t.TempDir()
	script := "#!/bin/sh\nif [ \"$1\" = '-n' ]; then case \"$2\" in net.ipv4.ip_forward) echo 1;; *) echo 2;; esac; exit 0; fi\nexit 1\n"
	if e := os.WriteFile(filepath.Join(dir, "sysctl"), []byte(script), 0700); e != nil {
		t.Fatal(e)
	}
	t.Setenv("PATH", dir+":"+os.Getenv("PATH"))
	if e := setSysctl(context.Background(), "net.ipv4.ip_forward", "1"); e != nil {
		t.Fatal(e)
	}
	if e := setSysctl(context.Background(), "net.ipv4.conf.sxm-n2.rp_filter", "0", "2"); e != nil {
		t.Fatal(e)
	}
	if e := setSysctl(context.Background(), "net.ipv4.conf.sxm-n2.rp_filter", "0"); e == nil {
		t.Fatal("strict unsuitable defaults were silently accepted")
	}
}

func TestProbeRetainsBothPathsForEveryExit(t *testing.T) {
	key := base64.StdEncoding.EncodeToString(make([]byte, 32))
	exits := map[string]protocol.Node{"n1": {Underlay: "192.0.2.1", Overlay: "10.203.0.1", Pubkey: key}, "n2": {Underlay: "192.0.2.2", Overlay: "10.203.0.2", Pubkey: key}}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	got, err := Probe(ctx, ProbeRequest{SNI: "fixture.example", Ports: []int{443, 8443}, Exits: exits})
	if err != nil || len(got) != 2 {
		t.Fatalf("results=%v err=%v", got, err)
	}
	for name := range exits {
		for _, kind := range []string{"direct", "wg"} {
			if r := got[name][kind]; r.Total != 6 || r.OK != 0 {
				t.Errorf("%s/%s: %+v", name, kind, r)
			}
		}
	}
}

// fakeIP replaces `ip` for one test. Exact argument strings select canned
// replies (fail strings exit 1); `ip link set sxm-* mtu N up` is applied to an
// in-memory MTU table that `ip -j link show` reports back, so a test observes
// what the agent really applied.
func fakeIP(t *testing.T, replies map[string]string, fail []string) string {
	t.Helper()
	dir := t.TempDir()
	if e := os.MkdirAll(filepath.Join(dir, "state"), 0700); e != nil {
		t.Fatal(e)
	}
	var b strings.Builder
	fmt.Fprintf(&b, "#!/bin/sh\ndir=%s/state\ncase \"$*\" in\n", dir)
	for _, args := range fail {
		fmt.Fprintf(&b, "'%s') exit 1;;\n", args)
	}
	keys := make([]string, 0, len(replies))
	for k := range replies {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	for _, args := range keys {
		fmt.Fprintf(&b, "'%s') echo '%s';;\n", args, replies[args])
	}
	b.WriteString(`"link set sxm-"*" mtu "*" up") printf '%s' "$5" > "$dir/$3";;
"-j link show")
	out=""
	for f in "$dir"/sxm-*; do
		[ -f "$f" ] || continue
		[ -z "$out" ] || out="$out,"
		read mtu < "$f"
		out="$out{\"ifname\":\"${f##*/}\",\"mtu\":$mtu}"
	done
	echo "[$out]";;
"-j route show exact "*|"-j -4 route get 1.1.1.1") echo '[]';;
"-4 route get "*|"addr replace "*|"route replace "*|"link show dev "*|"link add "*|"link del "*|"addr add "*)
	;;
*)
	echo "unexpected ip $*" >&2
	exit 1;;
esac
exit 0
`)
	if e := os.WriteFile(filepath.Join(dir, "ip"), []byte(b.String()), 0700); e != nil {
		t.Fatal(e)
	}
	for _, bin := range []string{"wg", "sysctl", "iptables", "iptables-restore"} {
		if e := os.WriteFile(filepath.Join(dir, bin), []byte("#!/bin/sh\nexit 0\n"), 0700); e != nil {
			t.Fatal(e)
		}
	}
	return dir
}

func meshNodes(peers ...string) map[string]protocol.Node {
	key := base64.StdEncoding.EncodeToString(make([]byte, 32))
	nodes := map[string]protocol.Node{}
	for i, p := range peers {
		nodes[p] = protocol.Node{Underlay: fmt.Sprintf("192.0.2.%d", i+1), Overlay: fmt.Sprintf("10.203.0.%d", i+1), Pubkey: key}
	}
	return nodes
}

// The route the kernel uses decides the link MTU: a route metric or a learned
// Packet-Too-Big exception when there is one, else the MTU of the route device.
func TestAutoLinkMTUFollowsUnderlayPathMTU(t *testing.T) {
	replies := map[string]string{
		"-j -4 route get 192.0.2.1":   `[{"dst":"192.0.2.1","gateway":"10.99.0.2","dev":"eth0","prefsrc":"10.99.0.1","flags":[],"cache":[]}]`,
		"-j link show dev eth0":       `[{"ifindex":2,"ifname":"eth0","flags":["UP"],"mtu":1500,"operstate":"UP"}]`,
		"-j -4 route get 192.0.2.2":   `[{"dst":"192.0.2.2","gateway":"10.99.0.2","dev":"eth1","prefsrc":"10.99.0.1","flags":[],"cache":[]}]`,
		"-j link show dev eth1":       `[{"ifname":"eth1","mtu":1400}]`,
		"-j -4 route get 192.0.2.3":   `[{"dst":"192.0.2.3","dev":"eth2","flags":[],"cache":[]}]`,
		"-j link show dev eth2":       `[{"ifname":"eth2","mtu":1340}]`,
		"-j -4 route get 192.0.2.4":   `[{"dst":"192.0.2.4","gateway":"10.99.0.2","dev":"eth0","prefsrc":"10.99.0.1","flags":[],"cache":[],"expires":597,"metrics":[{"mtu":1300}]}]`,
		"-j -4 route get 192.0.2.5":   `[{"dst":"192.0.2.5","dev":"eth0","flags":[],"cache":[],"metrics":[{"mtu":1396}]}]`,
		"-j -6 route get 2001:db8::1": `[{"dst":"2001:db8::1","from":"::","gateway":"2001:db8::2","dev":"eth0","prefsrc":"2001:db8::1","metric":1024,"flags":[],"pref":"medium"}]`,
		"-j -6 route get 2001:db8::2": `[{"dst":"2001:db8::2","dev":"eth0","metrics":[{"mtu":1380}]}]`,
	}
	t.Setenv("PATH", fakeIP(t, replies, []string{"-j -4 route get 192.0.2.9"}))
	for _, tc := range []struct {
		endpoint string
		want     int
	}{
		{"192.0.2.1", 1420},   // 1500 - 60 = 1440, capped
		{"192.0.2.2", 1340},   // 1400 - 60
		{"192.0.2.3", 1280},   // 1340 - 60 = 1280 exactly
		{"192.0.2.4", 1280},   // learned PTB 1300 - 60 = 1240, floored
		{"192.0.2.5", 1336},   // route metric 1396 - 60
		{"2001:db8::1", 1420}, // IPv6: 1500 - 80 = 1420 exactly
		{"2001:db8::2", 1300}, // IPv6 metric 1380 - 80
	} {
		if got, e := autoLinkMTU(context.Background(), tc.endpoint); e != nil || got != tc.want {
			t.Errorf("%s: mtu=%d err=%v, want %d", tc.endpoint, got, e, tc.want)
		}
	}
	if got, e := autoLinkMTU(context.Background(), "192.0.2.9"); e == nil || got != 0 {
		t.Fatalf("failed measurement reported mtu=%d err=%v", got, e)
	}
	if _, e := autoLinkMTU(context.Background(), "192.0.2.99"); e == nil {
		t.Fatal("a reply for another endpoint was accepted")
	}
}

func TestLinksApplyMTUToEveryPeerDevice(t *testing.T) {
	nodes := meshNodes("n1", "n2", "n3", "n4")
	replies := map[string]string{
		"-j -4 route get 192.0.2.2": `[{"dst":"192.0.2.2","dev":"eth0","prefsrc":"10.99.0.1"}]`,
		"-j link show dev eth0":     `[{"ifname":"eth0","mtu":1500}]`,
		"-j -4 route get 192.0.2.3": `[{"dst":"192.0.2.3","dev":"eth1","prefsrc":"10.99.0.1"}]`,
		"-j link show dev eth1":     `[{"ifname":"eth1","mtu":1400}]`,
	}
	bin := fakeIP(t, replies, []string{"-j -4 route get 192.0.2.4"})
	t.Setenv("PATH", bin)
	ctx := context.Background()
	for _, tc := range []struct {
		cfg  Config
		want map[string]int
	}{
		{Config{Name: "n1", Overlay: "10.203.0.1"}, map[string]int{"n2": 1280, "n3": 1280, "n4": 1280}},
		{Config{Name: "n1", Overlay: "10.203.0.1", MTU: 1360}, map[string]int{"n2": 1360, "n3": 1360, "n4": 1360}},
		{Config{Name: "n1", Overlay: "10.203.0.1", MTU: 9999}, map[string]int{"n2": 1420, "n3": 1420, "n4": 1420}},
		{Config{Name: "n1", Overlay: "10.203.0.1", MTU: 1}, map[string]int{"n2": 1280, "n3": 1280, "n4": 1280}},
		// auto: every link follows its own underlay; the configured value is ignored
		{Config{Name: "n1", Overlay: "10.203.0.1", MTU: 1300, MTUAuto: true}, map[string]int{"n2": 1420, "n3": 1340, "n4": 1280}},
	} {
		a := &Agent{cfg: tc.cfg, nodes: nodes, endpoints: map[string]string{}, sources: map[string]string{}}
		if e := a.links(ctx); e != nil {
			t.Fatalf("%+v: %v", tc.cfg, e)
		}
		if !reflect.DeepEqual(a.linkMTU, tc.want) {
			t.Errorf("%+v: applied %v, want %v", tc.cfg, a.linkMTU, tc.want)
		}
		if _, failed := a.mtuErrors["n4"]; failed != tc.cfg.MTUAuto {
			t.Errorf("%+v: measurement errors %v", tc.cfg, a.mtuErrors)
		}
		// Switching auto off retires the reason it recorded: the status must
		// not keep blaming an underlay that is no longer measured.
		if tc.cfg.MTUAuto {
			a.cfg.MTUAuto = false
			if e := a.links(ctx); e != nil {
				t.Fatal(e)
			}
			if len(a.mtuErrors) != 0 {
				t.Fatalf("measurement errors outlived auto mode: %v", a.mtuErrors)
			}
		}
	}
}

func TestRoundReportsMTUPerPeer(t *testing.T) {
	nodes := meshNodes("n1", "n2", "n3")
	replies := map[string]string{"-j -4 route get 192.0.2.2": `[{"dev":"eth0"}]`, "-j link show dev eth0": `[{"ifname":"eth0","mtu":1500}]`, "-j -4 route get 192.0.2.3": `[{"dev":"eth1"}]`, "-j link show dev eth1": `[{"ifname":"eth1","mtu":1400}]`}
	t.Setenv("PATH", fakeIP(t, replies, nil))
	dir := t.TempDir()
	a := &Agent{cfg: Config{Name: "n1", Overlay: "10.203.0.1", KeyFile: filepath.Join(dir, "wireguard.key"), NodesFile: filepath.Join(dir, "nodes.json"), MTUAuto: true}, path: filepath.Join(dir, "config.json"), nodes: nodes, trackers: map[string]*protocol.Tracker{}, graph: protocol.Graph{}, hops: map[string]string{}, loads: map[string]float64{}, endpoints: map[string]string{}, sources: map[string]string{}}
	if e := a.Round(context.Background()); e != nil {
		t.Fatal(e)
	}
	b, e := os.ReadFile(filepath.Join(dir, "status.json"))
	if e != nil {
		t.Fatal(e)
	}
	var status struct {
		MTU map[string]int `json:"mtu"`
	}
	if e = json.Unmarshal(b, &status); e != nil || !reflect.DeepEqual(status.MTU, map[string]int{"n2": 1420, "n3": 1340}) {
		t.Fatalf("status mtu=%v err=%v: %s", status.MTU, e, b)
	}
}

func TestNewClampsConfiguredMTU(t *testing.T) {
	for _, tc := range []struct {
		body string
		mtu  int
		auto bool
	}{
		{`{"name":"n1","overlay":"10.203.0.1"}`, 1280, false},
		{`{"name":"n1","overlay":"10.203.0.1","mtu":1308,"mtu_auto":true}`, 1308, true},
		{`{"name":"n1","overlay":"10.203.0.1","mtu":5000}`, 1420, false},
		{`{"name":"n1","overlay":"10.203.0.1","mtu":1}`, 1280, false},
	} {
		dir := t.TempDir()
		path := filepath.Join(dir, "config.json")
		var body map[string]any
		json.Unmarshal([]byte(tc.body), &body)
		body["key_file"], body["nodes_file"] = filepath.Join(dir, "wireguard.key"), filepath.Join(dir, "nodes.json")
		raw, _ := json.Marshal(body)
		os.WriteFile(path, raw, 0600)
		b, _ := json.Marshal(meshNodes("n1"))
		os.WriteFile(filepath.Join(dir, "nodes.json"), b, 0600)
		a, e := New(path)
		if e != nil {
			t.Fatal(e)
		}
		if a.cfg.MTU != tc.mtu || a.cfg.MTUAuto != tc.auto {
			t.Errorf("%s: mtu=%d auto=%v, want %d/%v", tc.body, a.cfg.MTU, a.cfg.MTUAuto, tc.mtu, tc.auto)
		}
	}
}

// Settings saved in the panel travel through etcd and apply on the next
// round; an unreachable etcd or a broken value keeps the seeded config.
func TestRefreshAppliesPublishedMTUSettings(t *testing.T) {
	var reply atomic.Value
	reply.Store(`{"kvs":[]}`)
	server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var q map[string]string
		json.NewDecoder(r.Body).Decode(&q)
		w.Header().Set("Content-Type", "application/json")
		body := reply.Load().(string)
		if body == "down" {
			w.WriteHeader(http.StatusServiceUnavailable)
			w.Write([]byte(`{"error":"unavailable"}`))
			return
		}
		if q["key"] == protocol.B64(protocol.SettingsKey) {
			w.Write([]byte(`{"kvs":[{"value":"` + protocol.B64(body) + `"}]}`))
			return
		}
		w.Write([]byte(`{"kvs":[]}`))
	}))
	defer server.Close()
	a := &Agent{cfg: Config{Name: "n2", Overlay: "10.203.0.2"}, nodes: meshNodes("n1", "n2"), store: &protocol.Store{Endpoints: []string{server.URL}, Client: server.Client()}}
	ctx := context.Background()
	for _, tc := range []struct {
		reply string
		mtu   int
		auto  bool
	}{
		{`{"mtu":1420,"auto":true}`, 1420, true},
		{`{"mtu":1308,"auto":false}`, 1308, false},
		{`{"mtu":100,"auto":true}`, 1308, false}, // out of range: ignored
		{`down`, 1308, false},                    // etcd unavailable: keep the current value
	} {
		reply.Store(tc.reply)
		a.refresh(ctx)
		if a.cfg.MTU != tc.mtu || a.cfg.MTUAuto != tc.auto {
			t.Errorf("%s: mtu=%d auto=%v, want %d/%v", tc.reply, a.cfg.MTU, a.cfg.MTUAuto, tc.mtu, tc.auto)
		}
	}
}

// Deleting the etcd settings key rolls the agent back to the value seeded in
// config.json: deleting /sharx-mesh/settings/main is the documented rollback,
// so the in-memory values applied from etcd must not survive the deletion.
func TestRefreshRestoresConfigMTUAfterSettingsKeyDeleted(t *testing.T) {
	var reply atomic.Value
	reply.Store(`{"kvs":[]}`)
	server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var q map[string]string
		json.NewDecoder(r.Body).Decode(&q)
		w.Header().Set("Content-Type", "application/json")
		body := reply.Load().(string)
		if body == "missing" {
			w.Write([]byte(`{"kvs":[]}`))
			return
		}
		if q["key"] == protocol.B64(protocol.SettingsKey) {
			w.Write([]byte(`{"kvs":[{"value":"` + protocol.B64(body) + `"}]}`))
			return
		}
		w.Write([]byte(`{"kvs":[]}`))
	}))
	defer server.Close()
	ctx := context.Background()
	for _, tc := range []struct {
		name      string
		seed      Config
		published string
		pubMTU    int
		pubAuto   bool
		want      map[string]int
		replies   map[string]string
	}{
		{
			name:      "fixed",
			seed:      Config{MTU: 1360},
			published: `{"mtu":1420,"auto":true}`,
			pubMTU:    1420,
			pubAuto:   true,
			want:      map[string]int{"n2": 1360, "n3": 1360},
		},
		{
			name:      "auto",
			seed:      Config{MTU: 1308, MTUAuto: true},
			published: `{"mtu":1280,"auto":false}`,
			pubMTU:    1280,
			pubAuto:   false,
			want:      map[string]int{"n2": 1420, "n3": 1340},
			replies: map[string]string{
				"-j -4 route get 192.0.2.2": `[{"dev":"eth0"}]`,
				"-j link show dev eth0":     `[{"ifname":"eth0","mtu":1500}]`,
				"-j -4 route get 192.0.2.3": `[{"dev":"eth1"}]`,
				"-j link show dev eth1":     `[{"ifname":"eth1","mtu":1400}]`,
			},
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dir := t.TempDir()
			cfg := tc.seed
			cfg.Name, cfg.Overlay = "n1", "10.203.0.1"
			cfg.KeyFile, cfg.NodesFile = filepath.Join(dir, "wireguard.key"), filepath.Join(dir, "nodes.json")
			path := filepath.Join(dir, "config.json")
			if e := Atomic(path, cfg); e != nil {
				t.Fatal(e)
			}
			nodes := meshNodes("n1", "n2", "n3")
			b, _ := json.Marshal(nodes)
			if e := os.WriteFile(cfg.NodesFile, b, 0600); e != nil {
				t.Fatal(e)
			}
			a, e := New(path)
			if e != nil {
				t.Fatal(e)
			}
			a.store = &protocol.Store{Endpoints: []string{server.URL}, Client: server.Client()}

			reply.Store(tc.published)
			a.refresh(ctx)
			if a.cfg.MTU != tc.pubMTU || a.cfg.MTUAuto != tc.pubAuto {
				t.Fatalf("published settings not applied: mtu=%d auto=%v, want %d/%v", a.cfg.MTU, a.cfg.MTUAuto, tc.pubMTU, tc.pubAuto)
			}

			reply.Store("missing")
			a.refresh(ctx)
			if a.cfg.MTU != tc.seed.MTU || a.cfg.MTUAuto != tc.seed.MTUAuto {
				t.Fatalf("deleted key: mtu=%d auto=%v, want config.json %d/%v", a.cfg.MTU, a.cfg.MTUAuto, tc.seed.MTU, tc.seed.MTUAuto)
			}
			t.Setenv("PATH", fakeIP(t, tc.replies, nil))
			if e := a.links(ctx); e != nil {
				t.Fatal(e)
			}
			if !reflect.DeepEqual(a.linkMTU, tc.want) {
				t.Fatalf("applied after deletion: %v, want %v", a.linkMTU, tc.want)
			}
		})
	}
}

// A membership update and a settings change can arrive together. Only the
// endpoint list should become persistent; MTU still falls back to the original
// config.json seed if the settings key disappears after a restart.
func TestEndpointRefreshPreservesMTUSeed(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "config.json")
	seed := Config{
		Name: "n1", Overlay: "10.203.0.1",
		KeyFile: filepath.Join(dir, "wireguard.key"), NodesFile: filepath.Join(dir, "nodes.json"),
		MTU: 1320, MTUAuto: true,
	}
	if err := Atomic(path, seed); err != nil {
		t.Fatal(err)
	}
	if err := Atomic(seed.NodesFile, meshNodes("n1", "n2")); err != nil {
		t.Fatal(err)
	}
	a, err := New(path)
	if err != nil {
		t.Fatal(err)
	}
	const endpoint = "https://10.203.0.2:2399"
	server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var q map[string]string
		if err := json.NewDecoder(r.Body).Decode(&q); err != nil {
			t.Error(err)
			return
		}
		switch q["key"] {
		case protocol.B64(protocol.SettingsKey):
			fmt.Fprintf(w, `{"kvs":[{"value":%q}]}`, protocol.B64(`{"mtu":1400,"auto":false}`))
		case protocol.B64(protocol.Prefix + "control/"):
			fmt.Fprintf(w, `{"kvs":[{"key":%q,"value":%q}]}`, protocol.B64(protocol.Prefix+"control/etcd"), protocol.B64(`{"members":[{"name":"n2","client_url":"`+endpoint+`"}]}`))
		default:
			fmt.Fprint(w, `{"kvs":[]}`)
		}
	}))
	defer server.Close()
	a.store = &protocol.Store{Endpoints: []string{server.URL}, Client: server.Client()}
	a.refresh(context.Background())
	if a.cfg.MTU != 1400 || a.cfg.MTUAuto || !reflect.DeepEqual(a.cfg.Etcd, []string{endpoint}) {
		t.Fatalf("unexpected live MTU or endpoints: %d/%t %v", a.cfg.MTU, a.cfg.MTUAuto, a.cfg.Etcd)
	}
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	var saved Config
	if err := json.Unmarshal(b, &saved); err != nil {
		t.Fatal(err)
	}
	if saved.MTU != seed.MTU || saved.MTUAuto != seed.MTUAuto || !reflect.DeepEqual(saved.Etcd, a.cfg.Etcd) {
		t.Fatalf("unexpected persisted MTU or endpoints: %d/%t %v", saved.MTU, saved.MTUAuto, saved.Etcd)
	}
}

func TestRefreshDoesNotRetryUnavailableClusterForMTU(t *testing.T) {
	var reads atomic.Int32
	server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		reads.Add(1)
		w.WriteHeader(http.StatusServiceUnavailable)
	}))
	defer server.Close()
	a := &Agent{
		cfg:   Config{MTU: 1320, MTUAuto: true},
		store: &protocol.Store{Endpoints: []string{server.URL, server.URL, server.URL}, Client: server.Client()},
	}
	a.refresh(context.Background())
	if reads.Load() != 3 || a.cfg.MTU != 1320 || !a.cfg.MTUAuto {
		t.Fatalf("unavailable cluster: %d reads, MTU %d/%t", reads.Load(), a.cfg.MTU, a.cfg.MTUAuto)
	}
}
