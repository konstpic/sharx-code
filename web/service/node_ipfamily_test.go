package service

import (
	"context"
	"encoding/json"
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
	"strconv"
	"testing"
	"time"

	"github.com/konstpic/sharx-code/v2/database/model"
	"github.com/konstpic/sharx-code/v2/database/testdb"
)

func TestAddressHostPort(t *testing.T) {
	cases := []struct {
		raw  string
		host string
		port int
	}{
		{"http://192.0.2.10:8080", "192.0.2.10", 8080},
		{"https://node.example.com", "node.example.com", 443},
		{"http://node.example.com", "node.example.com", 80},
		{"node.example.com:9000", "node.example.com", 9000},
		{"http://[2a12:bec4::1]:8080", "2a12:bec4::1", 8080},
		{"https://[2a12:bec4::1]", "2a12:bec4::1", 443},
		// An explicit but invalid port is rejected (port 0), never the scheme default.
		{"http://127.0.0.1:65536", "127.0.0.1", 0},
		{"http://127.0.0.1:0", "127.0.0.1", 0},
		{"", "", 0},
	}
	for _, tc := range cases {
		host, port := addressHostPort(tc.raw)
		if host != tc.host || port != tc.port {
			t.Errorf("addressHostPort(%q) = %q:%d, want %q:%d", tc.raw, host, port, tc.host, tc.port)
		}
	}
}

func TestProbeHostFamilyLiteral(t *testing.T) {
	ln, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	go func() {
		for {
			c, err := ln.Accept()
			if err != nil {
				return
			}
			_ = c.Close()
		}
	}()
	port := ln.Addr().(*net.TCPAddr).Port

	res := probeHostFamily(context.Background(), "127.0.0.1", port, model.IPVersionIPv4)
	if !res.OK || res.Address != "127.0.0.1" {
		t.Fatalf("ipv4 probe of a listening literal = %+v, want ok", res)
	}
	// An IPv4 literal must not be dialed for the IPv6 family.
	res = probeHostFamily(context.Background(), "127.0.0.1", port, model.IPVersionIPv6)
	if res.OK || res.Error != "address is not ipv6" {
		t.Fatalf("ipv6 probe of an IPv4 literal = %+v, want not-ipv6", res)
	}
	// A closed port yields a failure, not a panic.
	res = probeHostFamily(context.Background(), "127.0.0.1", 1, model.IPVersionIPv4)
	if res.OK {
		t.Fatalf("probe of a closed port = %+v, want failure", res)
	}
}

func TestNodeRequestBaseURLIPv6Switch(t *testing.T) {
	n := &model.Node{
		Address:     "http://192.0.2.10:8080",
		AddressIPv6: "http://[2a12:bec4::1]:8080",
		IPVersion:   model.IPVersionIPv4,
	}
	if got := nodeRequestBaseURL(n); got != "http://192.0.2.10:8080" {
		t.Fatalf("ipv4 preference = %q", got)
	}
	n.IPVersion = model.IPVersionIPv6
	if got := nodeRequestBaseURL(n); got != "http://[2a12:bec4::1]:8080" {
		t.Fatalf("ipv6 preference = %q, want the IPv6 URL", got)
	}
	// ipv6 without an IPv6 URL keeps the primary address instead of an empty base.
	n.AddressIPv6 = ""
	if got := nodeRequestBaseURL(n); got != "http://192.0.2.10:8080" {
		t.Fatalf("ipv6 preference without AddressIPv6 = %q", got)
	}
	n.IPVersion = model.IPVersionAuto
	n.AddressIPv6 = "http://[2a12:bec4::1]:8080"
	if got := nodeRequestBaseURL(n); got != "http://192.0.2.10:8080" {
		t.Fatalf("auto preference = %q", got)
	}
}

func TestBalancerAgentBaseURLIPv6Switch(t *testing.T) {
	b := &model.Balancer{ApiAddress: "http://192.0.2.10:8080", ApiAddressIPv6: "http://[2a12:bec4::2]:8080", IPVersion: model.IPVersionAuto}
	if got := balancerAgentBaseURL(b); got != "http://192.0.2.10:8080" {
		t.Fatalf("auto = %q", got)
	}
	b.IPVersion = model.IPVersionIPv6
	if got := balancerAgentBaseURL(b); got != "http://[2a12:bec4::2]:8080" {
		t.Fatalf("ipv6 preference = %q", got)
	}
	// Validation: selecting IPv6 without an IPv6 URL is rejected.
	b2 := &model.Balancer{Name: "LB", Address: "lb.example.com", Engine: model.BalancerEngineHAProxy, IPVersion: model.IPVersionIPv6}
	if err := normalizeBalancer(b2); err == nil {
		t.Fatal("expected an error for ip_version=ipv6 without api_address_ipv6")
	}
	b2.ApiAddressIPv6 = "[2a12:bec4::2]:8080"
	if err := normalizeBalancer(b2); err != nil {
		t.Fatalf("valid IPv6 API address rejected: %v", err)
	}
	if b2.ApiAddressIPv6 != "http://[2a12:bec4::2]:8080" {
		t.Fatalf("api_address_ipv6 = %q", b2.ApiAddressIPv6)
	}
}

