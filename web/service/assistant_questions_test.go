package service

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/konstpic/sharx-code/v2/database/model"
	"github.com/konstpic/sharx-code/v2/database/testdb"
)

const operatorRealityRequest = "настрой подключение vless relity, назначь на ноду,создай клиента konstpic, ну и выдай ему это подключение а мне отдай ссылку подписки"

func TestAssistantQuestionSurvivesOpenFormAndLegacyFind(t *testing.T) {
	db := testdb.New(t)
	settings := SettingService{}
	for _, key := range []string{"assistantEnabled", "multiNodeMode"} {
		if e := settings.setBool(key, true); e != nil {
			t.Fatal(e)
		}
	}
	worker := model.Node{Name: "South Gate", Address: "https://worker.example:8712", Enable: true}
	if e := db.Create(&worker).Error; e != nil {
		t.Fatal(e)
	}
	form := AssistantScreen{Page: "inbounds", Dialog: "Создать подключение", Controls: []string{"field · Название", "button · Поиск"}}
	var calls atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		var body struct{ Messages []AssistantMessage }
		if e := json.NewDecoder(r.Body).Decode(&body); e != nil {
			t.Error(e)
		}
		prompt := joinProvisionMessages(body.Messages)
		if !strings.Contains(prompt, operatorRealityRequest) || !strings.Contains(prompt, "show_subscription") || !strings.Contains(prompt, "South Gate") || strings.Contains(prompt, "find_control") {
			t.Error("lost the typed task or exposed unrelated UI")
		}
		d := assistantDecision{Kind: "clarify", Field: "name"}
		if strings.Contains(prompt, "Vless test") {
			d = assistantDecision{Kind: "plan", Steps: []AssistantStep{
				{Tool: "create_inbound", Name: "Vless test", Protocol: "vless", Security: "reality", NodeID: worker.Id},
				{Tool: "create_client", Name: "konstpic"}, {Tool: "show_subscription"},
			}}
		}
		raw, _ := json.Marshal(d)
		_ = json.NewEncoder(w).Encode(map[string]any{"choices": []any{map[string]any{"message": AssistantMessage{"assistant", string(raw)}}}})
	}))
	defer srv.Close()
	t.Setenv("SHARX_ASSISTANT_BASE_URL", srv.URL)
	t.Setenv("SHARX_ASSISTANT_MODEL", "fixture")
	a := Assistant{}
	chat := func(history []AssistantMessage, screen AssistantScreen) AssistantReply {
		t.Helper()
		reply, e := a.Chat(context.Background(), 1, 1, history, "", "ru", screen)
		if e != nil {
			t.Fatal(e)
		}
		return reply
	}
	first := chat([]AssistantMessage{{"user", operatorRealityRequest}}, form)
	if first.Question == nil || first.Question.Field != "inboundName" || first.Question.ID == "" || first.Find != "" || first.Inspect {
		t.Fatal(first)
	}
	answer := form
	answer.QuestionID = first.Question.ID
	check := func(reply AssistantReply) {
		t.Helper()
		if reply.Plan == nil || len(reply.Plan.Steps) != 4 {
			t.Fatal(reply)
		}
		steps := reply.Plan.Steps
		if steps[0].Name != "Vless test" || steps[0].NodeID != worker.Id || steps[0].Security != "reality" || steps[0].ServerName != assistantRealityServerName || steps[0].Port != 443 || steps[1].Name != "konstpic" || steps[1].InboundID != 0 || steps[2].Tool != "verify_proxy" || steps[3].Tool != "show_subscription" || steps[3].ClientID != 0 {
			t.Fatal(steps)
		}
		if reply.Find != "" || reply.Control != 0 || reply.Inspect || reply.Page != "" || reply.Question != nil || strings.Contains(reply.Text, "https://") {
			t.Fatal(reply)
		}
	}
	check(chat([]AssistantMessage{{"user", "Vless test"}}, answer))
	legacy := []AssistantMessage{{"user", operatorRealityRequest}, {"assistant", "Открыта форма · Создать подключение"}, {"assistant", "Какое имя присвоить новому объекту?"}, {"user", "Vless test"}, {"assistant", "Поиск уже выполнен"}, {"user", "Continue the original request from the current screen.\nOriginal request: Vless test\nBrowser steps: Поиск уже выполнен"}}
	check(chat(legacy, form))
	if calls.Load() != 2 {
		t.Fatal(calls.Load())
	}
	var n int64
	if e := db.Model(&model.Inbound{}).Count(&n).Error; e != nil || n != 0 {
		t.Fatal(n, e)
	}
}

