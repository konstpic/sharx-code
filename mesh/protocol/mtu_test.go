package protocol

import (
	"encoding/json"
	"strings"
	"testing"
)

// Observations written by agents that predate the MTU settings carry no mtu.
func TestObservationWithoutMTUStillDecodes(t *testing.T) {
	for _, body := range []string{`{"ts":1,"links":{"n2":{"ok":true,"rtt":1.5,"loss":0}},"load":0.1}`, `{"ts":1,"links":{},"ip":"203.0.113.1","load":0,"mtu_error":{"n2":"route get failed"}}`} {
		var o Observation
		if e := json.Unmarshal([]byte(body), &o); e != nil || o.MTU != nil {
			t.Fatalf("%s: %+v %v", body, o, e)
		}
	}
	var o Observation
	if e := json.Unmarshal([]byte(`{"ts":1,"links":{},"load":0,"mtu":{"n2":1420,"n3":1280},"mtu_error":{"n3":"link show failed"}}`), &o); e != nil {
		t.Fatal(e)
	}
	if o.MTU["n2"] != 1420 || o.MTUErrors["n3"] != "link show failed" {
		t.Fatalf("%+v", o)
	}
	b, _ := json.Marshal(o)
	var back Observation
	if e := json.Unmarshal(b, &back); e != nil || back.MTU["n3"] != 1280 {
		t.Fatalf("round trip: %s %v", b, e)
	}
	// An agent without a single peer reports an empty map, and it survives
	// the round trip: that is what tells it from an agent that reports no MTU.
	b, _ = json.Marshal(Observation{MTU: map[string]int{}})
	var empty Observation
	if e := json.Unmarshal(b, &empty); e != nil || empty.MTU == nil || len(empty.MTU) != 0 {
		t.Fatalf("empty mtu map lost: %s %v", b, e)
	}
	// An observation without errors must not grow an empty mtu_error key.
	b, _ = json.Marshal(Observation{MTU: map[string]int{"n2": 1}})
	var clean Observation
	if strings.Contains(string(b), "mtu_error") || json.Unmarshal(b, &clean) != nil || clean.MTUErrors != nil {
		t.Fatalf("unexpected mtu_error: %s", b)
	}
}

func TestClampMTU(t *testing.T) {
	for v, want := range map[int]int{0: MTUDefault, -5: MTUMin, 1279: MTUMin, 1280: 1280, 1308: 1308, 1420: 1420, 1421: MTUMax, 99999: MTUMax} {
		if got := ClampMTU(v); got != want {
			t.Errorf("ClampMTU(%d) = %d, want %d", v, got, want)
		}
	}
	for v, want := range map[int]bool{0: false, 1279: false, 1280: true, 1420: true, 1421: false} {
		if ValidMTU(v) != want {
			t.Errorf("ValidMTU(%d) = %v", v, !want)
		}
	}
	for _, tc := range []struct{ path, overhead, want int }{{1500, MTUOverhead4, 1420}, {1400, MTUOverhead4, 1340}, {1340, MTUOverhead4, 1280}, {1300, MTUOverhead4, 1280}, {1500, MTUOverhead6, 1420}, {1380, MTUOverhead6, 1300}} {
		if got := LinkMTU(tc.path, tc.overhead); got != tc.want {
			t.Errorf("LinkMTU(%d,%d) = %d, want %d", tc.path, tc.overhead, got, tc.want)
		}
	}
	if QUICMinMTU != 1308 {
		t.Fatalf("QUIC threshold moved: %d", QUICMinMTU)
	}
}