func TestNodeIPv6WithoutScheme(t *testing.T) {
	for _, tc := range []struct {
		mode string
		tls  bool
		want string
	}{
		{"legacy", false, "http://[::1]:8080"},
		{"legacy", true, "https://[::1]:8080"},
		{"pairing", false, "http://[::1]:8080"},
		{"pairing", true, "https://[::1]:8080"},
	} {
		n := &model.Node{AddressIPv6: "[::1]:8080", IPVersion: model.IPVersionIPv6, AuthMode: tc.mode, UseTLS: tc.tls}
		base := nodeRequestBaseURL(n)
		if base != tc.want || nodeAPIURL(n, n.AddressIPv6) != tc.want {
			t.Errorf("%s TLS=%v: request %q, probe %q, want %q", tc.mode, tc.tls, base, nodeAPIURL(n, n.AddressIPv6), tc.want)
		}
	}
}

func TestNodeIPCheckInvalidation(t *testing.T) {
	db := testdb.New(t)
	svc := &NodeService{}
	n := &model.Node{Name: "N", Address: "http://127.0.0.1:1", AddressIPv6: "http://[::1]:1"}
	if err := db.Create(n).Error; err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		edit model.Node
		keep bool
	}{
		{model.Node{Name: "renamed"}, true},
		{model.Node{AddressIPv6Set: true, AddressIPv6: n.AddressIPv6}, true},
		{model.Node{AddressIPv6Set: true}, false},
		{model.Node{Address: "http://127.0.0.1:2"}, false},
		{model.Node{UseTLS: true}, false},
	} {
		if _, err := svc.CheckNodeIP(n); err != nil {
			t.Fatal(err)
		}
		tc.edit.Id = n.Id
		if err := svc.UpdateNode(&tc.edit); err != nil {
			t.Fatal(err)
		}
		if !tc.keep {
			// A check that started before the edit must not repopulate the badge.
			if _, err := svc.CheckNodeIP(n); err == nil {
				t.Error("accepted a probe of the old node configuration")
			}
		}
		fresh, err := svc.GetNode(n.Id)
		if err != nil {
			t.Fatal(err)
		}
		if (fresh.IPCheck != "") != tc.keep {
			t.Fatalf("stored ip_check = %q, keep = %v", fresh.IPCheck, tc.keep)
		}
		n = fresh
	}
}

func TestBalancerIPCheckInvalidation(t *testing.T) {
	testdb.New(t)
	svc := &BalancerService{}
	b := &model.Balancer{Name: "LB", Address: "lb.example.com", ApiAddress: "http://127.0.0.1:1", ApiAddressIPv6: "http://[::1]:1"}
	if err := svc.Add(b); err != nil {
		t.Fatal(err)
	}
	for _, field := range []string{"name", "ipv6", "ipv4"} {
		if _, err := svc.CheckBalancerIP(b); err != nil {
			t.Fatal(err)
		}
		edit := *b
		switch field {
		case "name":
			edit.Name = "renamed"
		case "ipv6":
			edit.ApiAddressIPv6 = ""
			edit.ApiAddressIPv6Set = true
		case "ipv4":
			edit.ApiAddress = "http://127.0.0.1:2"
		}
		if err := svc.Update(&edit); err != nil {
			t.Fatal(err)
		}
		if field != "name" {
			if _, err := svc.CheckBalancerIP(b); err == nil {
				t.Error("accepted a probe of the old agent configuration")
			}
		}
		fresh, err := svc.Get(b.Id)
		if err != nil {
			t.Fatal(err)
		}
		if (fresh.IPCheck != "") != (field == "name") {
			t.Fatalf("after changing %s: stored ip_check = %q", field, fresh.IPCheck)
		}
		b = fresh
	}
}

func TestResolveBackendFamily(t *testing.T) {
	// auto keeps the host untouched.
	if got := resolveBackendFamily("192.0.2.10", "2a12:bec4::1", model.IPVersionAuto); got != "192.0.2.10" {
		t.Fatalf("auto = %q", got)
	}
	// ipv4 preference on an IPv4 literal keeps it.
	if got := resolveBackendFamily("192.0.2.10", "2a12:bec4::1", model.IPVersionIPv4); got != "192.0.2.10" {
		t.Fatalf("ipv4 = %q", got)
	}
	// ipv6 preference on an IPv4 literal switches to the node's IPv6 address.
	if got := resolveBackendFamily("192.0.2.10", "2a12:bec4::1", model.IPVersionIPv6); got != "2a12:bec4::1" {
		t.Fatalf("ipv6 fallback = %q, want the node IPv6 literal", got)
	}
	// ipv6 preference on an IPv6 literal keeps it.
	if got := resolveBackendFamily("2a12:bec4::1", "", model.IPVersionIPv6); got != "2a12:bec4::1" {
		t.Fatalf("ipv6 literal = %q", got)
	}
	// ipv4 preference on an IPv6 literal keeps the original host (no silent drop).
	if got := resolveBackendFamily("2a12:bec4::1", "", model.IPVersionIPv4); got != "2a12:bec4::1" {
		t.Fatalf("ipv4 on a v6 literal = %q, want the original host", got)
	}
	// Host names are resolved to a literal of the requested family.
	got4 := pickHostFamily("localhost", model.IPVersionIPv4)
	if got4 != "127.0.0.1" {
		t.Fatalf("localhost ipv4 = %q", got4)
	}
}

