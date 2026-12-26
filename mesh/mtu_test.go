package mesh

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/konstpic/sharx-code/v2/mesh/embedded"
	"github.com/konstpic/sharx-code/v2/mesh/protocol"
)

// The bound that matters is the path the exit uses towards each entry: its
// own device, plus the transit device when the entry is reached through one.
func TestRelayPathMTUIsTheMinimumAlongTheExitPath(t *testing.T) {
	obs := map[string]protocol.Observation{
		"x":  {MTU: map[string]int{"e1": 1420, "t": 1420, "e2": 1420}},
		"t":  {MTU: map[string]int{"e1": 1400}},
		"e2": {MTU: map[string]int{"x": 1280}},
	}
	routes := map[string]map[string]string{"x": {"e1": "t", "e2": ""}}
	entries := []string{"e1", "e2"}
	if mtu, unknown := RelayPathMTU("x", entries, routes, obs); mtu != 1400 || len(unknown) != 0 {
		t.Fatalf("direct and transit: %d %v", mtu, unknown)
	}
	obs["x"].MTU["t"] = 1300
	if mtu, unknown := RelayPathMTU("x", entries, routes, obs); mtu != 1300 || len(unknown) != 0 {
		t.Fatalf("exit -> transit device is the smallest: %d %v", mtu, unknown)
	}
	obs["x"].MTU["t"] = 1420
	obs["t"].MTU["e1"] = 1281
	if mtu, _ := RelayPathMTU("x", entries, routes, obs); mtu != 1281 {
		t.Fatalf("transit -> entry device is the smallest: %d", mtu)
	}
	// A device nobody reports (an image without the MTU settings) is the default.
	delete(obs["t"].MTU, "e1")
	if mtu, unknown := RelayPathMTU("x", entries, routes, obs); mtu != 1280 || strings.Join(unknown, ",") != "t -> e1" {
		t.Fatalf("unreported device: %d %v", mtu, unknown)
	}
	// The reply direction (entry -> exit) does not bound the exit's packets.
	if mtu, unknown := RelayPathMTU("x", []string{"e2"}, routes, obs); mtu != 1420 || len(unknown) != 0 {
		t.Fatalf("direct entry: %d %v", mtu, unknown)
	}
	if mtu, unknown := RelayPathMTU("x", nil, routes, obs); mtu != 0 || unknown == nil || len(unknown) != 0 {
		t.Fatalf("no entry: %d %v", mtu, unknown)
	}
}

func TestRelayMTUWarningStartsBelowTheFirstQUICPacket(t *testing.T) {
	if w := RelayMTUWarning(1307, true); !strings.Contains(w, "1307 < 1308") || !strings.Contains(w, "26.11.9") || !strings.Contains(w, "авто-MTU") {
		t.Fatalf("1307 must warn: %q", w)
	}
	for _, tc := range []struct {
		mtu int
		udp bool
	}{{1308, true}, {1420, true}, {1280, false}, {0, true}} {
		if w := RelayMTUWarning(tc.mtu, tc.udp); w != "" {
			t.Errorf("%d/%v: unexpected warning %q", tc.mtu, tc.udp, w)
		}
	}
}

func TestRelayScopeDecidesWhetherUDPIsRelayed(t *testing.T) {
	hosts := []Host{
		{InboundID: 3, Enabled: true, Eligible: true, Nodes: []string{"node-7"}, UDP: true},
		{InboundID: 4, Enabled: true, Eligible: true, Nodes: []string{"node-7"}, UDP: false},
		{InboundID: 5, Enabled: true, Eligible: true, Nodes: []string{"node-9"}, UDP: true},
	}
	if relayCarriesUDP(&RelayState{On: true, Scope: []int{4}}, "node-7", "", hosts) {
		t.Fatal("scoped relay to a TCP-only inbound warned")
	}
	if !relayCarriesUDP(&RelayState{On: true, Scope: []int{4, 3}}, "node-7", "", hosts) {
		t.Fatal("scoped relay with a UDP inbound did not warn")
	}
	if !relayCarriesUDP(&RelayState{On: true}, "node-7", "", hosts) {
		t.Fatal("legacy scope-less relay must consider every eligible host of the exit")
	}
	if relayCarriesUDP(&RelayState{On: true}, "node-9", "", hosts) && len(relayInbounds(&RelayState{}, "node-9", "", hosts)) != 1 {
		t.Fatal("another exit's hosts leaked into the scope")
	}
	if got := relayInbounds(&RelayState{On: true, Scope: []int{9, 3}}, "node-7", "", hosts); len(got) != 2 || got[0] != 3 {
		t.Fatalf("scope ids: %v", got)
	}
	// A legacy host already at the relay address is not relayed (PlanEnable
	// skips it), so its UDP transport must not raise a false warning.
	atRelay := append(append([]Host{}, hosts...), Host{InboundID: 6, Address: "198.51.100.77", Enabled: true, Eligible: true, Nodes: []string{"node-7"}, UDP: true})
	if relayCarriesUDP(&RelayState{On: true}, "node-7", "198.51.100.77", atRelay) != relayCarriesUDP(&RelayState{On: true}, "node-7", "", hosts) {
		t.Fatal("a host at the relay address leaked into the legacy scope")
	}
	if got := relayInbounds(&RelayState{On: true}, "node-7", "198.51.100.77", []Host{{InboundID: 6, Address: "198.51.100.77", Enabled: true, Eligible: true, Nodes: []string{"node-7"}}}); len(got) != 0 {
		t.Fatalf("a legacy host at the relay address was counted: %v", got)
	}
}

