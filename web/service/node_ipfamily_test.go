package service

import (
	"context"
	"encoding/json"
	"net"
	"strconv"
	"testing"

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
	sp := svc.buildSpecFor(full)
	if len(sp.Pools) != 1 || len(sp.Pools[0].Members) != 1 {
		t.Fatalf("spec pools = %+v", sp.Pools)
	}
	if got := sp.Pools[0].Members[0].Host; got != "2a12:bec4::1" {
		t.Fatalf("ipv6 backend host = %q, want 2a12:bec4::1", got)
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