// TestNodeIPCheckAndInterfacesIntegration covers the DB-backed parts: the stored
// probe result and the interface addresses reported by the node worker.
func TestNodeIPCheckAndInterfacesIntegration(t *testing.T) {
	db := testdb.New(t)
	ln, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	go func() {
		for {
			c, err := ln.Accept()
			if err != nil {
				return
			}
			_ = c.Close()
		}
	}()
	port := ln.Addr().(*net.TCPAddr).Port

	n := &model.Node{Name: "N1", Address: "http://127.0.0.1:" + strconv.Itoa(port), Enable: true, IPVersion: model.IPVersionIPv4}
	if err := db.Create(n).Error; err != nil {
		t.Fatal(err)
	}
	svc := &NodeService{}
	check, err := svc.CheckNodeIP(n)
	if err != nil {
		t.Fatal(err)
	}
	if check.IPv4 == nil || !check.IPv4.OK || check.IPv4.Address != "127.0.0.1" {
		t.Fatalf("ipv4 result = %+v", check.IPv4)
	}
	if check.IPv6 == nil || check.IPv6.OK {
		t.Fatalf("ipv6 result = %+v, want a failure for a literal IPv4 address", check.IPv6)
	}
	var stored model.Node
	if err := db.First(&stored, n.Id).Error; err != nil {
		t.Fatal(err)
	}
	var storedCheck NodeIPCheck
	if err := json.Unmarshal([]byte(stored.IPCheck), &storedCheck); err != nil || storedCheck.IPv4 == nil || !storedCheck.IPv4.OK {
		t.Fatalf("stored ip_check = %q (err %v), want the IPv4 ok result", stored.IPCheck, err)
	}

	// The worker reports its interface addresses in /api/v1/status; the panel stores them.
	svc.SetNodeInterfacesFromStatus(n.Id, map[string]interface{}{
		"interfaces": map[string]interface{}{"ipv4": []interface{}{"192.0.2.10"}, "ipv6": []interface{}{"2a12:bec4::1"}},
	})
	if err := db.First(&stored, n.Id).Error; err != nil {
		t.Fatal(err)
	}
	if stored.IfaceIPv4 != `["192.0.2.10"]` || stored.IfaceIPv6 != `["2a12:bec4::1"]` {
		t.Fatalf("iface columns = %q / %q", stored.IfaceIPv4, stored.IfaceIPv6)
	}
	// Old workers send no interfaces block: stored values stay untouched.
	svc.SetNodeInterfacesFromStatus(n.Id, map[string]interface{}{"running": true})
	if err := db.First(&stored, n.Id).Error; err != nil {
		t.Fatal(err)
	}
	if stored.IfaceIPv4 != `["192.0.2.10"]` {
		t.Fatalf("interfaces were cleared by a status without the block: %q", stored.IfaceIPv4)
	}
}

