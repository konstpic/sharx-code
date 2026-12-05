package service

import (
	"github.com/konstpic/sharx-code/v2/node/amneziawg"
	"github.com/konstpic/sharx-code/v2/node/amneziawg/probe"
	"testing"
)

func TestAWGProofNeedsTwoPartialFilesAndSizeDiscrimination(t *testing.T) {
	a := amneziawg.ProbeAttempt{Result: probe.Result{Status: "partial", SmallOK: true, SmallDatagramOK: true, FileBytes: 2048}, Before: amneziawg.PeerStatus{RX: 10, TX: 20}, After: amneziawg.PeerStatus{RX: 2000, TX: 3200}}
	m := assistantAWGMeasurement{Route: [32]byte{1}, Attempts: []amneziawg.ProbeAttempt{a, a}}
	if !m.supportsMTURepair() || m.verified() {
		t.Fatal("missing failed A/A evidence")
	}
	m.Attempts[1].LargeDatagramOK = true
	if m.supportsMTURepair() {
		t.Fatal("no differential")
	}
	a.Status = "verified"
	a.FileBytes = amneziawg.ProbeFileBytes
	a.SHA256 = amneziawg.ProbeFileSHA256
	m.Attempts = []amneziawg.ProbeAttempt{a, a}
	if !m.verified() {
		t.Fatal("two verified transfers expected")
	}
	m.Attempts[0].SHA256 = "wrong"
	if m.verified() {
		t.Fatal("bad SHA")
	}
}
