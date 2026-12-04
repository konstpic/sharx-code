package service

import (
	"context"
	"strings"
	"testing"

	"github.com/konstpic/sharx-code/v2/database/testdb"
)

func TestAssistantSectionQueriesKeepSpecificRequests(t *testing.T) {
	for q, want := range map[string]string{
		"Какие текущие настройки безопасности?":      "settings/security",
		"Покажи настройки Telegram":                  "settings/telegram",
		"Как настроена Grafana?":                     "settings/grafana",
		"Покажи настройки подписки":                  "settings/subscription",
		"Размер базы данных?":                        "db-inspector",
		"show database status":                       "db-inspector",
		"Покажи токен Telegram":                      "",
		"Измени настройки безопасности":              "",
		"Покажи настройки подписки и создай клиента": "",
		"show security and subscription settings":    "",
		"Открой страницу Grafana":                    "",
	} {
		if got := assistantSectionQuestion(q); got != want {
			t.Errorf("%q: %q, want %q", q, got, want)
		}
	}
}

func TestAssistantSectionReportsAndBoundedEdits(t *testing.T) {
	testdb.New(t)
	s := SettingService{}
	ctx := context.Background()
	if err := s.setString("assistantEnabled", "true"); err != nil {
		t.Fatal(err)
	}
	a := &Assistant{}
	reply, err := a.Chat(ctx, 1, 1, []AssistantMessage{{Role: "user", Content: "Какие текущие настройки безопасности?"}}, "", "ru")
	if err != nil || reply.Page != "settings/security" || reply.Plan != nil || !strings.Contains(reply.Text, "Неудачных входов") {
		t.Fatalf("chat did not show security settings: %v", err)
	}
	const marker = "secret-fixture-never-display"
	for _, k := range []string{"tgBotToken", "tgBotChatId", "grafanaLokiUrl", "grafanaVictoriaMetricsUrl", "authPublicUrl"} {
		if err := s.setString(k, marker); err != nil {
			t.Fatal(err)
		}
	}
	for section, field := range map[string]string{"db-inspector": "PostgreSQL", "settings/security": "Failed attempts", "settings/telegram": "Bot token configured", "settings/grafana": "Loki endpoint configured", "settings/subscription": "JSON subscriptions"} {
		r, err := assistantSectionReport(ctx, "en", section)
		if err != nil || r.Page != section || !strings.Contains(r.Text, field) || strings.Contains(r.Text, marker) {
			t.Errorf("invalid report %s: %v", section, err)
		}
	}
	if err := s.setString("loginMaxFails", "9"); err != nil {
		t.Fatal(err)
	}
	if _, _, err := applyAssistantSetting(ctx, AssistantStep{Setting: "loginMaxFails", Before: "9", Value: "12"}); err != nil {
		t.Fatal(err)
	}
	if _, _, err := applyAssistantSetting(ctx, AssistantStep{Setting: "loginMaxFails", Before: "9", Value: "6"}); err == nil {
		t.Fatal("stale security proposal accepted")
	}
	if _, _, err := applyAssistantSetting(ctx, AssistantStep{Setting: "tgBotToken", Before: marker, Value: "redacted"}); err == nil {
		t.Fatal("sensitive field writable")
	}
	if _, _, err := applyAssistantSetting(ctx, AssistantStep{Setting: "tgCpu", Before: "80", Value: "125"}); err == nil {
		t.Fatal("accepted invalid CPU percentage")
	}
	r, err := assistantSectionReport(ctx, "en", "settings/security")
	if err != nil || !strings.Contains(r.Text, "Failed attempts before a ban · 12") {
		t.Fatal("updated security value missing from persisted report")
	}
}