// TestBalancerPoolBackendFamilySpecIntegration checks that the pool's
// backend_ip_version is applied to the rendered spec: an IPv6 pool switches its
// IPv4 node to the node's IPv6 address.
func TestBalancerPoolBackendFamilySpecIntegration(t *testing.T) {
	db := testdb.New(t)
	n := &model.Node{Name: "N1", Address: "http://192.0.2.10:8080", AddressIPv6: "http://[2a12:bec4::1]:8080", Enable: true, Status: "online"}
	if err := db.Create(n).Error; err != nil {
		t.Fatal(err)
	}
	in := &model.Inbound{UserId: 1, Enable: true, Port: 443, Protocol: model.VLESS, Remark: "in", Settings: "{}", StreamSettings: "{}", Sniffing: "{}"}
	if err := db.Create(in).Error; err != nil {
		t.Fatal(err)
	}
	if err := db.Create(&model.InboundNodeMapping{InboundId: in.Id, NodeId: n.Id, IncludeInSubscription: true}).Error; err != nil {
		t.Fatal(err)
	}
	bal := &model.Balancer{Name: "LB", Address: "lb.example.com", Engine: model.BalancerEngineHAProxy, Enable: true}
	if err := db.Create(bal).Error; err != nil {
		t.Fatal(err)
	}
	pool := &model.BalancerPool{BalancerId: bal.Id, InboundId: in.Id, ListenPort: 443, Algorithm: model.BalancerAlgoRoundRobin, SubEnabled: true, SubMode: model.BalancerSubReplace, AutoMembers: true, Enable: true, BackendIPVersion: model.IPVersionIPv6}
	if err := db.Create(pool).Error; err != nil {
		t.Fatal(err)
	}
	svc := &BalancerService{}
	full, err := svc.Get(bal.Id)
	if err != nil {
		t.Fatal(err)
	}
	sp, eps := svc.buildSpec(full)
	if len(sp.Pools) != 1 || len(sp.Pools[0].Members) != 1 {
		t.Fatalf("spec pools = %+v", sp.Pools)
	}
	if got := sp.Pools[0].Members[0].Host; got != "2a12:bec4::1" {
		t.Fatalf("ipv6 backend host = %q, want 2a12:bec4::1", got)
	}
	// The applied-endpoint map records exactly what went into the spec (used for
	// endpoint display and ping-weight matching instead of resolving DNS again).
	if ep := eps[pool.Id][n.Id]; ep.host != "2a12:bec4::1" || ep.port != 443 {
		t.Fatalf("endpoint map = %+v, want 2a12:bec4::1:443", ep)
	}
	// The agent accepted the IPv6 spec but its apply response was lost. A
	// matching status must repair the cached IPv4 target without another push.
	hash := sp.Hash()
	agent := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/api/v1/status" || r.Method != http.MethodGet {
			t.Errorf("unexpected agent call %s %s", r.Method, r.URL.Path)
		}
		_, _ = w.Write([]byte(`{"status":{"hash":"` + hash + `"}}`))
	}))
	defer agent.Close()
	if err := db.Model(bal).Update("api_address", agent.URL).Error; err != nil {
		t.Fatal(err)
	}
	balancerAppliedEndpoints.Store(bal.Id, appliedBalancerSpec{hash: "old", endpoints: balancerEndpointMap{pool.Id: {n.Id: {host: "192.0.2.10", port: 443}}}})
	defer balancerAppliedEndpoints.Delete(bal.Id)
	defer func() {
		balancerLiveMu.Lock()
		delete(balancerLive, bal.Id)
		balancerLiveMu.Unlock()
	}()
	svc.Reconcile()
	svc.PopulateBackendEndpoints(full)
	if got := full.Pools[0].Members[0].BackendHost; got != "2a12:bec4::1" {
		t.Fatalf("after reconcile: backend host = %q, want the confirmed IPv6 address", got)
	}
	// Switching the pool back to auto keeps the node's primary (IPv4) address.
	if err := db.Model(&model.BalancerPool{}).Where("id = ?", pool.Id).Update("backend_ip_version", model.IPVersionAuto).Error; err != nil {
		t.Fatal(err)
	}
	full, _ = svc.Get(bal.Id)
	sp = svc.buildSpecFor(full)
	if got := sp.Pools[0].Members[0].Host; got != "192.0.2.10" {
		t.Fatalf("auto backend host = %q, want 192.0.2.10", got)
	}
}

// TestNodeAPIURLAppliesSchemeRules covers the effective-scheme rule: a legacy node
// with Address="http://node.example" and UseTLS=true is really reached over https
// on port 443 (nodeRequestBaseURL), so the probe must use the same scheme/port.
func TestNodeAPIURLAppliesSchemeRules(t *testing.T) {
	n := &model.Node{Address: "http://node.example", UseTLS: true}
	if got := nodeAPIURL(n, n.Address); got != "https://node.example" {
		t.Fatalf("nodeAPIURL(http + UseTLS) = %q, want https://node.example", got)
	}
	if host, port := addressHostPort(nodeAPIURL(n, n.Address)); host != "node.example" || port != 443 {
		t.Fatalf("effective host:port = %s:%d, want node.example:443", host, port)
	}
	if got := nodeAPIURL(n, "http://[2001:db8::1]:8080"); got != "https://[2001:db8::1]:8080" {
		t.Fatalf("nodeAPIURL(ipv6 + UseTLS) = %q", got)
	}
	plain := &model.Node{Address: "http://192.0.2.10:8080"}
	if got := nodeAPIURL(plain, plain.Address); got != "http://192.0.2.10:8080" {
		t.Fatalf("nodeAPIURL(plain) = %q", got)
	}
}

// TestProbeTargetsKeepPerURLPorts guards the per-URL port rule: the IPv6 check must
// connect to the IPv6 URL's own port, not the primary URL's port.
func TestProbeTargetsKeepPerURLPorts(t *testing.T) {
	targets := probeTargets("http://192.0.2.10:8080", "http://[2001:db8::10]:9090")
	if len(targets) != 2 {
		t.Fatalf("targets = %+v, want 2", targets)
	}
	if targets[0].host != "192.0.2.10" || targets[0].port != 8080 || targets[1].host != "2001:db8::10" || targets[1].port != 9090 {
		t.Fatalf("targets = %+v", targets)
	}
	rev := reversedProbeTargets(targets)
	if rev[0].host != "2001:db8::10" || rev[0].port != 9090 {
		t.Fatalf("reversed targets = %+v", rev)
	}
}