// The live channel to the agents is etcd: the key is written when the stored
// value differs from the settings, and not written when it already matches.
func TestMTUSettingsReachEtcdOnlyWhenChanged(t *testing.T) {
	var mu sync.Mutex
	var puts []string
	server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var q struct {
			Value string `json:"value"`
		}
		json.NewDecoder(r.Body).Decode(&q)
		if r.URL.Path == "/v3/kv/put" {
			v, _ := base64.StdEncoding.DecodeString(q.Value)
			mu.Lock()
			puts = append(puts, string(v))
			mu.Unlock()
		}
		w.Header().Set("Content-Type", "application/json")
		w.Write([]byte(`{}`))
	}))
	defer server.Close()
	s := &protocol.Store{Endpoints: []string{server.URL}, Client: server.Client()}
	c := &Controller{dir: t.TempDir(), settings: Settings{MTU: 1420, MTUAuto: true}}
	ctx := context.Background()
	count := func() int {
		mu.Lock()
		defer mu.Unlock()
		return len(puts)
	}
	if e := c.publishMTUSettings(ctx, s, nil); e != nil || count() != 1 || puts[0] != `{"mtu":1420,"auto":true}` {
		t.Fatalf("first publication: %v %q", e, puts)
	}
	published, _ := json.Marshal(protocol.MTUSettings{MTU: 1420, Auto: true})
	if e := c.publishMTUSettings(ctx, s, published); e != nil || count() != 1 {
		t.Fatalf("unchanged settings were rewritten: %v count=%d", e, count())
	}
	// A stored value that drifted (lost key, another panel) is restored to the settings.
	if e := c.publishMTUSettings(ctx, s, json.RawMessage(`{"mtu":1280,"auto":false}`)); e != nil || count() != 2 || puts[1] != `{"mtu":1420,"auto":true}` {
		t.Fatalf("drifted stored value was not restored: %v %q", e, puts)
	}
	// An unset configured MTU is the default, never 0 or auto.
	c.settings = Settings{}
	if e := c.publishMTUSettings(ctx, s, published); e != nil || count() != 3 || puts[2] != `{"mtu":1280,"auto":false}` {
		t.Fatalf("default settings: %v %q", e, puts)
	}
	if e := c.publishMTUSettings(ctx, s, json.RawMessage(`not json`)); e != nil || count() != 4 {
		t.Fatalf("unreadable stored value must be rewritten: %v count=%d", e, count())
	}
}

// fakeEtcd is the mesh etcd as the controller reaches it: through the etcd-proxy
// of embedded agents, behind the panel bridge. An in-memory KV store that also
// answers the member list and the host lookup the cycle makes.
type fakeEtcd struct {
	t       *testing.T
	members []EtcdMember
	// failPut is the key whose writes are rejected.
	failPut string
	mu      sync.Mutex
	kv      map[string]string
	// puts holds every accepted write as "key=value", in order.
	puts []string
}

