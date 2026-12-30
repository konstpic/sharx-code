package service

import (
	"context"
	"strings"
	"testing"

	"github.com/konstpic/sharx-code/v2/database/model"
	"github.com/konstpic/sharx-code/v2/database/testdb"
)

func TestAssistantSettingsRevisionTracksApprovingOperator(t *testing.T) {
	db := testdb.New(t)
	ctx := context.Background()
	user := model.User{Id: 717, Username: "assistant-reviewer", Enabled: true}
	if err := db.Create(&user).Error; err != nil {
		t.Fatal(err)
	}
	InvalidateRBAC()
	t.Cleanup(InvalidateRBAC)
	svc := SettingService{}
	if err := svc.setBool("assistantEnabled", true); err != nil {
		t.Fatal(err)
	}
	if err := db.Exec("DELETE FROM settings WHERE key='pageSize'").Error; err != nil {
		t.Fatal(err)
	}
	a := &Assistant{}
	// The approving operator and the resource owner must not be conflated.
	const owner = 1
	run := func(reply AssistantReply, wantFailure bool) {
		t.Helper()
		if reply.Plan == nil {
			t.Fatal("missing plan")
		}
		result, executed, err := a.Step(ctx, user.Id, reply.Plan.ID, 0)
		if err != nil || !executed || result.Error != wantFailure {
			t.Fatalf("step failed: %+v %v", result, err)
		}
	}
	setting := func(before, value string) AssistantReply {
		t.Helper()
		reply, err := a.proposal(ctx, user.Id, owner, "en", []AssistantStep{{Tool: "set_setting", Setting: "pageSize", Before: before, Value: value}})
		if err != nil {
			t.Fatal(err)
		}
		return reply
	}
	collector := func(request string) AssistantReply {
		t.Helper()
		reply, ok, err := a.grafanaDraft(ctx, user.Id, owner, "en", request)
		if err != nil || !ok {
			t.Fatalf("collector draft unavailable: %v", err)
		}
		return reply
	}
	const endpoint = "http://127.0.0.1:3100/loki/api/v1/push"
	run(setting(defaultValueMap["pageSize"], "37"), false)
	run(setting("37", "37"), false)
	run(setting("17", "45"), true)
	run(collector("Set Loki "+endpoint), false)
	var rows []settingRecord
	if err := db.Order("id").Find(&rows).Error; err != nil {
		t.Fatal(err)
	}
	if len(rows) != 2 || rows[0].Fields != "pageSize" || rows[1].Fields != "grafanaLokiUrl" {
		t.Fatalf("unexpected revisions: %d", len(rows))
	}
	for _, row := range rows {
		if row.Actor != user.Username {
			t.Fatalf("wrong actor %q", row.Actor)
		}
		if strings.Contains(row.Snapshot+row.Changes, endpoint) {
			t.Fatal("collector endpoint leaked into history")
		}
	}
	// If history persistence fails, neither write path may commit the setting.
	if err := db.Exec("ALTER TABLE panel_setting_revisions ADD CONSTRAINT reject_assistant_revision CHECK (actor <> 'assistant-reviewer') NOT VALID").Error; err != nil {
		t.Fatal(err)
	}
	run(setting("37", "45"), true)
	run(collector("Clear Loki endpoint"), true)
	if value, err := svc.getString("pageSize"); err != nil || value != "37" {
		t.Fatal("setting escaped failed revision", err)
	}
	if value, err := svc.getString("grafanaLokiUrl"); err != nil || value != endpoint {
		t.Fatal("collector escaped failed revision", err)
	}
}