// TestCheckNodeIPUsesIPv6URLPort checks the real dial: the IPv6 URL listens on its
// own port (different from the primary URL's port), and the IPv6 probe succeeds.
func TestCheckNodeIPUsesIPv6URLPort(t *testing.T) {
	ln4, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer ln4.Close()
	go func() {
		for {
			c, err := ln4.Accept()
			if err != nil {
				return
			}
			_ = c.Close()
		}
	}()
	ln6, err := net.Listen("tcp6", "[::1]:0")
	if err != nil {
		t.Skipf("IPv6 loopback unavailable: %v", err)
	}
	defer ln6.Close()
	go func() {
		for {
			c, err := ln6.Accept()
			if err != nil {
				return
			}
			_ = c.Close()
		}
	}()
	p4 := ln4.Addr().(*net.TCPAddr).Port
	p6 := ln6.Addr().(*net.TCPAddr).Port
	if p4 == p6 {
		t.Skip("ports coincide")
	}
	n := &model.Node{
		Address:     "http://127.0.0.1:" + strconv.Itoa(p4),
		AddressIPv6: "http://[::1]:" + strconv.Itoa(p6),
	}
	check, err := (&NodeService{}).CheckNodeIP(n)
	if err != nil {
		t.Fatal(err)
	}
	if check.IPv4 == nil || !check.IPv4.OK || check.IPv4.Address != "127.0.0.1" {
		t.Fatalf("ipv4 = %+v", check.IPv4)
	}
	if check.IPv6 == nil || !check.IPv6.OK || check.IPv6.Address != "::1" {
		t.Fatalf("ipv6 = %+v, want a successful dial to the IPv6 URL's own port %d", check.IPv6, p6)
	}
	if check.IPv4.Port != p4 || check.IPv6.Port != p6 {
		t.Fatalf("node ports = %d, %d", check.IPv4.Port, check.IPv6.Port)
	}
	agentCheck, err := (&BalancerService{}).CheckBalancerIP(&model.Balancer{ApiAddress: n.Address, ApiAddressIPv6: n.AddressIPv6})
	if err != nil || !agentCheck.IPv4.OK || !agentCheck.IPv6.OK || agentCheck.IPv4.Port != p4 || agentCheck.IPv6.Port != p6 {
		t.Fatalf("incorrect agent targets: %+v, %v", agentCheck, err)
	}
}

// TestPingWeightMatchesResolvedEndpoint covers the ping auto-weight lookup after
// backend_ip_version switched the member to its IPv6 literal: the agent reports
// that resolved host, so pingWeight must match it instead of the primary address.
func TestPingWeightMatchesResolvedEndpoint(t *testing.T) {
	var live AgentStatus
	raw := `{"pools":[{"id":7,"port":443,"proto":"tcp","members":[{"host":"2a12:bec4::1","port":443,"up":true,"sessions":0,"total":0,"rttMs":5}]}]}`
	if err := json.Unmarshal([]byte(raw), &live); err != nil {
		t.Fatal(err)
	}
	if got := pingWeight(&live, 7, "2a12:bec4::1", 443); got != 100 {
		t.Fatalf("pingWeight(resolved ipv6 host) = %d, want 100", got)
	}
	if got := pingWeight(&live, 7, "192.0.2.10", 443); got != weightFallback {
		t.Fatalf("pingWeight(unrelated host) = %d, want fallback %d", got, weightFallback)
	}
	if got := pingWeight(&live, 7, "2a12:bec4::1", 8443); got != weightFallback {
		t.Fatalf("pingWeight(wrong port) = %d, want fallback %d", got, weightFallback)
	}
}

// TestUpdateNodeHealthKeepsIPConfig guards the health-check writer: writing the
// health columns from a stale node snapshot must not revert a saved IPv6 config.
func TestUpdateNodeHealthKeepsIPConfig(t *testing.T) {
	db := testdb.New(t)
	n := &model.Node{Name: "N1", Address: "http://192.0.2.10:8080", AddressIPv6: "http://[2a12:bec4::9]:8080", IPVersion: model.IPVersionIPv6, Enable: true, Status: "unknown"}
	if err := db.Create(n).Error; err != nil {
		t.Fatal(err)
	}
	// The health check holds a stale snapshot: primary-only address and auto preference.
	stale := *n
	stale.AddressIPv6 = ""
	stale.IPVersion = model.IPVersionAuto
	stale.Status = "online"
	stale.ResponseTime = 42
	stale.LastCheck = 1234567890
	svc := &NodeService{}
	if err := svc.updateNodeHealth(stale.Id, stale.Status, stale.ResponseTime, stale.LastCheck); err != nil {
		t.Fatal(err)
	}
	var got model.Node
	if err := db.First(&got, n.Id).Error; err != nil {
		t.Fatal(err)
	}
	if got.Status != "online" || got.ResponseTime != 42 || got.LastCheck != 1234567890 {
		t.Fatalf("health columns = status %q rt %d lc %d", got.Status, got.ResponseTime, got.LastCheck)
	}
	if got.IPVersion != model.IPVersionIPv6 || got.AddressIPv6 != "http://[2a12:bec4::9]:8080" {
		t.Fatalf("health write reverted the IP config: ip_version=%q address_ipv6=%q", got.IPVersion, got.AddressIPv6)
	}
}

