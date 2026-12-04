package service

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	"github.com/konstpic/sharx-code/v2/database/model"
	"github.com/konstpic/sharx-code/v2/database/testdb"
)

func TestAssistantGeoAndOutboundLookup(t *testing.T) {
	db := testdb.New(t)
	const secret = "private-auth-fixture"
	for _, out := range []model.Outbound{
		{UserId: 1, Remark: "Office gateway", Tag: "off-egress", Protocol: "socks", Settings: secret},
		{UserId: 2, Remark: "off-egress", Tag: "other-office", Protocol: "http", Settings: secret},
	} {
		if err := db.Create(&out).Error; err != nil {
			t.Fatal(err)
		}
	}
	step := AssistantStep{Tool: "rename_outbound", OutboundID: 1, Name: "Evening Egress"}
	if _, _, err := assistantExecute(context.Background(), 2, step); err == nil {
		t.Fatal("cross-owner rename")
	}
	if _, _, err := assistantExecute(context.Background(), 1, step); err != nil {
		t.Fatal(err)
	}
	var updated model.Outbound
	if err := db.First(&updated, step.OutboundID).Error; err != nil || updated.Tag != "off-egress" || updated.Remark != step.Name || updated.Settings != secret {
		t.Fatal("rename altered routing or authentication")
	}
	for i, owner := range []int{1, 2} {
		file := model.GeofileAsset{UserId: owner, FileType: "geosite", DisplayName: "Domain catalogue", FilePath: []string{"a", "b"}[i], SourceURL: secret, Sha256: strings.Repeat("a", 64), SizeBytes: 1234, IsActive: true}
		if err := db.Create(&file).Error; err != nil {
			t.Fatal(err)
		}
	}
	for _, tc := range []struct{ resource, search, key, value string }{
		{"outbounds", "OFF-EGRESS", "outboundTag", "off-egress"},
		{"geofiles", "Geosite", "storedSha256", strings.Repeat("a", 64)},
	} {
		got, err := assistantReadPanel(context.Background(), 1, assistantRead{Resource: tc.resource, Search: tc.search})
		if err != nil || got.Count != 1 || len(got.Details) != 1 {
			t.Fatalf("lookup %s: count %d, %v", tc.resource, got.Count, err)
		}
		if got.Details[0].Observed.(map[string]any)[tc.key] != tc.value {
			t.Fatal("incorrect saved detail", tc.resource)
		}
		encoded, err := json.Marshal(got)
		if err != nil || strings.Contains(string(encoded), secret) {
			t.Fatal("unfiltered private configuration")
		}
	}
}
