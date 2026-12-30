package service

import (
	"context"
	"strings"
	"testing"

	"github.com/konstpic/sharx-code/v2/database/testdb"
)

func TestAssistantThemePreviewAndGuardedApply(t *testing.T) {
	testdb.New(t)
	ss := &SettingService{}
	a := &Assistant{}
	ctx := context.Background()
	if _, err := a.ApplyTheme(ctx, "web", "vision"); err == nil {
		t.Fatal("disabled assistant changed theme")
	}
	if err := ss.setBool("assistantEnabled", true); err != nil {
		t.Fatal(err)
	}
	for _, selection := range []string{"current", "list", "choose", "light", "dark", "helloKitty", "retired"} {
		current, err := savedPanelTheme(1)
		if err != nil {
			t.Fatal(err)
		}
		reply := assistantThemeReply(current, "ru", selection, "")
		if reply.Plan != nil || !strings.Contains(reply.Text, "web") {
			t.Fatal(selection, reply)
		}
		if selection == "retired" && reply.Theme != "choose" {
			t.Fatal("unknown preset accepted")
		}
	}
	if got, err := a.ApplyTheme(ctx, "web", "vision"); err != nil || got != "vision" {
		t.Fatal(got, err)
	}
	if _, err := a.ApplyTheme(ctx, "web", "ember"); err == nil {
		t.Fatal("stale preview overwrote another theme")
	}
	if _, err := a.ApplyTheme(ctx, "vision", "retired"); err == nil {
		t.Fatal("unsupported theme applied")
	}
	if got, err := ss.GetUIPreferenceForUser(2, "panelTheme"); err != nil || got != "vision" {
		t.Fatal("shared preference mismatched", got, err)
	}
	if got, err := a.ApplyTheme(ctx, "vision", "mandarin"); err != nil || got != "mandarin" {
		t.Fatal("cannot switch to Mandarin", got, err)
	}
	if got, err := savedPanelTheme(2); err != nil || got != "mandarin" {
		t.Fatal("Mandarin not persisted across users", got, err)
	}
	if err := ss.SetUIPreference("panelTheme", "retired"); err != nil {
		t.Fatal(err)
	}
	if got, err := a.ApplyTheme(ctx, "web", "midnight"); err != nil || got != "midnight" {
		t.Fatal("failed to replace a legacy value", got, err)
	}
}

func TestAssistantThemeChangeAfterUnrelatedReadOpensPicker(t *testing.T) {
	for _, s := range []string{"А теперь поменяй тему", "поменяй тему например", "please change the theme"} {
		if got := assistantThemeReply("web", "ru", "list", s); got.Theme != "choose" {
			t.Fatal(s, got.Theme)
		}
	}
	for _, s := range []string{"Перечисли все темы", "Не меняй тему, только перечисли варианты", "How do I change the theme?"} {
		if got := assistantThemeReply("web", "ru", "list", s); got.Theme != "list" {
			t.Fatal(s, got.Theme)
		}
	}
	if r := assistantThemeReply("midnight", "ru", "choose", "Верни тему SharX Web"); r.Theme != "web" {
		t.Fatal("explicit preset lost", r)
	}
	for _, request := range []string{"Поменяй тему на Мандарин", "Change theme to Mandarin"} {
		if r := assistantThemeReply("web", "ru", "choose", request); r.Theme != "mandarin" {
			t.Fatal("Mandarin choice lost", request, r)
		}
	}
	for _, selection := range []string{"Midnight", "choose", "preset", "list", "barbie"} {
		if r := assistantThemeReply("web", "ru", selection, "Поменяй тему на Midnight"); r.Theme != "midnight" {
			t.Fatal("explicit preset lost", selection, r)
		}
	}
	if r := assistantThemeReply("web", "ru", "choose", "Поменяй тему на Midnight или Ember"); r.Theme != "choose" {
		t.Fatal("ambiguous request selected a preset", r)
	}
}