// TestBalancerBackendOverrideNotReplacedByNodeIPv6 guards the override contract: an
// explicit member AddressOverride resolves on its own and is never swapped for the
// node's IPv6 address; the node fallback only applies to members without an override.
func TestBalancerBackendOverrideNotReplacedByNodeIPv6(t *testing.T) {
	override := model.BalancerPoolMember{NodeId: 1, NodeAddr: "192.0.2.10", NodeAddrIPv6: "2a12:bec4::1", AddressOverride: "192.0.2.44"}
	if host, port := balancerBackendFamily(override, 8443, nil, model.IPVersionIPv6); host != "192.0.2.44" || port != 8443 {
		t.Fatalf("override with ipv6 family = %s:%d, want the override 192.0.2.44:8443", host, port)
	}
	if host, _ := balancerBackendFamily(override, 8443, nil, model.IPVersionAuto); host != "192.0.2.44" {
		t.Fatalf("override with auto = %s", host)
	}
	nodeOnly := model.BalancerPoolMember{NodeId: 2, NodeAddr: "192.0.2.10", NodeAddrIPv6: "2a12:bec4::1"}
	if host, _ := balancerBackendFamily(nodeOnly, 8443, nil, model.IPVersionIPv6); host != "2a12:bec4::1" {
		t.Fatalf("node member with ipv6 family = %s, want the node IPv6 address", host)
	}
}

// TestUpdateNodeAddressIPv6PresenceFlag covers the lost-update fix: address_ipv6 is
// written only when the request provided the field (presence flag), so a partial
// update never clears or overwrites a stored IPv6 URL with a stale copy.
func TestUpdateNodeAddressIPv6PresenceFlag(t *testing.T) {
	db := testdb.New(t)
	n := &model.Node{Name: "N1", Address: "http://192.0.2.10:8080", AddressIPv6: "http://[2a12:bec4::9]:8080", IPVersion: model.IPVersionIPv6, Enable: true}
	if err := db.Create(n).Error; err != nil {
		t.Fatal(err)
	}
	svc := &NodeService{}
	// Field omitted (presence flag false): the stored IPv6 URL stays untouched.
	if err := svc.UpdateNode(&model.Node{Id: n.Id, Name: "N1-renamed"}); err != nil {
		t.Fatal(err)
	}
	var got model.Node
	if err := db.First(&got, n.Id).Error; err != nil {
		t.Fatal(err)
	}
	if got.AddressIPv6 != "http://[2a12:bec4::9]:8080" {
		t.Fatalf("partial update changed address_ipv6: %q", got.AddressIPv6)
	}
	if got.Name != "N1-renamed" || got.IPVersion != model.IPVersionIPv6 {
		t.Fatalf("partial update: name=%q ip_version=%q", got.Name, got.IPVersion)
	}
	// Explicit empty value clears the field.
	if err := svc.UpdateNode(&model.Node{Id: n.Id, AddressIPv6: "", AddressIPv6Set: true}); err != nil {
		t.Fatal(err)
	}
	if err := db.First(&got, n.Id).Error; err != nil {
		t.Fatal(err)
	}
	if got.AddressIPv6 != "" {
		t.Fatalf("explicit clear kept address_ipv6: %q", got.AddressIPv6)
	}
	// Explicit value writes it (trimmed).
	if err := svc.UpdateNode(&model.Node{Id: n.Id, AddressIPv6: "  http://[2a12:bec4::7]:8080  ", AddressIPv6Set: true}); err != nil {
		t.Fatal(err)
	}
	if err := db.First(&got, n.Id).Error; err != nil {
		t.Fatal(err)
	}
	if got.AddressIPv6 != "http://[2a12:bec4::7]:8080" {
		t.Fatalf("address_ipv6 = %q", got.AddressIPv6)
	}
	// ip_version is written whenever provided, including a value equal to the earlier read.
	if err := svc.UpdateNode(&model.Node{Id: n.Id, IPVersion: model.IPVersionIPv4}); err != nil {
		t.Fatal(err)
	}
	if err := db.First(&got, n.Id).Error; err != nil {
		t.Fatal(err)
	}
	if got.IPVersion != model.IPVersionIPv4 {
		t.Fatalf("ip_version = %q, want ipv4", got.IPVersion)
	}
	if err := svc.UpdateNode(&model.Node{Id: n.Id, IPVersion: model.IPVersionIPv6}); err != nil {
		t.Fatal(err)
	}
	if err := db.First(&got, n.Id).Error; err != nil {
		t.Fatal(err)
	}
	if got.IPVersion != model.IPVersionIPv6 {
		t.Fatalf("ip_version = %q, want ipv6", got.IPVersion)
	}
}

