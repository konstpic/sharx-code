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

func TestAssistantSubscriptionTextRequiresExplicitPageAndLiteral(t *testing.T) {
	s := AssistantScreen{Page: "clients", Pages: []string{"clients", "settings/subscription"}}
	const goal = "Добавь текстовый блок в макет страницы подписки «Установка клиента»"
	if r, ok := assistantSubscriptionText(goal, s, "ru"); !ok || !r.Inspect || r.Page != "settings/subscription" {
		t.Fatal(r)
	}
	s.Page = "settings/subscription"
	if r, ok := assistantSubscriptionText(goal, s, "ru"); !ok || r.SubscriptionText != "Установка клиента" {
		t.Fatal(r)
	}
	for _, q := range []string{"Как " + goal, "Не " + goal, "Добавь текст на страницу подписки «{{user.username}}»"} {
		if _, ok := assistantSubscriptionText(q, s, "ru"); ok {
			t.Fatal(q)
		}
	}
	s.Pages = []string{"clients"}
	if _, ok := assistantSubscriptionText(goal, s, "ru"); ok {
		t.Fatal("unavailable editor")
	}
}

func TestReviewedSubscriptionPageSavePreservesConcurrentEdits(t *testing.T) {
	db := testdb.New(t)
	s := SubscriptionPageConfigService{}
	if err := s.EnsureDefault(); err != nil {
		t.Fatal(err)
	}
	before, err := s.GetByUUID(defaultSubpageConfigUUID)
	if err != nil {
		t.Fatal(err)
	}
	if err = db.Model(before).Update("name", "Independent rename").Error; err != nil {
		t.Fatal(err)
	}
	next := strings.Replace(before.ConfigJSON, `"showQrCodes": true`, `"showQrCodes": false`, 1)
	if next == before.ConfigJSON {
		t.Fatal("expected current QR flag in native document")
	}
	if err = s.SaveReviewed(before.UUID, next, before.ConfigJSON); err != nil {
		t.Fatal(err)
	}
	if err = s.SaveReviewed(before.UUID, before.ConfigJSON, before.ConfigJSON); err == nil {
		t.Fatal("stale edit accepted")
	}
	after, err := s.GetByUUID(before.UUID)
	if err != nil || after.Name != "Independent rename" {
		t.Fatal("lost unrelated name", err)
	}
}