func TestAssistantQuestionKeepsExplicitModeAndWorkerSelection(t *testing.T) {
	db := testdb.New(t)
	settings := SettingService{}
	if e := settings.setBool("assistantEnabled", true); e != nil {
		t.Fatal(e)
	}
	a := Assistant{}
	ctx := context.Background()
	const goal = "Configure a VLESS REALITY listener on a worker with SNI edge.example and port 9443. Create a client named “Monica Bell” and return the subscription link."
	chat := func(msg, id, prev string) AssistantReply {
		t.Helper()
		r, e := a.Chat(ctx, 1, 1, []AssistantMessage{{"user", msg}}, prev, "en", AssistantScreen{QuestionID: id})
		if e != nil {
			t.Fatal(e)
		}
		return r
	}
	r := chat(goal, "", "")
	if r.Question == nil || r.Question.Field != "enableWorkers" || r.Plan != nil || !strings.Contains(r.Text, "enabled inbounds") {
		t.Fatal(r)
	}
	if declined := chat("No", r.Question.ID, ""); declined.Plan != nil || declined.Question != nil {
		t.Fatal(declined)
	}
	r = chat("yes", r.Question.ID, "")
	if r.Plan == nil || len(r.Plan.Steps) != 1 || r.Plan.Steps[0].Setting != "multiNodeMode" {
		t.Fatal(r)
	}
	plan := r.Plan.ID
	if _, _, e := a.Step(ctx, 1, plan, 0); e != nil {
		t.Fatal(e)
	}
	if empty := chat("continue", "", plan); empty.Page != "nodes" || empty.Plan != nil {
		t.Fatal(empty)
	}
	workers := []model.Node{{Name: "East", Enable: true, Address: "https://east.example:8112"}, {Name: "West", Enable: true, Address: "https://west.example:8122"}}
	if e := db.Create(&workers).Error; e != nil {
		t.Fatal(e)
	}
	r = chat("continue", "", plan)
	if r.Question == nil || r.Question.Field != "node" || !strings.Contains(r.Text, "East") || !strings.Contains(r.Text, "West") {
		t.Fatal(r)
	}
	if miss := chat("Moon", r.Question.ID, ""); miss.Question == nil || miss.Question.Field != "node" || miss.Plan != nil {
		t.Fatal(miss)
	}
	state, e := a.taskForChat(1, 1, []AssistantMessage{{"user", fmt.Sprintf("#%d", workers[1].Id)}}, AssistantScreen{QuestionID: r.Question.ID}, "")
	if e != nil {
		t.Fatal(e)
	}
	p, e := newAssistantProvisioning(ctx, assistantInventory{Multi: true}, state.goal)
	if e != nil {
		t.Fatal(e)
	}
	p.applyAnswers(state)
	if next := p.chooseWorker(state.answer("node"), "en"); next != nil {
		t.Fatal(next)
	}
	good := []AssistantStep{{Tool: "create_inbound", NodeID: workers[1].Id, Name: "Office", Protocol: "vless", Security: "reality", Port: 9443, ServerName: "edge.example"}, {Tool: "create_client", Name: "Monica Bell"}, {Tool: "show_subscription"}}
	if e := p.check(assistantInventory{Multi: true}, good); e != nil {
		t.Fatal(e)
	}
	for _, change := range []func([]AssistantStep){func(s []AssistantStep) { s[0].Security = "" }, func(s []AssistantStep) { s[0].Port = 443 }, func(s []AssistantStep) { s[0].ServerName = "other.example" }, func(s []AssistantStep) { s[0].NodeID = workers[0].Id }, func(s []AssistantStep) { s[1].Name = "someone" }, func(s []AssistantStep) { s[2].ClientID = 19 }, func(s []AssistantStep) { s[1].InboundID = 12 }, func(s []AssistantStep) { s[2].Tool = "verify_proxy" }} {
		bad := append([]AssistantStep(nil), good...)
		change(bad)
		if e := p.check(assistantInventory{Multi: true}, bad); e == nil {
			t.Fatal("accepted altered operator intent", bad)
		}
	}
}

func TestAssistantQuestionIdentityExpiryAndUnavailableSecrets(t *testing.T) {
	a := Assistant{}
	q := askAssistant("inboundName", "Name?")
	a.bindQuestion(1, 7, assistantConversation{goal: operatorRealityRequest}, &q)
	screen := AssistantScreen{QuestionID: q.Question.ID}
	turn := []AssistantMessage{{"user", "My inbound"}}
	for _, who := range [][2]int{{1, 2}, {2, 7}} {
		if _, e := a.taskForChat(who[0], who[1], turn, screen, ""); e == nil {
			t.Fatal("question transferred")
		}
	}
	record := a.questions[q.Question.ID]
	record.expires = time.Now().Add(-time.Second)
	a.questions[q.Question.ID] = record
	if _, e := a.taskForChat(1, 7, turn, screen, ""); e == nil {
		t.Fatal("accepted expired question")
	}
	q = askAssistant("target", "Which?")
	a.bindQuestion(1, 7, assistantConversation{goal: "API key=fixture-secret"}, &q)
	if q.Question != nil {
		t.Fatal("kept a credential-bearing goal")
	}
}

func TestAssistantProvisioningKeepsNamesAndExplicitConstraints(t *testing.T) {
	ctx := context.Background()
	for _, tc := range []struct {
		goal, inbound, client string
		reality, link         bool
	}{
		{"Создай подключение VLESS REALITY «Офис Юг», создай клиента «Анна Иванова» и верни ссылку подписки", "Офис Юг", "Анна Иванова", true, true},
		{"Add a VLESS listener named Office on a worker. Create client Sam. Do not return the subscription link.", "Office", "Sam", false, false},
		{"Создай подключение VLESS без REALITY с портом 5000, создай клиента alice. Ссылка подписки не нужна.", "", "alice", false, false},
		{"Создай подключение Shadowsocks и клиента, пришли ссылку подписки.", "", "", false, true},
	} {
		p, e := newAssistantProvisioning(ctx, assistantInventory{}, tc.goal)
		if e != nil || p.reality != tc.reality || p.subscription != tc.link || p.inboundName != tc.inbound || p.clientName != tc.client {
			t.Fatal(tc, p, e)
		}
		if !tc.link && p.accepts(assistantDecision{Kind: "plan", Steps: []AssistantStep{{Tool: "show_subscription"}}}) {
			t.Fatal("unsolicited subscription action exposed")
		}
	}
	for _, tc := range []struct{ goal, name string }{
		{"Назначь на ноду North Gate, создай клиента West", "North Gate"},
		{"На ноде West создай подключение", "West"},
		{"На ноде с SNI host.example создай подключение", ""},
		{"Назначь на ноду, создай клиента West", ""},
	} {
		if name := explicitWorkerName(tc.goal); name != tc.name {
			t.Fatal(tc, name)
		}
	}
}