// TestBalancerAppliedEndpointReusedForDisplay covers the DNS-consistency fix: the
// endpoint actually pushed to the agent (cached per balancer on apply) is reused for
// display instead of resolving the host again.
func TestBalancerAppliedEndpointReusedForDisplay(t *testing.T) {
	const balancerId, poolId, nodeId = 424242, 7, 3
	balancerAppliedEndpoints.Store(balancerId, appliedBalancerSpec{hash: "old", endpoints: balancerEndpointMap{poolId: {nodeId: {host: "192.0.2.77", port: 8443}}}})
	t.Cleanup(func() { balancerAppliedEndpoints.Delete(balancerId) })
	b := &model.Balancer{Id: balancerId, Engine: model.BalancerEngineHAProxy, Pools: []model.BalancerPool{{
		Id: poolId, InboundId: 1, InboundPort: 443, BackendIPVersion: model.IPVersionIPv6,
		Members: []model.BalancerPoolMember{{NodeId: nodeId, NodeAddr: "192.0.2.10", NodeAddrIPv6: "2a12:bec4::1", Enable: true}},
	}}}
	(&BalancerService{}).PopulateBackendEndpoints(b)
	m := b.Pools[0].Members[0]
	if m.BackendHost != "192.0.2.77" || m.BackendPort != 8443 {
		t.Fatalf("display endpoint = %s:%d, want the applied 192.0.2.77:8443", m.BackendHost, m.BackendPort)
	}
	// A member that is not in the applied map falls back to the current configuration.
	b.Pools[0].Members = append(b.Pools[0].Members, model.BalancerPoolMember{NodeId: 99, NodeAddr: "192.0.2.10", NodeAddrIPv6: "2a12:bec4::2", Enable: true})
	(&BalancerService{}).PopulateBackendEndpoints(b)
	if m2 := b.Pools[0].Members[1]; m2.BackendHost != "2a12:bec4::2" {
		t.Fatalf("fallback endpoint = %s, want the resolved node IPv6 2a12:bec4::2", m2.BackendHost)
	}
}

// TestProbeTargetsDropInvalidPort: an explicit out-of-range port must not turn into a
// probe of port 80/443; the target is dropped.
func TestProbeTargetsDropInvalidPort(t *testing.T) {
	if got := probeTargets("http://127.0.0.1:65536"); len(got) != 0 {
		t.Fatalf("invalid explicit port produced targets: %+v", got)
	}
	if got := probeTargets("http://127.0.0.1:65536", "http://127.0.0.1:8080"); len(got) != 1 || got[0].port != 8080 {
		t.Fatalf("targets = %+v, want only the valid 8080 target", got)
	}
}

// TestMeshAddressChangeInvalidatesIPCheck covers the mesh "node-ip" bridge: when the
// mesh reports a new host IP, the node/balancer address is rewritten directly (outside
// UpdateNode/Update), so the stored IP probe must be cleared in the same write.
func TestMeshAddressChangeInvalidatesIPCheck(t *testing.T) {
	db := testdb.New(t)
	if err := (&SettingService{}).SetMultiNodeMode(true); err != nil {
		t.Fatal(err)
	}
	// Balancer
	b := &model.Balancer{Name: "LB", Address: "192.0.2.30", ApiAddress: "http://192.0.2.30:8080", ApiAddressIPv6: "http://[2a12:bec4::30]:8080", IPVersion: model.IPVersionIPv6, IPCheck: `{"at":1}`, Engine: model.BalancerEngineHAProxy, Enable: true}
	if err := db.Create(b).Error; err != nil {
		t.Fatal(err)
	}
	payload, _ := json.Marshal(map[string]any{"uuid": fmt.Sprintf("balancer-%d", b.Id), "oldAddress": "192.0.2.30", "address": "192.0.2.40"})
	out, err := meshBridge(context.Background(), "node-ip", payload)
	if err != nil {
		t.Fatal(err)
	}
	if m, ok := out.(map[string]bool); !ok || !m["ok"] {
		t.Fatalf("balancer node-ip result = %v", out)
	}
	var gotB model.Balancer
	if err := db.First(&gotB, b.Id).Error; err != nil {
		t.Fatal(err)
	}
	if gotB.IPCheck != "" {
		t.Fatalf("balancer ip_check was not cleared on mesh address change: %q", gotB.IPCheck)
	}
	if hostNodeAddress(gotB.ApiAddress) != "192.0.2.40" {
		t.Fatalf("balancer api_address = %q", gotB.ApiAddress)
	}

	// Node
	n := &model.Node{Name: "N1", Address: "http://192.0.2.50:8080", AddressIPv6: "http://[2a12:bec4::50]:8080", IPVersion: model.IPVersionIPv6, IPCheck: `{"at":1}`, Enable: true}
	if err := db.Create(n).Error; err != nil {
		t.Fatal(err)
	}
	payload2, _ := json.Marshal(map[string]any{"uuid": fmt.Sprintf("node-%d", n.Id), "oldAddress": "192.0.2.50", "address": "192.0.2.60"})
	out, err = meshBridge(context.Background(), "node-ip", payload2)
	if err != nil {
		t.Fatal(err)
	}
	if m, ok := out.(map[string]bool); !ok || !m["ok"] {
		t.Fatalf("node node-ip result = %v", out)
	}
	var gotN model.Node
	if err := db.First(&gotN, n.Id).Error; err != nil {
		t.Fatal(err)
	}
	if gotN.IPCheck != "" {
		t.Fatalf("node ip_check was not cleared on mesh address change: %q", gotN.IPCheck)
	}
	if hostNodeAddress(gotN.Address) != "192.0.2.60" {
		t.Fatalf("node address = %q", gotN.Address)
	}
}

