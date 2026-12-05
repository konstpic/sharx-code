package service

import (
	"testing"
	"time"

	"github.com/konstpic/sharx-code/v2/node/amneziawg"
	"github.com/konstpic/sharx-code/v2/node/amneziawg/probe"
)

func TestAWGRepairOfferRequiresOneFreshPermittedMeasurement(t *testing.T) {
	measured := amneziawg.ProbeAttempt{Result: probe.Result{SmallDatagramOK: true, SmallOK: true, Status: "partial", FileBytes: 2048}, After: amneziawg.PeerStatus{RX: 64, TX: 4096}}
	e := awgIncidentEvidence{path: AssistantStep{offerAWGRepair: true}, measured: time.Now(), transfer: assistantAWGMeasurement{Route: [32]byte{3}, Attempts: []amneziawg.ProbeAttempt{measured, measured}}}
	r := AssistantResult{observation: &incidentObservation{awg: &e}}
	if awgRepairEvidence([]AssistantResult{r}) != &e {
		t.Fatal("single measured case did not generate offer")
	}
	if awgRepairEvidence([]AssistantResult{r, r}) != nil {
		t.Fatal("ambiguous case generated write")
	}
	e.path.offerAWGRepair = false
	if awgRepairEvidence([]AssistantResult{r}) != nil {
		t.Fatal("read-only request generated write")
	}
	e.path.offerAWGRepair = true
	e.measured = time.Now().Add(-awgEvidenceLifetime - time.Second)
	if awgRepairEvidence([]AssistantResult{r}) != nil {
		t.Fatal("stale observation generated write")
	}
}
