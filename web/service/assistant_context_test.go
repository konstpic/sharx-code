package service

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestAssistantContextKeepsIntentAndVisibleControlNumbers(t *testing.T) {
	latest := "Покажи список группы Север. Найди переключатель Проверка трафика."
	screen := AssistantScreen{Page: "clients"}
	for range 80 {
		screen.Controls = append(screen.Controls, strings.Repeat("Название поля ", 9))
	}
	screen.Controls = append(screen.Controls, "switch · Проверка трафика")
	snap := assistantInventory{Rows: map[string][]assistantResource{}}
	for kind := range assistantResources {
		for i := 1; i <= 8; i++ {
			snap.Rows[kind] = append(snap.Rows[kind], assistantResource{ID: i, Name: strings.Repeat("Не выбрано ", 18)})
		}
	}
	snap.Rows["groups"][7] = assistantResource{ID: 8, Name: "Север"}
	p := assistantContext{header: assistantInstructions, items: assistantContextItems(snap, screen, latest),
		history:  []AssistantMessage{{"user", strings.Repeat("старая история ", 100)}, {"assistant", "старый ответ"}, {"user", latest}},
		feedback: "Correct the tool for the same request."}
	for _, compact := range []bool{false, true} {
		ms, ctrl := p.messages(compact)
		if !ctrl[81] || ctrl[82] {
			t.Fatalf("invalid original control numbers: %v", ctrl)
		}
		got := ""
		for _, m := range ms[1:] {
			got += m.Content + "\n"
		}
		for _, want := range []string{latest, "Север", "control 81", "Correct the tool"} {
			if !strings.Contains(got, want) {
				t.Fatalf("context lost %s", want)
			}
		}
		if strings.Contains(got, "старый ответ") || len(got) > assistantDynamicBytes+240 {
			t.Fatal("unbounded sample or an orphaned assistant reply")
		}
	}
}

func TestAssistantLimitsToolObservation(t *testing.T) {
	e := assistantEvidence{Resource: "groups", Count: 48}
	for i := 1; i <= 24; i++ {
		e.Rows = append(e.Rows, assistantResource{ID: i, Name: strings.Repeat("длинное имя ", 80)})
	}
	e.Rows[5].Name = "Север"
	e.Details = []assistantObservation{{ID: 6, Observed: map[string]int{"clientCount": 9}}}
	got := assistantLookupObservation(e)
	for _, want := range []string{`"count":48`, `"clientCount":9`, "Север"} {
		if !strings.Contains(got, want) {
			t.Fatal("lost verified fact", want)
		}
	}
	if len(got) > 1100 {
		t.Fatal("unbounded observation")
	}
}

func TestAssistantHandlesProviderContextErrorSeparately(t *testing.T) {
	n := 0
	provider := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		n++
		w.WriteHeader(400)
		_, _ = w.Write([]byte(`{"error":{"code":"context_length_exceeded","message":"Too long"}}`))
	}))
	defer provider.Close()
	_, err := assistantDecide(context.Background(), assistantEndpoint{url: provider.URL, model: "test"}, []AssistantMessage{{"user", "query"}}, 128)
	if !errors.Is(err, errAssistantContextFull) || n != 1 {
		t.Fatal("context error incorrectly retried as JSON schema", n, err)
	}
}

func TestAssistantExplicitReadOnlyQuestions(t *testing.T) {
	for _, q := range []string{"Почему ты включил режим нод?", "Просто покажи группы клиентов", "Только объясни, что изменится", "What happens if I change a setting?"} {
		if !assistantReadOnly.MatchString(q) {
			t.Error(q)
		}
	}
	if assistantReadOnly.MatchString("Включи режим нод после проверки") {
		t.Fatal("explicit write classified as a question")
	}
}

func TestAssistantSchemaRecoveryKeepsValidatedParameters(t *testing.T) {
	provider := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var req struct {
			Format struct {
				Type string `json:"type"`
			} `json:"response_format"`
		}
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil || req.Format.Type != "json_schema" {
			t.Errorf("want constrained decision, got %q", req.Format.Type)
		}
		json.NewEncoder(w).Encode(map[string]any{"choices": []any{map[string]any{"message": AssistantMessage{"assistant", `{"kind":"plan","steps":[{"tool":"set_setting","setting":"multiNodeMode","value":"true"}]}`}}}})
	}))
	defer provider.Close()
	d, err := assistantDecide(context.Background(), assistantEndpoint{url: provider.URL, model: "test"}, []AssistantMessage{{"user", "включи режим нод в настройках"}}, 256, true)
	if err != nil || d.Kind != "plan" || len(d.Steps) != 1 || d.Steps[0].Setting != "multiNodeMode" || d.Steps[0].Value != "true" {
		t.Fatal(d, err)
	}
}
