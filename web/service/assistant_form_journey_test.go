package service

import (
	"context"
	"strings"
	"testing"

	"github.com/konstpic/sharx-code/v2/database/testdb"
)

func TestAssistantFollowsObservedDraftForm(t *testing.T) {
	testdb.New(t)
	if e := (&SettingService{}).setBool("assistantEnabled", true); e != nil {
		t.Fatal(e)
	}
	a := &Assistant{}
	const goal = "Открой форму добавления группы и заполни поле названия значением «Тест для Ольги». Не сохраняй."
	call := func(s AssistantScreen, trace string) AssistantReply {
		t.Helper()
		q := goal
		if trace != "" {
			q = "Continue the original request from the current screen. Never repeat a previous form action.\nOriginal request: " + goal + "\nBrowser steps: " + trace
		}
		r, e := a.Chat(context.Background(), 1, 1, []AssistantMessage{{"user", q}}, "", "ru", s)
		if e != nil || r.Plan != nil || r.Find != "" {
			t.Fatal(e, r)
		}
		return r
	}
	s := AssistantScreen{Page: "inbounds", Pages: []string{"inbounds", "groups"}, Controls: []string{"open-create · Добавить подключение"}}
	r := call(s, "")
	if r.Page != "groups" || !r.Inspect || r.Control != 0 {
		t.Fatal(r)
	}
	s.Page = "groups"
	s.Dialog = "Обучение"
	s.Controls = []string{"button · Заново", "dismiss-intro · Закрыть"}
	r = call(s, "open groups")
	if r.Control != 2 || r.Value != "" {
		t.Fatal(r)
	}
	s.Dialog = ""
	s.Controls = []string{"button · Заново", "open-create · Добавить группу"}
	r = call(s, "open groups → Закрыть")
	if r.Control != 2 || r.Value != "" {
		t.Fatal(r)
	}
	s.Dialog = "Добавить группу"
	s.Controls = []string{"button · Создать", "field · Название", "field · Описание"}
	empty := ""
	s.Observations = []assistantControlState{{Control: 2, Type: "text", Label: "Название", Value: &empty}}
	r = call(s, "open groups → Закрыть → Добавить группу")
	if r.Control != 2 || r.Value != "Тест для Ольги" {
		t.Fatal(r)
	}
	s.Observations[0].Value = &r.Value
	r = call(s, "open groups → Закрыть → Добавить группу → Название")
	if r.Control != 0 || r.Value != "" || !strings.Contains(r.Text, "Название = Тест для Ольги") {
		t.Fatal(r)
	}
}

func TestAssistantNativeFormUsesScopeAndLiteralValues(t *testing.T) {
	s := AssistantScreen{Page: "hosts", Pages: []string{"hosts", "groups"}, Controls: []string{"open-create · Add host", "button · Reset"}}
	goal := `Open the create host form and fill the Name field with "QA-24". Do not save.`
	if r, ok := assistantNativeFormReply(goal, "", s, "en"); !ok || r.Control != 1 {
		t.Fatal(r, ok)
	}
	s.Dialog = "Add host"
	s.Controls = []string{"field · Name", "button · Save"}
	r, ok := assistantNativeFormReply(goal, "Add host", s, "en")
	if !ok || r.Control != 1 || r.Value != "QA-24" {
		t.Fatal(r, ok)
	}
	wrong := "old value"
	s.Observations = []assistantControlState{{Control: 1, Type: "text", Label: "Name", Value: &wrong}}
	r, ok = assistantNativeFormReply(goal, "Add host → Name", s, "en")
	if !ok || r.Control != 0 || !strings.Contains(r.Text, "different value") || !strings.Contains(r.Text, wrong) {
		t.Fatal(r, ok)
	}
	s.Controls = append(s.Controls, "field · Name")
	if r, ok := assistantNativeFormReply(goal, "Add host", s, "en"); ok {
		t.Fatal("ambiguous fields", r)
	}
	s.Dialog = "Add client"
	if r, ok := assistantNativeFormReply(goal, "Add host", s, "en"); ok {
		t.Fatal("wrong editor", r)
	}
	s.Dialog = "Tour"
	s.Controls = []string{"dismiss-intro · Close"}
	if r, ok := assistantNativeFormReply("open the tutorial", "", s, "en"); ok {
		t.Fatal("dismissed requested tutorial", r)
	}
	if r, ok := assistantNativeFormReply("покажи текущие настройки логирования", "", s, "ru"); ok {
		t.Fatal("dismissed tutorial on read", r)
	}
	if nativeDraftControl("button · Сохранить") || nativeDraftControl("manual · Пароль") {
		t.Fatal("unsafe draft action")
	}
}

func TestAssistantNativeFormHelpAndNegativeIntentAreReadOnly(t *testing.T) {
	testdb.New(t)
	if err := (&SettingService{}).setBool("assistantEnabled", true); err != nil {
		t.Fatal(err)
	}
	a := &Assistant{}
	s := AssistantScreen{Page: "groups", Pages: []string{"groups"}, Controls: []string{"dismiss-intro · Закрыть", "open-create · Добавить группу"}}
	for _, q := range []string{"Как открыть форму добавления группы?", "Подскажи, как открыть форму добавления группы", "Не открывай форму добавления группы", "Не заполняй форму", "Do not open the group form"} {
		r, e := a.Chat(context.Background(), 1, 1, []AssistantMessage{{"user", q}}, "", "ru", s)
		if e != nil || r.Control != 0 || r.Page != "" || r.Find != "" || r.Inspect || r.Plan != nil {
			t.Fatal(q, r, e)
		}
	}
	goal := "Открой форму добавления группы, но не заполняй поля"
	s.Dialog = "Добавить группу"
	s.Controls = []string{"field · Название", "button · Сохранить"}
	r, ok := assistantNativeFormReply(goal, "Добавить группу", s, "ru")
	if !ok || r.Control != 0 || !strings.Contains(r.Text, "Открыта форма") {
		t.Fatal(r, ok)
	}
}
