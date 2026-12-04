package service

import (
	"strings"
	"testing"

	"github.com/konstpic/sharx-code/v2/node/telemt"
)

func TestAssistantTelemtDCSnapshotIsScoped(t *testing.T) {
	snapshot := []telemt.InstanceDCStatus{
		{InboundId: 7, Available: true, DCs: []telemt.DCRow{{State: telemt.DCStateUp}}},
		{InboundId: 2, Available: true, Tag: "private-name", Detail: "private-detail", SnapshotAt: 60,
			DCs:       []telemt.DCRow{{State: telemt.DCStateDown, EndpointList: []telemt.DCEndpoint{{Endpoint: "private-address"}}}},
			Upstreams: &telemt.UpstreamSummary{Configured: 3, Healthy: 2, Unhealthy: 1, ConnectFail: 10}},
	}
	report := assistantTelemtDCReport(snapshot, 2, "en")
	for _, expected := range []string{"up 0, degraded 0, down 1", "configured 3, healthy 2, unhealthy 1", "failures since startup: 10", "1970-01-01T00:01:00Z"} {
		if !strings.Contains(report, expected) {
			t.Fatalf("report missing %q: %s", expected, report)
		}
	}
	if strings.Contains(report, "private-") {
		t.Fatal("private Telemt metadata in report")
	}
	if got := assistantTelemtDCReport(snapshot, 3, "en"); !strings.Contains(got, "no snapshot") {
		t.Fatal(got)
	}
	snapshot[1].Available = false
	snapshot[1].Reason = "api_disabled"
	if got := assistantTelemtDCReport(snapshot, 2, "en"); !strings.Contains(got, "disabled") || strings.Contains(got, "down 1") {
		t.Fatal(got)
	}
}