func (f *fakeEtcd) call(_ context.Context, action string, raw json.RawMessage) (any, error) {
	switch action {
	case "ports":
		return []int{}, nil
	case "hosts":
		return []Host{}, nil
	case "mesh-agent":
	default:
		return nil, fmt.Errorf("unexpected action %s", action)
	}
	var q struct {
		Operation string          `json:"operation"`
		Data      json.RawMessage `json:"data"`
	}
	if e := json.Unmarshal(raw, &q); e != nil {
		return nil, e
	}
	if q.Operation != "etcd-proxy" {
		return nil, protocol.ErrUnknownOperation
	}
	var p embedded.Proxy
	if e := json.Unmarshal(q.Data, &p); e != nil {
		return nil, e
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	switch p.Path {
	case "/v3/cluster/member/list":
		return map[string]any{"members": f.members}, nil
	case "/v3/maintenance/status":
		return map[string]any{}, nil
	case "/v3/kv/put":
		var r struct{ Key, Value string }
		if e := json.Unmarshal(p.Body, &r); e != nil {
			return nil, e
		}
		key, e := base64.StdEncoding.DecodeString(r.Key)
		if e != nil {
			return nil, e
		}
		if string(key) == f.failPut {
			return nil, errors.New("etcd put rejected")
		}
		value, _ := base64.StdEncoding.DecodeString(r.Value)
		f.kv[string(key)] = string(value)
		f.puts = append(f.puts, string(key)+"="+string(value))
		return map[string]any{}, nil
	case "/v3/kv/range":
		var r struct{ Key, RangeEnd string }
		if e := json.Unmarshal(p.Body, &r); e != nil {
			return nil, e
		}
		from, e := base64.StdEncoding.DecodeString(r.Key)
		if e != nil {
			return nil, e
		}
		to, _ := base64.StdEncoding.DecodeString(r.RangeEnd)
		kvs := []map[string]string{}
		for k, v := range f.kv {
			if k >= string(from) && (len(to) == 0 || k < string(to)) {
				kvs = append(kvs, map[string]string{"key": protocol.B64(k), "value": protocol.B64(v)})
			}
		}
		return map[string]any{"kvs": kvs}, nil
	}
	return map[string]any{}, nil
}

func (f *fakeEtcd) get(key string) (string, bool) {
	f.mu.Lock()
	defer f.mu.Unlock()
	v, ok := f.kv[key]
	return v, ok
}

// writes counts the accepted writes of the MTU settings key.
func (f *fakeEtcd) writes() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	n := 0
	for _, p := range f.puts {
		if strings.HasPrefix(p, protocol.SettingsKey+"=") {
			n++
		}
	}
	return n
}

func mtuEvents(c *Controller) int {
	n := 0
	for _, e := range c.events {
		if strings.HasPrefix(e.Msg, "MTU mesh") {
			n++
		}
	}
	return n
}

// enroll, relay and membership flows republish the registry. The agents learn
// the etcd member list from that registry: a bootstrap only caches the list on
// the panel, so this write is what brings a lost key back.
func TestPublishRegistryRestoresEtcdMembershipKey(t *testing.T) {
	c := testController(t)
	addEmbedded(t, c, "n1", 1, true)
	addEmbedded(t, c, "n2", 2, true)
	f := &fakeEtcd{t: t, members: embeddedMembers([]string{"n1", "n2"}), kv: map[string]string{}}
	c.bridge = f.call
	key := protocol.Prefix + "control/etcd"
	members := func() []Member {
		raw, ok := f.get(key)
		var got struct {
			Members []Member `json:"members"`
		}
		if !ok || json.Unmarshal([]byte(raw), &got) != nil {
			t.Fatalf("etcd member list is missing from etcd: %q", raw)
		}
		return got.Members
	}
	// The key is gone: deleted by hand, or never written by an older panel.
	if e := c.publishRegistry(); e != nil {
		t.Fatal(e)
	}
	if got := members(); !reflect.DeepEqual(got, c.members) {
		t.Fatalf("member list not restored: %+v", got)
	}
	if _, ok := f.get(protocol.Prefix + "registry"); !ok {
		t.Fatal("registry key missing")
	}
	delete(f.kv, key)
	if e := c.publishRegistry(); e != nil {
		t.Fatal(e)
	}
	if len(members()) != 2 {
		t.Fatal("a lost member list was not restored by the next publication")
	}
	// A membership change reaches the agents through the same key.
	c.members = c.members[:1]
	if e := c.publishRegistry(); e != nil {
		t.Fatal(e)
	}
	if got := members(); len(got) != 1 || got[0].Name != "n1" {
		t.Fatalf("stale member list: %+v", got)
	}
}

