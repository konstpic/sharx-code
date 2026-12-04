package service

import (
	"strings"
	"testing"

	"github.com/konstpic/sharx-code/v2/node/amneziawg"
)

func TestWGIncidentSeparatesHandshakeAndTransfer(t *testing.T) {
	for _, test := range []struct {
		p    amneziawg.PeerStatus
		want string
	}{{amneziawg.PeerStatus{Status: "observed", RX: 17, TX: 33}, "17 bytes received"}, {amneziawg.PeerStatus{Status: "observed", Handshake: 1}, "1970-01-01 00:00:01 UTC"}, {amneziawg.PeerStatus{Status: "observed"}, "recorded no handshake"}, {amneziawg.PeerStatus{Status: "unavailable"}, "unavailable"}, {amneziawg.PeerStatus{Status: "not_running"}, "no running"}} {
		text := describeWGPeer(test.p, "en")
		if !strings.Contains(text, test.want) {
			t.Fatal(text)
		}
		if test.p.Status == "observed" && !strings.Contains(text, "Delivery of a specific client packet was not tested") {
			t.Fatal(text)
		}
	}
	p := wgIncidentPeer{ClientEmail: "qa", Name: "different"}
	if p.matches("qa") || !p.matches("different") {
		t.Fatal("peer matching must follow the sidecar’s name precedence")
	}
}
