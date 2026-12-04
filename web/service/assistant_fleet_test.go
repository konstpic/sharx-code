package service

import (
	"context"
	"strings"
	"testing"

	"github.com/konstpic/sharx-code/v2/database"
	"github.com/konstpic/sharx-code/v2/database/model"
	"github.com/konstpic/sharx-code/v2/database/testdb"
)

func TestAssistantFleetSections(t *testing.T) {
	testdb.New(t)
	t.Setenv("XUI_MESH_STATE_DIR", t.TempDir())
	ctx := context.Background()
	s := SettingService{}
	for q, want := range map[string]string{"покажи статистику нод": "nodes/statistics", "География узлов?": "nodes/geography", "Show mesh status": "nodes/mesh", "Покажи статистику нод и создай клиента": ""} {
		if got := assistantSectionQuestion(q); got != want {
			t.Errorf("%q => %q", q, got)
		}
	}
	if err := s.setString("multiNodeMode", "false"); err != nil {
		t.Fatal(err)
	}
	r, err := assistantSectionReport(ctx, "en", "nodes/statistics")
	if err != nil || r.Page != "settings/general" {
		t.Fatalf("mode guard: %v", err)
	}
	if err = s.setString("multiNodeMode", "true"); err != nil {
		t.Fatal(err)
	}
	lat, lng := 1.0, 2.0
	if err := database.GetDB().Create(&model.Node{Name: "n", ApiKey: "test-secret", GeoLat: &lat, GeoLng: &lng, Up: 42, Down: 51, AllTime: 102}).Error; err != nil {
		t.Fatal(err)
	}
	for page, want := range map[string]string{"nodes/geography": "1 of 1", "nodes/statistics": "Upload · 42 B", "nodes/mesh": "Probe interval · 30 s"} {
		r, err := assistantSectionReport(ctx, "en", page)
		if err != nil || !strings.Contains(r.Text, want) || strings.Contains(r.Text, "test-secret") {
			t.Errorf("report %s: %v %q", page, err, r.Text)
		}
	}
	steps := []AssistantStep{{Tool: "set_mesh_interval", Value: "45"}}
	if err := validateAssistantPlan(1, assistantInventory{Multi: true}, steps); err != nil || steps[0].Before != "30" {
		t.Fatalf("preview: %v", err)
	}
	if _, _, err := applyAssistantMeshInterval(steps[0]); err != nil {
		t.Fatal(err)
	}
	if _, _, err := applyAssistantMeshInterval(steps[0]); err == nil {
		t.Error("allowed stale save")
	}
	if _, err := meshInterval("5"); err == nil {
		t.Error("invalid interval accepted")
	}
	r, err = assistantSectionReport(ctx, "en", "nodes/mesh")
	if err != nil || !strings.Contains(r.Text, "45 s") {
		t.Fatalf("readback: %v", err)
	}
}

func TestAssistantRenameNodeOnlyChangesName(t *testing.T) {
	testdb.New(t)
	ctx := context.Background()
	db := database.GetDB()
	lat, lng := 13.0, 40.0
	n := model.Node{Name: "North", Enable: true, GeoLat: &lat, GeoLng: &lng, UseTLS: true, BandwidthMbps: 500, ApiKey: "test-secret"}
	if err := db.Create(&n).Error; err != nil {
		t.Fatal(err)
	}
	automatic := model.Host{Name: "North", Kind: model.HostKindPlacement, NodeId: &n.Id}
	custom := model.Host{Name: "Manual label", Kind: model.HostKindPlacement, NodeId: &n.Id, Customized: true}
	for _, h := range []*model.Host{&automatic, &custom} {
		if err := db.Create(h).Error; err != nil {
			t.Fatal(err)
		}
	}
	steps := []AssistantStep{{Tool: "rename_node", NodeID: n.Id, Name: "South"}}
	if err := validateAssistantPlan(1, assistantInventory{}, steps); err == nil {
		t.Fatal("rename permitted in single-node mode")
	}
	if err := (&SettingService{}).setString("multiNodeMode", "true"); err != nil {
		t.Fatal(err)
	}
	if err := validateAssistantPlan(1, assistantInventory{Multi: true}, steps); err != nil || steps[0].Before != "North" {
		t.Fatalf("preview: %v", err)
	}
	if _, _, err := assistantExecute(ctx, 1, steps[0]); err != nil {
		t.Fatal(err)
	}
	var saved model.Node
	if err := db.First(&saved, n.Id).Error; err != nil || saved.Name != "South" || !saved.Enable || !saved.UseTLS || saved.BandwidthMbps != 500 || saved.GeoLat == nil || *saved.GeoLat != lat || saved.GeoLng == nil || *saved.GeoLng != lng || saved.ApiKey != n.ApiKey {
		t.Fatalf("name-only update: %v", err)
	}
	if _, _, err := assistantExecute(ctx, 1, steps[0]); err == nil {
		t.Fatal("stale plan was allowed")
	}
	for id, expected := range map[int]string{automatic.Id: "South", custom.Id: "Manual label"} {
		var got model.Host
		if err := db.First(&got, id).Error; err != nil || got.Name != expected {
			t.Fatalf("placement label #%d: %v", id, err)
		}
	}

	// A constraint error from the host update must roll back the preceding node write.
	if err := db.Exec("ALTER TABLE hosts ADD CONSTRAINT test_reject_label CHECK (name <> 'Rejected')").Error; err != nil {
		t.Fatal(err)
	}
	s := AssistantStep{Tool: "rename_node", NodeID: n.Id, Name: "Rejected", Before: "South"}
	if _, _, err := assistantExecute(ctx, 1, s); err == nil {
		t.Fatal("expected placement update to fail")
	}
	if err := db.First(&saved, n.Id).Error; err != nil || saved.Name != "South" {
		t.Fatalf("failed placement rename changed node: %v", err)
	}

}
