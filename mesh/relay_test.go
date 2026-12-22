package mesh

import (
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/json"
	"errors"
	"math/big"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestRelayDurablePlansPreserveInheritedPortAndManualChanges(t *testing.T) {
	slot := 2
	d := Enrolled{Node: "node-2", Slot: &slot}
	hosts := []Host{{UUID: "host-1", Address: "203.0.113.5", Port: 443, RawPort: 0, Nodes: []string{"node-2"}, Enabled: true, Eligible: true}, {UUID: "host-2", Address: "203.0.113.5", Port: 8443, Nodes: []string{"node-2"}, Enabled: true, Eligible: false}}
	plans, saved, e := PlanEnable(hosts, d, "entry.test", map[string]int{"443": 0, "8443": 1}, nil, nil)
	if e != nil || len(plans) != 1 || len(saved) != 1 || plans[0].NewPort != 55200 {
		t.Fatal(plans, e)
	}
	patches, e := HostPatches(plans, hosts, true)
	if e != nil || len(patches) != 1 || patches[0]["originalPort"] != 0 {
		t.Fatal(patches, e)
	}
	hosts[0].Address = "entry.test"
	hosts[0].Port = 55200
	hosts[0].Enabled = false
	patches, e = HostPatches(saved, hosts, false)
	if e != nil || len(patches) != 1 || patches[0]["originalCustomized"] != false || patches[0]["restore"] != true {
		t.Fatal(patches, e)
	}
	hosts[0].Address = "manual.test"
	if _, e = HostPatches(saved, hosts, false); e == nil {
		t.Fatal("manual host edit overwritten")
	}
	if _, e = HostPatches(saved, nil, false); e != nil {
		t.Fatal("deleted host prevents cleanup", e)
	}
}
func TestRelayDoesNotOverwriteJournalWhenOriginalHostReappears(t *testing.T) {
	slot := 0
	d := Enrolled{Node: "node-2", Slot: &slot}
	hosts := []Host{{UUID: "host-1", Address: "exit.test", Port: 443, Nodes: []string{"node-2"}, Enabled: true, Eligible: true}}
	_, saved, e := PlanEnable(hosts, d, "entry.test", map[string]int{"443": 0}, nil, nil)
	if e != nil {
		t.Fatal(e)
	}
	if _, _, e = PlanEnable(hosts, d, "entry.test", map[string]int{"443": 0}, saved, nil); e == nil {
		t.Fatal("manually restored host accepted as new")
	}
}

func TestRelayOnlyForwardsPortsAssignedToThatExit(t *testing.T) {
	slot := 0
	c := &Controller{ctx: context.Background(), relays: map[string]*RelayState{"n2": {On: true}}, enrolled: map[string]Enrolled{"n2": {Overlay: "10.203.0.2", Slot: &slot}}, ports: map[string]int{"443": 0, "8080": 1}, bridge: func(_ context.Context, action string, body json.RawMessage) (any, error) {
		var q struct {
			IDs []int `json:"ids"`
		}
		if action != "ports" || json.Unmarshal(body, &q) != nil || len(q.IDs) != 1 || q.IDs[0] != 2 {
			t.Fatal(action, string(body))
		}
		return []int{443}, nil
	}}
	rules, e := c.forwarding("", false)
	if e != nil || len(rules) != 1 {
		t.Fatal(rules, e)
	}
	maps := rules[0]["maps"].([][]any)
	if len(maps) != 2 || maps[0][2] != 443 || maps[1][2] != 443 {
		t.Fatal("unassigned inbound port exposed", maps)
	}
}

// A connection takes the port of its inbound and the port can change while a
// relay operation waits. The plan has to follow it, otherwise the operation
// never finishes.
func TestRelayPlanFollowsTheChangedConnectionPort(t *testing.T) {
	pp := PlanPorts{Slot: 5, Ports: map[string]int{"443": 2, "444": 3}}
	plan := HostPlan{UUID: "host-121", Address: "31.76.22.31", Port: 443, RawPort: 0, NewAddress: "relay.test", NewPort: 55502}
	hosts := []Host{{UUID: "host-121", Address: "31.76.22.31", Port: 444, RawPort: 0, InboundPort: 444, Enabled: true, Eligible: true}}
	refreshed := HostPlanRefresh([]HostPlan{plan}, hosts, pp)
	if len(refreshed) != 1 || refreshed[0].Port != 444 || refreshed[0].NewPort != 55503 {
		t.Fatal(refreshed)
	}
	// the relay is switched off and the host is already published directly
	patches, e := HostPatches(refreshed, hosts, false)
	if e != nil || len(patches) != 0 {
		t.Fatal(patches, e)
	}
	// the relay is switched on and the host goes to the relay port of the
	// current connection port
	patches, e = HostPatches(refreshed, hosts, true)
	if e != nil || len(patches) != 1 || patches[0]["port"] != 55503 || patches[0]["expectedPort"] != 444 {
		t.Fatal(patches, e)
	}
}

// A connection that changed its port while the relay was on leaves the host
// on the relay port of the old connection: the mesh has to republish it.
func TestRelayDetectsADriftedRelayPort(t *testing.T) {
	pp := PlanPorts{Slot: 5, Ports: map[string]int{"443": 2, "444": 3}}
	plan := HostPlan{UUID: "host-121", Address: "31.76.22.31", Port: 443, RawPort: 0, NewAddress: "relay.test", NewPort: 55502}
	hosts := []Host{{UUID: "host-121", Address: "relay.test", Port: 55502, RawPort: 0, InboundPort: 444}}
	drifted := RelayDrift([]HostPlan{plan}, hosts, pp)
	if len(drifted) != 1 {
		t.Fatal(drifted)
	}
	if drifted[0].Port != 444 || drifted[0].NewPort != 55503 {
		t.Fatal(drifted)
	}
	patches, e := HostPatches(drifted, hosts, true)
	if e != nil || len(patches) != 1 || patches[0]["port"] != 55503 || patches[0]["expectedPort"] != 55502 {
		t.Fatal(patches, e)
	}
	// a port the mesh does not know yet is not repaired: the relay must not
	// run into a loop with a host it cannot publish
	if d := RelayDrift([]HostPlan{plan}, hosts, PlanPorts{Slot: 5, Ports: map[string]int{"443": 2}}); len(d) != 0 {
		t.Fatal(d)
	}
}

// A host that sets the port itself never follows its inbound: a changed port
// is a manual change and must not be overwritten.
func TestRelayKeepsHostsWithAnOwnPort(t *testing.T) {
	pp := PlanPorts{Slot: 5, Ports: map[string]int{"443": 2, "444": 3}}
	plan := HostPlan{UUID: "host-1", Address: "exit.test", Port: 443, RawPort: 443, NewAddress: "relay.test", NewPort: 55502}
	hosts := []Host{{UUID: "host-1", Address: "exit.test", Port: 444, RawPort: 443, InboundPort: 444}}
	refreshed := HostPlanRefresh([]HostPlan{plan}, hosts, pp)
	if len(refreshed) != 1 || refreshed[0].Port != 443 || refreshed[0].NewPort != 55502 {
		t.Fatal(refreshed)
	}
	if _, e := HostPatches(refreshed, hosts, true); e == nil {
		t.Fatal("manual port change accepted")
	}
}

// A scoped relay rewrites only the hosts of the selected inbounds, so other
// eligible inbounds of the same exit keep their direct links.
func TestRelayScopeOnlyRewritesHostsOfSelectedInbounds(t *testing.T) {
	slot := 2
	d := Enrolled{Node: "node-2", Slot: &slot}
	ports := map[string]int{"443": 0, "40449": 1}
	hosts := []Host{
		{UUID: "host-42", Address: "n160.example.com", Port: 443, RawPort: 443, InboundID: 42, Nodes: []string{"node-2"}, Enabled: true, Eligible: true},
		{UUID: "host-45", Address: "n160.example.com", Port: 40449, RawPort: 0, InboundID: 45, Nodes: []string{"node-2"}, Enabled: true, Eligible: true},
	}
	plans, saved, e := PlanEnable(hosts, d, "198.51.100.10", ports, nil, []int{42})
	if e != nil || len(plans) != 1 || len(saved) != 1 || plans[0].UUID != "host-42" || plans[0].NewPort != 55200 {
		t.Fatal(plans, saved, e)
	}
	// legacy scope: every eligible host of the exit
	plans, _, e = PlanEnable(hosts, d, "198.51.100.10", ports, nil, nil)
	if e != nil || len(plans) != 2 {
		t.Fatal(plans, e)
	}
}

// The relay address is a bare IP: the original hostname has to move into the
// subscription SNI and come back on restore.
func TestRelayManagesSubscriptionSNI(t *testing.T) {
	slot := 2
	d := Enrolled{Node: "node-2", Slot: &slot}
	ports := map[string]int{"443": 0}
	hosts := []Host{
		{UUID: "host-42", Address: "exit0.example.com", Port: 443, RawPort: 443, InboundID: 42, SubscriptionSNI: "", Nodes: []string{"node-2"}, Enabled: true, Eligible: true},
		{UUID: "host-113", Address: "exit113.example.com", Port: 443, RawPort: 443, InboundID: 42, SubscriptionSNI: "custom.sni.example", Nodes: []string{"node-2"}, Enabled: true, Eligible: true},
		{UUID: "host-ip", Address: "203.0.113.5", Port: 443, RawPort: 443, InboundID: 42, SubscriptionSNI: "", Nodes: []string{"node-2"}, Enabled: true, Eligible: true},
	}
	plans, saved, e := PlanEnable(hosts, d, "198.51.100.10", ports, nil, []int{42})
	if e != nil || len(plans) != 3 {
		t.Fatal(plans, e)
	}
	byID := map[string]HostPlan{}
	for _, p := range plans {
		byID[p.UUID] = p
	}
	if byID["host-42"].SNI != "" || byID["host-42"].NewSNI != "exit0.example.com" {
		t.Fatal(byID["host-42"])
	}
	if byID["host-113"].SNI != "custom.sni.example" || byID["host-113"].NewSNI != "custom.sni.example" {
		t.Fatal(byID["host-113"])
	}
	if byID["host-ip"].NewSNI != "" {
		t.Fatal(byID["host-ip"])
	}
	patches, e := HostPatches(plans, hosts, true)
	if e != nil || len(patches) != 3 {
		t.Fatal(patches, e)
	}
	find := func(uuid string) map[string]any {
		for _, p := range patches {
			if p["uuid"] == uuid {
				return p
			}
		}
		return nil
	}
	if p := find("host-42"); p == nil || p["manageSni"] != true || p["sni"] != "exit0.example.com" || p["expectedSni"] != "" || p["address"] != "198.51.100.10" || p["originalPort"] != 443 {
		t.Fatal("enable SNI patch", p)
	}
	// an explicit SNI is owned by the relay too; an IP host without SNI keeps
	// the legacy patch shape without SNI fields
	if p := find("host-113"); p == nil || p["manageSni"] != true || p["sni"] != "custom.sni.example" || p["expectedSni"] != "custom.sni.example" {
		t.Fatal("existing SNI not guarded", p)
	}
	if p := find("host-ip"); p == nil || p["manageSni"] != nil {
		t.Fatal("IP host SNI managed", p)
	}

	// already relayed with the new SNI: nothing to do
	relayed := append([]Host{}, hosts...)
	for i := range relayed {
		relayed[i].Address = "198.51.100.10"
		relayed[i].Port = 55200
	}
	relayed[0].SubscriptionSNI = "exit0.example.com"
	if patches, e = HostPatches(saved, relayed, true); e != nil || len(patches) != 0 {
		t.Fatal("fully relayed host patched again", patches, e)
	}

	// restore brings the original empty SNI back
	patches, e = HostPatches(saved, relayed, false)
	if e != nil || len(patches) != 3 {
		t.Fatal(patches, e)
	}
	find = func(uuid string) map[string]any {
		for _, p := range patches {
			if p["uuid"] == uuid {
				return p
			}
		}
		return nil
	}
	if p := find("host-42"); p == nil || p["manageSni"] != true || p["sni"] != "" || p["expectedSni"] != "exit0.example.com" || p["restore"] != true || p["address"] != "exit0.example.com" {
		t.Fatal("restore SNI patch", p)
	}

	// manual SNI edit is a conflict
	relayed[0].SubscriptionSNI = "manual.example"
	if _, e = HostPatches(saved, relayed, true); e == nil {
		t.Fatal("manual SNI change accepted")
	}
	if _, e = HostPatches(saved, relayed, false); e == nil {
		t.Fatal("manual SNI change accepted on restore")
	}
}

// A scoped relay exposes only the ports of its own host plans on the entries.
func TestRelayForwardingHonoursScope(t *testing.T) {
	slot := 0
	assigned := []int{443, 28210, 40449}
	bridge := func(_ context.Context, action string, body json.RawMessage) (any, error) {
		if action != "ports" {
			t.Fatal("unexpected bridge call", action)
		}
		return assigned, nil
	}
	mk := func(s *RelayState) *Controller {
		return &Controller{ctx: context.Background(), relays: map[string]*RelayState{"n2": s}, enrolled: map[string]Enrolled{"n2": {Overlay: "10.203.0.2", Slot: &slot}}, ports: map[string]int{"443": 0, "28210": 1, "40449": 2}, bridge: bridge}
	}
	scoped := &RelayState{On: true, Scope: []int{42}, Saved: []HostPlan{{UUID: "host-42", Address: "tvn0.example", Port: 443, RawPort: 443, NewAddress: "198.51.100.10", NewPort: 55000}}}
	rules, e := mk(scoped).forwarding("", false)
	if e != nil || len(rules) != 1 {
		t.Fatal(rules, e)
	}
	maps := rules[0]["maps"].([][]any)
	if len(maps) != 2 || maps[0][2] != 443 || maps[1][2] != 443 {
		t.Fatal("scoped relay exposed foreign ports", maps)
	}
	legacy := &RelayState{On: true}
	rules, e = mk(legacy).forwarding("", false)
	if e != nil || len(rules) != 1 {
		t.Fatal(rules, e)
	}
	if maps = rules[0]["maps"].([][]any); len(maps) != 6 {
		t.Fatal("legacy relay stopped exposing assigned ports", maps)
	}
	// published port 443 is enough for a scoped relay even without any hy2 port
	assigned = []int{443}
	rules, e = mk(scoped).forwarding("", false)
	if e != nil || len(rules) != 1 {
		t.Fatal(rules, e)
	}
	if maps = rules[0]["maps"].([][]any); len(maps) != 2 || maps[0][2] != 443 || maps[1][2] != 443 {
		t.Fatal("scoped relay lost published 443 without hy2", maps)
	}
}

func TestRelayScopeValidationAndPersistence(t *testing.T) {
	if e := validateInboundScope([]int{0}); e == nil {
		t.Fatal("zero inbound id accepted")
	}
	if e := validateInboundScope([]int{42, 42}); e == nil {
		t.Fatal("duplicate inbound id accepted")
	}
	if e := validateInboundScope([]int{42, 45}); e != nil {
		t.Fatal(e)
	}
	slot := 1
	dir := t.TempDir()
	c := &Controller{dir: dir, enrolled: map[string]Enrolled{"n2": {Node: "node-2", Role: "exit", Slot: &slot}}, relays: map[string]*RelayState{}}
	if e := c.setRelayScope("n2", []int{42}); e != nil {
		t.Fatal(e)
	}
	read := func() map[string]RelayState {
		b, e := os.ReadFile(filepath.Join(dir, "relays.json"))
		if e != nil {
			t.Fatal(e)
		}
		var out map[string]RelayState
		if e = json.Unmarshal(b, &out); e != nil {
			t.Fatal(e)
		}
		return out
	}
	if got := read()["n2"]; len(got.Scope) != 1 || got.Scope[0] != 42 {
		t.Fatal("scope not persisted", got.Scope)
	}
	// explicit empty scope clears it back to legacy
	if e := c.setRelayScope("n2", []int{}); e != nil {
		t.Fatal(e)
	}
	if got := read()["n2"]; got.Scope != nil {
		t.Fatal("empty scope not cleared", got.Scope)
	}
	if e := c.setRelayScope("unknown", []int{42}); e == nil {
		t.Fatal("scope set for unknown exit")
	}
}

func TestRelayManagesEqualSubscriptionSNI(t *testing.T) {
	slot := 2
	d := Enrolled{Node: "node-2", Slot: &slot}
	ports := map[string]int{"443": 0}
	hosts := []Host{{UUID: "host-99", Address: "exit0.example.com", Port: 443, RawPort: 443, InboundID: 42, SubscriptionSNI: "exit0.example.com", Nodes: []string{"node-2"}, Enabled: true, Eligible: true}}
	plans, saved, e := PlanEnable(hosts, d, "198.51.100.10", ports, nil, []int{42})
	if e != nil || len(plans) != 1 || !plans[0].ManageSNI || plans[0].SNI != "exit0.example.com" || plans[0].NewSNI != "exit0.example.com" {
		t.Fatal(plans, e)
	}
	patches, e := HostPatches(plans, hosts, true)
	if e != nil || len(patches) != 1 || patches[0]["manageSni"] != true || patches[0]["sni"] != "exit0.example.com" || patches[0]["expectedSni"] != "exit0.example.com" {
		t.Fatal(patches, e)
	}
	relayed := []Host{{UUID: "host-99", Address: "198.51.100.10", Port: 55200, RawPort: 443, InboundID: 42, SubscriptionSNI: "exit0.example.com", Nodes: []string{"node-2"}, Enabled: true, Eligible: true}}
	if patches, e = HostPatches(saved, relayed, true); e != nil || len(patches) != 0 {
		t.Fatal("equal SNI relayed host patched again", patches, e)
	}
	patches, e = HostPatches(saved, relayed, false)
	if e != nil || len(patches) != 1 || patches[0]["manageSni"] != true || patches[0]["sni"] != "exit0.example.com" || patches[0]["expectedSni"] != "exit0.example.com" || patches[0]["restore"] != true {
		t.Fatal("restore SNI patch", patches, e)
	}
	restored := []Host{{UUID: "host-99", Address: "exit0.example.com", Port: 443, RawPort: 443, InboundID: 42, SubscriptionSNI: "exit0.example.com", Nodes: []string{"node-2"}, Enabled: true, Eligible: true}}
	if patches, e = HostPatches(saved, restored, false); e != nil || len(patches) != 0 {
		t.Fatal("restored host patched again", patches, e)
	}
	edited := append([]Host{}, relayed...)
	edited[0].SubscriptionSNI = "manual.example"
	if _, e = HostPatches(saved, edited, true); e == nil || !strings.Contains(e.Error(), "SNI") {
		t.Fatal("manual SNI edit accepted on enable", e)
	}
	if _, e = HostPatches(saved, edited, false); e == nil || !strings.Contains(e.Error(), "SNI") {
		t.Fatal("manual SNI edit accepted on restore", e)
	}
}

func TestRelayLegacyPlanWithoutSNIStillWorks(t *testing.T) {
	legacy := HostPlan{UUID: "host-old", Address: "old.example", Port: 443, RawPort: 443, NewAddress: "198.51.100.10", NewPort: 55000}
	hosts := []Host{{UUID: "host-old", Address: "old.example", Port: 443, RawPort: 443, Nodes: []string{"node-2"}, Enabled: true, Eligible: true}}
	patches, e := HostPatches([]HostPlan{legacy}, hosts, true)
	if e != nil || len(patches) != 1 || patches[0]["manageSni"] != nil {
		t.Fatal(patches, e)
	}
	relayed := []Host{{UUID: "host-old", Address: "198.51.100.10", Port: 55000, RawPort: 443, Nodes: []string{"node-2"}, Enabled: true, Eligible: true}}
	patches, e = HostPatches([]HostPlan{legacy}, relayed, false)
	if e != nil || len(patches) != 1 || patches[0]["manageSni"] != nil {
		t.Fatal(patches, e)
	}
	var st RelayState
	if e := json.Unmarshal([]byte(`{"on":false,"saved":[],"since":1,"reason":"manual"}`), &st); e != nil || st.Scope != nil {
		t.Fatal(st, e)
	}
	var p HostPlan
	if e := json.Unmarshal([]byte(`{"uuid":"host-old","address":"old.example","port":443,"raw_port":443,"customized":false,"new_address":"198.51.100.10","new_port":55000}`), &p); e != nil || p.ManageSNI || p.NewSNI != "" {
		t.Fatal(p, e)
	}
}

func TestReconcileScopedRelayLeavesOutOfScopeHosts(t *testing.T) {
	slot := 2
	hosts := []Host{
		{UUID: "host-42", Address: "198.51.100.10", Port: 55200, RawPort: 443, InboundID: 42, SubscriptionSNI: "n160.example", Nodes: []string{"node-2"}, Enabled: true, Eligible: true},
		{UUID: "host-45", Address: "hy2.example", Port: 443, RawPort: 0, InboundPort: 443, InboundID: 45, Nodes: []string{"node-2"}, Enabled: true, Eligible: true},
	}
	saved := []HostPlan{{UUID: "host-42", Address: "n160.example", Port: 443, RawPort: 443, NewAddress: "198.51.100.10", NewPort: 55200, SNI: "", NewSNI: "n160.example", ManageSNI: true}}
	c := &Controller{
		ctx:      context.Background(),
		settings: Settings{RelayAddress: "198.51.100.10"},
		ports:    map[string]int{"443": 0},
		enrolled: map[string]Enrolled{"n2": {Node: "node-2", Role: "exit", Slot: &slot}},
		flags:    Flags{Modes: map[string]string{}},
		relays:   map[string]*RelayState{"n2": {On: true, Scope: []int{42}, Saved: saved}},
		bridge: func(_ context.Context, action string, _ json.RawMessage) (any, error) {
			if action != "hosts" {
				t.Fatal("unexpected bridge call", action)
			}
			return append([]Host{}, hosts...), nil
		},
	}
	if e := c.reconcileRelays(); e != nil {
		t.Fatal(e)
	}
	if hosts[1].Address != "hy2.example" || hosts[1].Port != 443 || hosts[1].SubscriptionSNI != "" {
		t.Fatal("out-of-scope host rewritten by scoped reconcile", hosts[1])
	}
	if got := c.relays["n2"]; len(got.Saved) != 1 || got.Saved[0].UUID != "host-42" || len(got.Scope) != 1 || got.Scope[0] != 42 {
		t.Fatal("scoped relay state changed", got)
	}
}

func TestRelayScopeChangeWhileOnRestoresAndReenablesScoped(t *testing.T) {
	slot := 2
	live := []Host{
		{UUID: "host-42", Address: "198.51.100.10", Port: 55200, RawPort: 443, InboundID: 42, SubscriptionSNI: "n160.example", Nodes: []string{"node-2"}, Enabled: true, Eligible: true},
		{UUID: "host-45", Address: "hy2.example", Port: 443, RawPort: 0, InboundPort: 443, InboundID: 45, Nodes: []string{"node-2"}, Enabled: true, Eligible: true},
	}
	c := &Controller{
		dir:      t.TempDir(),
		ctx:      context.Background(),
		settings: Settings{RelayAddress: "198.51.100.10"},
		ports:    map[string]int{"443": 0},
		enrolled: map[string]Enrolled{
			"n2": {Node: "node-2", Role: "exit", Overlay: "10.203.0.2", Slot: &slot, Transport: "embedded"},
			"n1": {Node: "node-1", Role: "entry", Overlay: "10.203.0.1", Transport: "embedded"},
		},
		relays: map[string]*RelayState{"n2": {
			On:    true,
			Scope: nil,
			Saved: []HostPlan{{UUID: "host-42", Address: "n160.example", Port: 443, RawPort: 443, NewAddress: "198.51.100.10", NewPort: 55200, SNI: "", NewSNI: "n160.example", ManageSNI: true}},
		}},
		bridge: func(_ context.Context, action string, body json.RawMessage) (any, error) {
			switch action {
			case "hosts":
				return append([]Host{}, live...), nil
			case "ports":
				return []int{443}, nil
			case "host-patch":
				var q map[string]any
				if e := json.Unmarshal(body, &q); e != nil {
					return nil, e
				}
				for i := range live {
					if live[i].UUID != q["uuid"] {
						continue
					}
					if live[i].Address != q["expectedAddress"] || live[i].Port != int(q["expectedPort"].(float64)) {
						return nil, errors.New("host changed concurrently")
					}
					if q["manageSni"] == true {
						if live[i].SubscriptionSNI != q["expectedSni"].(string) {
							return nil, errors.New("SNI changed concurrently")
						}
						live[i].SubscriptionSNI = q["sni"].(string)
					}
					live[i].Address = q["address"].(string)
					live[i].Port = int(q["port"].(float64))
					live[i].Customized = !q["restore"].(bool)
					return map[string]bool{"ok": true}, nil
				}
				return map[string]bool{"ok": true}, nil
			case "mesh-agent":
				return struct{}{}, nil
			}
			t.Fatal("unexpected bridge call", action)
			return nil, nil
		},
	}
	if e := c.setRelayScope("n2", []int{42}); e != nil {
		t.Fatal(e)
	}
	s := c.relays["n2"]
	if s.On || len(s.Scope) != 1 || s.Scope[0] != 42 {
		t.Fatalf("scope change did not disable with new scope: %+v", s)
	}
	if live[0].Address != "n160.example" || live[0].Port != 443 || live[0].SubscriptionSNI != "" {
		t.Fatalf("host not restored before scope change: %+v", live[0])
	}
	if live[1].Address != "hy2.example" || live[1].Port != 443 || live[1].SubscriptionSNI != "" {
		t.Fatalf("out-of-scope host changed: %+v", live[1])
	}
	// re-enabling with the new scope rewrites only inbound 42
	if e := c.setRelay("n2", true, "manual"); e != nil {
		t.Fatal(e)
	}
	if !s.On || len(s.Scope) != 1 || s.Scope[0] != 42 || len(s.Saved) != 1 || s.Saved[0].UUID != "host-42" {
		t.Fatalf("relay not re-enabled with scoped plan: %+v", s)
	}
	if live[0].Address != "198.51.100.10" || live[0].Port != 55200 || live[0].SubscriptionSNI != "n160.example" {
		t.Fatalf("scoped host not relayed: %+v", live[0])
	}
	if live[1].Address != "hy2.example" || live[1].Port != 443 || live[1].SubscriptionSNI != "" {
		t.Fatalf("out-of-scope host rewritten on re-enable: %+v", live[1])
	}
}

func testCA(t *testing.T) (*x509.Certificate, any) {
	t.Helper()
	key, e := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if e != nil {
		t.Fatal(e)
	}
	tpl := &x509.Certificate{
		SerialNumber:          big.NewInt(1),
		Subject:               pkix.Name{CommonName: "test-ca"},
		NotBefore:             time.Now().Add(-time.Hour),
		NotAfter:              time.Now().Add(time.Hour),
		KeyUsage:              x509.KeyUsageCertSign,
		BasicConstraintsValid: true,
		IsCA:                  true,
	}
	der, e := x509.CreateCertificate(rand.Reader, tpl, tpl, &key.PublicKey, key)
	if e != nil {
		t.Fatal(e)
	}
	cert, e := x509.ParseCertificate(der)
	if e != nil {
		t.Fatal(e)
	}
	return cert, key
}

func TestRelayUpdateScopePersistsBeforeFlagsWrite(t *testing.T) {
	slot := 1
	ca, caKey := testCA(t)
	dir := t.TempDir()
	c := &Controller{
		dir:      dir,
		ctx:      context.Background(),
		settings: Settings{RelayAddress: "198.51.100.10"},
		enrolled: map[string]Enrolled{"n2": {Node: "node-2", Role: "exit", Overlay: "10.203.0.2", Slot: &slot}},
		relays:   map[string]*RelayState{},
		flags:    Flags{Modes: map[string]string{}},
		members:  []Member{{Name: "e1", ClientURL: "http://invalid", Overlay: "10.203.0.3"}},
		quorum:   map[string]any{"healthy": 1},
		ca:       ca,
		caKey:    caKey,
	}
	raw, _ := json.Marshal(map[string]any{"exit": "n2", "mode": "relay", "inbounds": []int{42}})
	if e := c.update("relay", raw); e == nil {
		t.Fatal("expected flags store failure")
	}
	b, e := os.ReadFile(filepath.Join(dir, "relays.json"))
	if e != nil {
		t.Fatal(e)
	}
	var relays map[string]RelayState
	if e = json.Unmarshal(b, &relays); e != nil {
		t.Fatal(e)
	}
	if got := relays["n2"].Scope; len(got) != 1 || got[0] != 42 {
		t.Fatal("scope not persisted before flags write", got)
	}
	if _, e := os.Stat(filepath.Join(dir, "flags.json")); !os.IsNotExist(e) {
		t.Fatal("flags written before scope")
	}
	if len(c.flags.Modes) != 0 {
		t.Fatal("in-memory flags changed despite failure", c.flags.Modes)
	}
}
