package controller

import (
	"encoding/json"
	"testing"
)

func TestBalancerUpdateIPv6Presence(t *testing.T) {
	for _, tc := range []struct {
		body  string
		set   bool
		value string
	}{
		{`{"name":"lb"}`, false, ""},
		{`{"name":"lb","apiAddressIpv6":""}`, true, ""},
		{`{"name":"lb","apiAddressIpv6":"[::1]:8080"}`, true, "[::1]:8080"},
	} {
		var edit balancerUpdate
		if err := json.Unmarshal([]byte(tc.body), &edit); err != nil {
			t.Fatal(err)
		}
		if edit.Name != "lb" || (edit.IPv6 != nil) != tc.set || (tc.set && *edit.IPv6 != tc.value) {
			t.Errorf("incorrect IPv6 presence in %s", tc.body)
		}
	}
}