// The MTU settings are mirrored on the way: a failure of that mirror must not
// fail enroll, relay or membership, and must not flood the journal either.
func TestPublishRegistrySurvivesFailedMTUSync(t *testing.T) {
	c := testController(t)
	addEmbedded(t, c, "n1", 1, true)
	f := &fakeEtcd{t: t, members: embeddedMembers([]string{"n1"}), kv: map[string]string{}, failPut: protocol.SettingsKey}
	c.bridge = f.call
	c.settings = Settings{MTU: 1420, MTUAuto: true}
	for i := 0; i < 3; i++ {
		if e := c.publishRegistry(); e != nil {
			t.Fatalf("a failed MTU mirror failed the registry publication: %v", e)
		}
	}
	for _, key := range []string{"registry", "control/etcd"} {
		if _, ok := f.get(protocol.Prefix + key); !ok {
			t.Fatalf("%s was not written after the MTU mirror failed", key)
		}
	}
	// One journal line for one failure that every publication meets again.
	if n := mtuEvents(c); n != 1 {
		t.Fatalf("journal lines for one repeated failure: %d", n)
	}
	if _, ok := f.get(protocol.SettingsKey); ok {
		t.Fatal("rejected write reached etcd")
	}
	// etcd accepts again: the key arrives and the failure is forgotten.
	f.failPut = ""
	if e := c.publishRegistry(); e != nil {
		t.Fatal(e)
	}
	if got, _ := f.get(protocol.SettingsKey); got != `{"mtu":1420,"auto":true}` || c.mtuSyncError != "" {
		t.Fatalf("settings not mirrored after recovery: %q %q", got, c.mtuSyncError)
	}
	// The same failure after a quiet round is a new one.
	f.failPut = protocol.SettingsKey
	c.settings = Settings{MTU: 1360}
	if e := c.publishRegistry(); e != nil {
		t.Fatal(e)
	}
	if n := mtuEvents(c); n != 2 {
		t.Fatalf("a failure that returned was not reported: %d", n)
	}
}

// A setting saved in the panel reaches the agents through the cycle, not
// only through the flows that republish the registry (enroll, relay,
// membership): those run rarely, the cycle is what carries a change.
func TestCyclePublishesMTUSettings(t *testing.T) {
	c := testController(t)
	addEmbedded(t, c, "n1", 1, true)
	f := &fakeEtcd{t: t, members: embeddedMembers([]string{"n1"}), kv: map[string]string{}}
	c.bridge = f.call
	c.settings = Settings{MTU: 1420, MTUAuto: true}
	c.cycle()
	if got, _ := f.get(protocol.SettingsKey); got != `{"mtu":1420,"auto":true}` {
		t.Fatalf("the cycle did not publish the settings: %q", got)
	}
	// An unchanged setting writes nothing.
	n := f.writes()
	c.cycle()
	if f.writes() != n {
		t.Fatalf("unchanged settings were rewritten: %v", f.puts)
	}
	// A key lost while the panel keeps running is restored by the next cycle.
	delete(f.kv, protocol.SettingsKey)
	c.cycle()
	if got, _ := f.get(protocol.SettingsKey); got != `{"mtu":1420,"auto":true}` {
		t.Fatalf("a lost settings key was not restored: %q", got)
	}
	// A change that etcd refuses is reported once, not once per round.
	f.failPut = protocol.SettingsKey
	c.settings = Settings{MTU: 1360}
	for i := 0; i < 3; i++ {
		c.cycle()
	}
	if n := mtuEvents(c); n != 1 {
		t.Fatalf("journal lines for one repeated failure: %d", n)
	}
	if got, _ := f.get(protocol.SettingsKey); got != `{"mtu":1420,"auto":true}` {
		t.Fatalf("rejected write reached etcd: %q", got)
	}
}

