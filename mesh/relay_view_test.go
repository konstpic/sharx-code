package mesh

import (
	"encoding/json"
	"strings"
	"testing"
)

func TestRelayViewHostIDs(t *testing.T) {
	c := &Controller{dir: t.TempDir(), relays: map[string]*RelayState{"east": {On: true, Saved: []HostPlan{{UUID: "host-3", Address: "private.example", SNI: "private.example"}, {UUID: "anything-4"}, {UUID: "host-0"}}}}}
	c.publish()
	view := c.status().(map[string]any)["relays"]
	raw, err := json.Marshal(view)
	if err != nil || !strings.Contains(string(raw), `"hostIds":[3]`) || strings.Contains(string(raw), "private.example") {
		t.Fatalf("invalid public relay view: %s (%v)", raw, err)
	}
}