func TestBalancerIPv6SchemeAndInstallPort(t *testing.T) {
	b := &model.Balancer{Name: "LB", Address: "example.test", ApiAddress: "https://primary.example.test:8080", ApiAddressIPv6: "[2001:db8::10]:9090", IPVersion: "ipv6"}
	if err := normalizeBalancer(b); err != nil {
		t.Fatal(err)
	}
	if got := balancerAgentBaseURL(b); got != "https://[2001:db8::10]:9090" {
		t.Errorf("alternate %q lost HTTPS", got)
	}
	if port := BalancerInstallPort(b); port != 9090 {
		t.Fatal(port)
	}
	b.IPVersion = "auto"
	if port := BalancerInstallPort(b); port != 8080 {
		t.Fatal(port)
	}
	if got := balancerIPv6URL(b.ApiAddress, "http://[::1]:8090"); got != "http://[::1]:8090" {
		t.Errorf("explicit scheme changed: %s", got)
	}
}

func TestBalancerIPVersionPartialUpdate(t *testing.T) {
	testdb.New(t)
	svc := &BalancerService{}
	b := &model.Balancer{Name: "LB", Address: "example.test", ApiAddress: "https://primary.example.test:8080", ApiAddressIPv6: "https://[2001:db8::10]:9090", IPVersion: "ipv6"}
	if err := svc.Add(b); err != nil {
		t.Fatal(err)
	}
	edit := &model.Balancer{Id: b.Id, Name: "edited", Address: b.Address, ApiAddress: b.ApiAddress}
	if err := svc.Update(edit); err != nil {
		t.Fatal(err)
	}
	fresh, err := svc.Get(b.Id)
	if err != nil {
		t.Fatal(err)
	}
	if fresh.ApiAddressIPv6 != b.ApiAddressIPv6 || fresh.IPVersion != "ipv6" {
		t.Errorf("IPv6 preference on old client save: %q, URL %q", fresh.IPVersion, fresh.ApiAddressIPv6)
	}
	edit.ApiAddressIPv6Set = true
	if err := svc.Update(edit); err == nil {
		t.Fatal("cleared the only selected IPv6 target")
	}
	edit.IPVersion = model.IPVersionAuto
	if err := svc.Update(edit); err != nil {
		t.Fatal(err)
	}
	fresh, err = svc.Get(b.Id)
	if err != nil || fresh.ApiAddressIPv6 != "" || fresh.IPVersion != model.IPVersionAuto {
		t.Fatalf("explicit clear failed: %v", err)
	}
}

func TestDiagnosticSelectionUsesIPv6(t *testing.T) {
	db := testdb.New(t)
	n := &model.Node{Name: "node", Address: "https://primary.example.test:8080", AddressIPv6: "https://[2001:db8::10]:9090", UseTLS: true, IPVersion: "ipv6", Enable: true}
	if err := db.Create(n).Error; err != nil {
		t.Fatal(err)
	}
	nodes, err := diagnosticSelection(context.Background(), "", fmt.Sprintf("#%d", n.Id))
	if err != nil || len(nodes) != 1 {
		t.Fatalf("node not loaded %v", err)
	}
	if got := nodeRequestBaseURL(&nodes[0]); got != n.AddressIPv6 {
		t.Errorf("diagnostic endpoint = %q", got)
	}
}

func TestPingEndpointsSkipMixedGenerations(t *testing.T) {
	live := &AgentStatus{Hash: "A"}
	a := appliedBalancerSpec{hash: "A", endpoints: balancerEndpointMap{7: {3: {host: "192.0.2.1", port: 443}}}}
	if pingEndpoints(live, a, 7)[3].host != "192.0.2.1" {
		t.Fatal("missing matching endpoint")
	}
	if pingEndpoints(&AgentStatus{Hash: "B"}, a, 7) != nil || pingEndpoints(nil, a, 7) != nil || pingEndpoints(live, appliedBalancerSpec{}, 7) != nil {
		t.Fatal("mixed endpoints and status across specs")
	}
}

func TestProbeIPFamiliesShareDeadlineWithoutStarvation(t *testing.T) {
	targets := []probeTarget{{host: "primary", port: 8080}, {host: "alternate", port: 9090}}
	for _, slow := range []string{model.IPVersionIPv4, model.IPVersionIPv6} {
		t.Run(slow, func(t *testing.T) {
			ctx, cancel := context.WithTimeout(t.Context(), 2*time.Second)
			defer cancel()
			check := probeIPFamilies(ctx, targets, func(ctx context.Context, candidates []probeTarget, family string) *NodeIPFamilyResult {
				if family == slow {
					<-ctx.Done()
				} else {
					// Release the slow probe after capturing a successful result.
					// A sequential implementation would hit the deadline first.
					defer cancel()
				}
				return &NodeIPFamilyResult{Address: candidates[0].host, Port: candidates[0].port, OK: ctx.Err() == nil}
			})
			if check.Port != 8080 || check.IPv4.Port != 8080 || check.IPv4.Address != "primary" || check.IPv6.Port != 9090 || check.IPv6.Address != "alternate" {
				t.Fatalf("changed family preference or ports: v4=%+v v6=%+v", check.IPv4, check.IPv6)
			}
			if check.IPv4.OK != (slow != model.IPVersionIPv4) || check.IPv6.OK != (slow != model.IPVersionIPv6) {
				t.Fatalf("a slow %s blocked its peer: v4=%+v v6=%+v", slow, check.IPv4, check.IPv6)
			}
		})
	}
}