func TestControllerViewExposesMTU(t *testing.T) {
	hosts := []Host{{InboundID: 3, Enabled: true, Eligible: true, Nodes: []string{"node-7"}, UDP: true}}
	c := &Controller{dir: t.TempDir(), enrolled: map[string]Enrolled{
		"x":  {Node: "node-7", Role: "exit", Overlay: "10.203.0.7", Transport: "embedded"},
		"e1": {Node: "node-8", Role: "entry", Overlay: "10.203.0.8", Transport: "embedded"},
		"t":  {Node: "node-9", Role: "exit", Overlay: "10.203.0.9", Transport: "embedded"},
	}, relays: map[string]*RelayState{"x": {On: true, Saved: []HostPlan{{UUID: "host-3"}}}}, routes: map[string]map[string]string{"x": {"e1": "t"}}, observations: map[string]protocol.Observation{
		"x": {MTU: map[string]int{"t": 1420}},
		"t": {TS: 1, Links: map[string]protocol.Link{}}, // agent without the MTU settings
	}, relayHosts: hosts, relayHostsOK: true}
	c.publish()
	view := c.status().(map[string]any)
	relay := view["relays"].(map[string]any)["x"].(map[string]any)
	if relay["mtu"] != float64(1280) || relay["mtu_known"] != false || relay["mtu_low"] != true || relay["mtu_quic"] != true {
		t.Fatalf("relay mtu view: %v", relay)
	}
	if w, _ := relay["mtu_warning"].(string); !strings.Contains(w, "WG MTU пути 1280 < 1308") {
		t.Fatalf("missing warning for an unreported transit device: %v", relay)
	}
	// The transit agent does report, only without MTU: that is not stale data.
	if _, has := relay["mtu_stale"]; has {
		t.Fatalf("an agent without MTU reported as stale: %v", relay)
	}
	path := view["relay_mtu"].(map[string]any)["x"].(map[string]any)
	if path["mtu"] != float64(1280) || path["known"] != false || len(path["unknown"].([]any)) != 1 || path["udp"] != true {
		t.Fatalf("relay_mtu: %v", path)
	}
	nodes := map[string]map[string]any{}
	for _, n := range view["topology"].(map[string]any)["nodes"].([]any) {
		v := n.(map[string]any)
		nodes[v["name"].(string)] = v
	}
	if nodes["x"]["mtu_reported"] != true || nodes["t"]["mtu_reported"] != false || nodes["t"]["mtu_min"] != nil || nodes["e1"]["mtu_reported"] != nil {
		t.Fatalf("per-node mtu: x=%v t=%v e1=%v", nodes["x"], nodes["t"], nodes["e1"])
	}
	if nodes["x"]["mtu_min"] != float64(1420) || nodes["x"]["mtu_max"] != float64(1420) {
		t.Fatalf("node mtu: %v", nodes["x"])
	}
	// 1420 everywhere and a relayed TCP-only inbound: no warning at all.
	c.observations["t"] = protocol.Observation{TS: 1, MTU: map[string]int{"e1": 1420}}
	c.relayHosts = []Host{{InboundID: 4, Enabled: true, Eligible: true, Nodes: []string{"node-7"}, UDP: false}}
	c.publish()
	relay = c.status().(map[string]any)["relays"].(map[string]any)["x"].(map[string]any)
	if _, warned := relay["mtu_warning"]; warned || relay["mtu"] != float64(1420) || relay["mtu_low"] != false {
		t.Fatalf("healthy relay: %v", relay)
	}
	// 1308 is exactly enough for the first QUIC packet.
	c.observations["x"].MTU["t"] = 1308
	c.relayHosts = hosts
	c.publish()
	relay = c.status().(map[string]any)["relays"].(map[string]any)["x"].(map[string]any)
	if _, warned := relay["mtu_warning"]; warned || relay["mtu"] != float64(1308) {
		t.Fatalf("1308 is sufficient: %v", relay)
	}
	c.observations["x"].MTU["t"] = 1307
	c.publish()
	if _, warned := c.status().(map[string]any)["relays"].(map[string]any)["x"].(map[string]any)["mtu_warning"]; !warned {
		t.Fatal("1307 must warn")
	}
	// The inbounds could not be looked up: UDP is unknown, which is neither
	// reported as "no UDP" nor allowed to hide the warning.
	c.relayHostsOK = false
	c.publish()
	view = c.status().(map[string]any)
	relay = view["relays"].(map[string]any)["x"].(map[string]any)
	if relay["mtu_quic"] != false || relay["mtu_warning"] == nil {
		t.Fatalf("unknown inbounds: %v", relay)
	}
	if udp := view["relay_mtu"].(map[string]any)["x"].(map[string]any)["udp"]; udp != nil {
		t.Fatalf("unknown transport reported as %v", udp)
	}
	// A lookup that answers "TCP only" does hide it.
	c.relayHosts, c.relayHostsOK = []Host{{InboundID: 4, Enabled: true, Eligible: true, Nodes: []string{"node-7"}}}, true
	c.publish()
	view = c.status().(map[string]any)
	relay = view["relays"].(map[string]any)["x"].(map[string]any)
	if _, warned := relay["mtu_warning"]; warned || view["relay_mtu"].(map[string]any)["x"].(map[string]any)["udp"] != false {
		t.Fatalf("known TCP-only relay: %v", view["relay_mtu"])
	}
	// The same lookup through the bridge: a failed rpc leaves it unknown.
	c.relayHosts, c.relayHostsOK = nil, true
	c.bridge = func(context.Context, string, json.RawMessage) (any, error) {
		return nil, errors.New("panel bridge down")
	}
	c.loadRelayHosts()
	if _, known := c.relayUDP(c.relays["x"], "node-7"); known {
		t.Fatal("a failed hosts lookup counts as known")
	}
	// An agent that is not heard of at all is stale data, not an old image.
	c.observations["x"].MTU["t"] = 1420
	delete(c.observations, "t")
	c.publish()
	relay = c.status().(map[string]any)["relays"].(map[string]any)["x"].(map[string]any)
	if stale, _ := relay["mtu_stale"].([]any); len(stale) != 1 || stale[0] != "t" {
		t.Fatalf("silent agent not named as stale: %v", relay)
	}
	// A node reports a range, never the per-peer map: the status is polled
	// every few seconds. An agent without a single peer reports an empty map
	// and is still an agent that knows the MTU.
	c.observations["x"] = protocol.Observation{TS: 1, MTU: map[string]int{"t": 1420, "e1": 1280}}
	c.observations["e1"] = protocol.Observation{TS: 1, MTU: map[string]int{}}
	c.publish()
	view = c.status().(map[string]any)
	nodes = map[string]map[string]any{}
	for _, n := range view["topology"].(map[string]any)["nodes"].([]any) {
		v := n.(map[string]any)
		nodes[v["name"].(string)] = v
	}
	if _, has := nodes["x"]["mtu"]; has || nodes["x"]["mtu_min"] != float64(1280) || nodes["x"]["mtu_max"] != float64(1420) {
		t.Fatalf("per-peer mtu map leaked into the status: %v", nodes["x"])
	}
	if nodes["e1"]["mtu_reported"] != true || nodes["e1"]["mtu_min"] != nil || nodes["e1"]["mtu_max"] != nil {
		t.Fatalf("agent without peers: %v", nodes["e1"])
	}
	// An inactive relay publishes no MTU status.
	c.relays["x"].On = false
	c.publish()
	if _, ok := c.status().(map[string]any)["relays"].(map[string]any)["x"].(map[string]any)["mtu"]; ok {
		t.Fatal("inactive relay exposes mtu")
	}
}

