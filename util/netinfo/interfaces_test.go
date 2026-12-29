package netinfo

import (
	"encoding/json"
	"net"
	"strings"
	"testing"
)

func TestHostInterfacesShape(t *testing.T) {
	ifc := HostInterfaces()
	// Both families are always present as arrays so the JSON shape is stable for the panel.
	if ifc.IPv4 == nil || ifc.IPv6 == nil {
		t.Fatalf("interfaces must expose ipv4 and ipv6 arrays: %+v", ifc)
	}
	raw, err := json.Marshal(ifc)
	if err != nil {
		t.Fatal(err)
	}
	var back map[string][]string
	if err := json.Unmarshal(raw, &back); err != nil {
		t.Fatal(err)
	}
	if _, ok := back["ipv4"]; !ok {
		t.Fatalf("json has no ipv4 key: %s", raw)
	}
	if _, ok := back["ipv6"]; !ok {
		t.Fatalf("json has no ipv6 key: %s", raw)
	}
	for _, s := range append(append([]string{}, ifc.IPv4...), ifc.IPv6...) {
		if strings.Contains(s, "[") || strings.Contains(s, "]") {
			t.Fatalf("literal must not be bracketed: %q", s)
		}
		ip := net.ParseIP(s)
		if ip == nil {
			t.Fatalf("not an IP literal: %q", s)
		}
		if ip.IsLoopback() || ip.IsLinkLocalUnicast() {
			t.Fatalf("loopback/link-local address leaked: %q", s)
		}
	}
}
