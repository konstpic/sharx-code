package service

import (
	"context"
	"strings"
	"testing"

	"github.com/konstpic/sharx-code/v2/database/model"
	"github.com/konstpic/sharx-code/v2/database/testdb"
)

func TestAssistantSubpageFormatsAndReviewedQR(t *testing.T) {
	db := testdb.New(t)
	ctx := context.Background()
	const secret = "fixture-private-header"
	doc := `{"schemaVersion":"sharx-v2","showQrCodes":true,"blocks":[{},{}],"locales":["en"],"headers":"` + secret + `"}`
	row := model.SubscriptionPageConfig{UUID: defaultSubpageConfigUUID, Name: "test", ConfigJSON: doc}
	if e := db.Save(&row).Error; e != nil {
		t.Fatal(e)
	}
	if assistantSectionQuestion("Какие форматы подписки доступны?") != "sub" {
		t.Fatal("missing intent")
	}
	r, e := assistantSectionReport(ctx, "en", "sub")
	if e != nil || !strings.Contains(r.Text, "2 blocks") || !strings.Contains(r.Text, "Clash/Mihomo") || strings.Contains(r.Text, secret) {
		t.Fatal(r.Text, e)
	}
	step := AssistantStep{Tool: "set_subpage_qr", Value: "false"}
	if e := prepareSubpageQR(&step); e != nil {
		t.Fatal(e)
	}
	if step.Before != "true" {
		t.Fatal(step.Before)
	}
	if _, _, e = applySubpageQR(ctx, step); e != nil {
		t.Fatal(e)
	}
	if _, _, e = applySubpageQR(ctx, step); e == nil {
		t.Fatal("stale previous state accepted")
	}
	s, e := readAssistantSubpage(ctx)
	if e != nil || s.QR || s.Blocks != 2 {
		t.Fatal(s, e)
	}
	var still string
	if e = db.Model(&row).Select("config_json->>'headers'").Scan(&still).Error; e != nil || still != secret {
		t.Fatal("unrelated field lost", e)
	}
}