// A running relay rewrites the host's address and port. The panel then marks
// that host as ineligible for a *new* relay, but its traffic still uses WG.
func TestLegacyRelayMTUAfterHostPatch(t *testing.T) {
	slot := 2
	exit := Enrolled{Node: "node-7", Slot: &slot}
	const address = "relay.example.test"
	hosts := []Host{{UUID: "host-9", InboundID: 9, Address: "exit.example.test", Port: 443, Enabled: true, Eligible: true, Nodes: []string{exit.Node}, UDP: true}}
	plans, saved, err := PlanEnable(hosts, exit, address, map[string]int{"443": 1}, nil, nil)
	if err != nil || len(plans) != 1 {
		t.Fatalf("plan: %v %v", plans, err)
	}
	s := &RelayState{On: true, Saved: saved}
	hosts[0].Address, hosts[0].Port, hosts[0].Eligible = plans[0].NewAddress, plans[0].NewPort, false
	if !relayCarriesUDP(s, exit.Node, address, hosts) {
		t.Fatal("patching a relayed UDP host hid its MTU warning")
	}
	hosts[0].UUID = "host-10"
	if relayCarriesUDP(s, exit.Node, address, hosts) {
		t.Fatal("an unrelated host at the relay address triggered the warning")
	}
}

func TestRelayMTUExpiresOnFailedCycle(t *testing.T) {
	c := testController(t)
	c.enrolled = map[string]Enrolled{"n1": {Role: "exit"}, "n2": {Role: "entry"}}
	c.observations = map[string]protocol.Observation{
		"n1": {TS: time.Now().Unix() - 61, MTU: map[string]int{"n2": 1420}},
		"n2": {TS: time.Now().Unix(), MTU: map[string]int{"n1": 1420}},
	}
	c.bridge = nil // failed bridge call before reading any new observations
	c.cycle()
	mtu, missing := c.relayPathMTU("n1")
	if mtu != 1280 || len(missing) != 1 || !reflect.DeepEqual(c.staleMTUNodes(missing), []string{"n1"}) {
		t.Fatalf("stale path still reported as live: %d %v", mtu, missing)
	}
	if _, ok := c.observations["n2"]; !ok {
		t.Fatal("discarded a fresh observation")
	}
}
