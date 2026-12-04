package service

import (
	"context"
	"github.com/konstpic/sharx-code/v2/database/model"
	"github.com/konstpic/sharx-code/v2/database/testdb"
	"strings"
	"testing"
)

func TestAssistantAccessFacts(t *testing.T) {
	db := testdb.New(t)
	ctx := context.Background()
	if err := db.Create(&model.User{Username: "private-fixture-unlisted", Password: "fixture-never-display", Enabled: true}).Error; err != nil {
		t.Fatal(err)
	}
	r, ok, e := assistantAccessQuestion(ctx, "Сколько пользователей в панели?", "ru")
	if !ok || e != nil || r.Page != "access" || !strings.Contains(r.Text, "Включены") || strings.Contains(r.Text, "fixture") {
		t.Fatalf("invalid aggregate: %v", e)
	}
	for _, item := range []struct{ q, want string }{
		{"Permissions for POST /panel/api/assistant/prepared-worker", "settings:security"},
		{"Какие права нужны для GET /panel/api/api-docs/markdown?", "Требуется вход"},
		{"Permissions for GET /panel/does-not-exist", "нет такого маршрута"},
	} {
		r, ok, e := assistantAccessQuestion(ctx, item.q, "ru")
		if !ok || e != nil || !strings.Contains(r.Text, item.want) {
			t.Fatalf("%s: %v %q", item.q, e, r.Text)
		}
	}
	if _, ok, _ := assistantAccessQuestion(ctx, "Сколько пользователей в панели и удали роль гостя", "ru"); ok {
		t.Fatal("compound action misclassified")
	}
}
