package service

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/konstpic/sharx-code/v2/database/testdb"
)

func TestAssistantCompactDialogPlanUsesFreshObservations(t *testing.T) {
	testdb.New(t)
	if err := (&SettingService{}).setBool("assistantEnabled", true); err != nil {
		t.Fatal(err)
	}
	var calls atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		var body struct {
			Messages []AssistantMessage
			Format   struct {
				Schema struct {
					Name string `json:"name"`
				} `json:"json_schema"`
			} `json:"response_format"`
		}
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			t.Error(err)
		}
		if body.Format.Schema.Name != "sharx_form" || len(body.Messages) != 3 {
			t.Error("did not use compact form planner")
		}
		for _, m := range body.Messages {
			if strings.Contains(m.Content, "hidden-password") || strings.Contains(m.Content, "set_setting") || len(m.Content) > 1800 {
				t.Error("irrelevant inventory or private input in prompt")
			}
		}
		_ = json.NewEncoder(w).Encode(map[string]any{"choices": []any{map[string]any{"message": AssistantMessage{"assistant", `{"kind":"edit","edits":[{"control":1,"value":"East"},{"control":2,"value":"After work"}]}`}}}})
	}))
	defer srv.Close()
	t.Setenv("SHARX_ASSISTANT_BASE_URL", srv.URL)
	t.Setenv("SHARX_ASSISTANT_MODEL", "test")
	a := &Assistant{}
	ctx := context.Background()
	s := AssistantScreen{Page: "hosts", Dialog: "Add host", Controls: []string{"field · Name", "field · Description", "manual · Password", "button · Save"}}
	private := "hidden-password"
	s.Observations = []assistantControlState{{Control: 3, Value: &private}}
	goal := `Call this draft “East”. Put “After work” in Description. Don't save it.`
	run := func(trace string) AssistantReply {
		t.Helper()
		q := goal
		if trace != "" {
			q = "Continue the original request from the current screen. Never repeat a previous form action.\nOriginal request: " + goal + "\nBrowser steps: " + trace
		}
		reply, e := a.Chat(ctx, 1, 1, []AssistantMessage{{"user", q}}, "", "en", s)
		if e != nil || reply.Plan != nil {
			t.Fatal(reply, e)
		}
		return reply
	}
	if r := run(""); r.Control != 1 || r.Value != "East" {
		t.Fatal(r)
	}
	s.VerifiedControl = 1
	s.VerifiedControls = []int{1}
	if r := run("Name"); r.Control != 2 || r.Value != "After work" {
		t.Fatal(r)
	}
	s.VerifiedControl = 2
	s.VerifiedControls = []int{1, 2}
	if r := run("Name → Description"); r.Control != 0 || !strings.Contains(r.Text, "Name, Description") {
		t.Fatal(r)
	}
	s.VerifiedControls = []int{2}
	if r := run("Name → Description"); r.Control != 0 || !strings.Contains(r.Text, "Unable to verify field value") {
		t.Fatal("accepted stale draft", r)
	}
	if calls.Load() != 4 {
		t.Fatalf("%d model calls for four fresh states", calls.Load())
	}
}

func TestAssistantCompactDialogValidation(t *testing.T) {
	s := AssistantScreen{Page: "hosts", Dialog: "Add host", Controls: []string{"field · Name", "field · Description", "button · Save"}, VerifiedControl: 2, VerifiedControls: []int{1, 2}}
	if !s.valid() {
		t.Fatal("valid readback rejected")
	}
	for _, bad := range [][]int{{0}, {3}, {4}} {
		invalid := s
		invalid.VerifiedControls = bad
		if invalid.valid() {
			t.Fatal("accepted unverified control", bad)
		}
	}
	_, items := modalControls(s, "Set Name to East and Description to Night. Save.", true)
	all := assistantDecision{Kind: "edit", Edits: []assistantFormEdit{{1, "East"}, {2, "Night"}}, Control: 3}
	if r, e := modalEditReply(s, items, all, "Set Name to East and Description to Night. Save.", "Name → Description", "en", true); e != nil || r.Control != 3 {
		t.Fatal(r, e)
	}
	s.VerifiedControls = []int{2}
	if r, e := modalEditReply(s, items, all, "Set Name to East and Description to Night. Save.", "Name → Description", "en", true); e != nil || r.Control != 0 {
		t.Fatal("saved stale field", r, e)
	}
	for _, d := range []assistantDecision{{Kind: "edit", Edits: []assistantFormEdit{{1, "East"}}, Control: 3}, {Kind: "edit", Edits: []assistantFormEdit{{1, "East"}, {2, "made-up"}}}, {Kind: "edit", Edits: []assistantFormEdit{{1, "East"}}}} {
		if r, e := modalEditReply(s, items, d, "Set Name to East and Description to Night. Do not save.", "", "en", false); e == nil {
			t.Fatal("accepted model omission or unsolicited edit", r)
		}
	}
	q := "В этой открытой форме впиши «Временная группа для офиса» в описание. Черновик пока не сохраняй."
	if _, ok := assistantModalGoal(q, []AssistantMessage{{"user", q}}, s); !ok {
		t.Fatal("missed natural follow-up")
	}
	if _, ok := assistantModalGoal("Покажи текущую маршрутизацию Xray", nil, s); ok {
		t.Fatal("hijacked typed workflow")
	}
}

func TestAssistantRenameMatchesOpenObjectBeforeSaving(t *testing.T) {
	goal := "Переименуй существующий ручной адресный хост «Before» в «After». Сохрани изменения."
	old, unrelated, next := "Before", "Other host", "After"
	s := AssistantScreen{Page: "hosts", Dialog: "Изменить хост", Controls: []string{"field · Адрес", "field · Название", "button · Подтвердить"}, Observations: []assistantControlState{{Control: 2, Value: &old}}}
	edit := func(commit bool) AssistantReply {
		items, _ := modalControls(s, goal, commit)
		r, ok := modalRenameReply(s, items, goal, "Изменить", "ru", commit)
		if !ok {
			t.Fatal("quoted rename was not recognized")
		}
		return r
	}
	if r := edit(true); r.Control != 2 || r.Value != next {
		t.Fatalf("choose exact name field: %+v", r)
	}
	s.Observations[0].Value = &unrelated
	if r := edit(true); r.Control != 0 || r.Question == nil {
		t.Fatalf("allowed changing another object: %+v", r)
	}
	s.Observations[0].Value = &next
	if r := edit(true); r.Control != 0 {
		t.Fatalf("submit without verified edit: %+v", r)
	}
	s.VerifiedControl = 2
	if r := edit(true); r.Control != 3 {
		t.Fatalf("native submit after a verified edit: %+v", r)
	}
	if r := edit(false); r.Control != 0 {
		t.Fatalf("submitted a draft: %+v", r)
	}
}
