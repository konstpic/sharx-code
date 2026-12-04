package service

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/konstpic/sharx-code/v2/database/model"
	"github.com/konstpic/sharx-code/v2/database/testdb"
)

func TestAssistantProvisioningModeAndGroundedPlan(t *testing.T) {
	db := testdb.New(t)
	settings := &SettingService{}
	if e := settings.setBool("assistantEnabled", true); e != nil {
		t.Fatal(e)
	}
	const goal = "Панель пустая. Включи режим нескольких нод, подключи подготовленную ноду North Gate. На ней создай подключение Shadowsocks 2022 по TCP на порту 49112 и хост для него с адресом этой ноды. Создай клиента с именем Alisa West, назначь ему это подключение и проверь, что через него проходит реальный HTTPS-запрос."
	var calls atomic.Int32
	var nodeID int
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		var body struct{ Messages []AssistantMessage }
		if e := json.NewDecoder(r.Body).Decode(&body); e != nil {
			t.Error(e)
		}
		prompt := joinProvisionMessages(body.Messages)
		if len(prompt) > 2600 || !strings.Contains(prompt, "node-a.example") || !strings.Contains(prompt, "North Gate") {
			t.Error("missing focused evidence or oversized prompt", len(prompt))
		}
		for _, secret := range []string{"private-fixture", "grafana", "manage_node_core", "read_controls", "Find unrelated setting"} {
			if strings.Contains(prompt, secret) {
				t.Error("extra/private context", secret)
			}
		}
		decision := assistantDecision{Kind: "plan", Steps: []AssistantStep{{Tool: "create_inbound", Name: "North listener", Protocol: "shadowsocks", Port: 49112, NodeID: nodeID}, {Tool: "create_host", Name: "North host", Address: "node-a.example"}, {Tool: "create_client", Name: "Alisa West"}, {Tool: "verify_proxy", NodeID: nodeID}}}
		raw, _ := json.Marshal(decision)
		_ = json.NewEncoder(w).Encode(map[string]any{"choices": []any{map[string]any{"message": AssistantMessage{"assistant", string(raw)}}}})
	}))
	defer server.Close()
	t.Setenv("SHARX_ASSISTANT_BASE_URL", server.URL)
	t.Setenv("SHARX_ASSISTANT_MODEL", "audit")
	a := &Assistant{}
	ctx := context.Background()
	hist := []AssistantMessage{{"user", "Find unrelated setting private-fixture"}, {"assistant", "unrelated schema"}, {"user", goal}}
	chat := func() AssistantReply {
		t.Helper()
		r, e := a.Chat(ctx, 1, 1, hist, "", "ru")
		if e != nil {
			t.Fatal(e)
		}
		return r
	}
	first := chat()
	if first.Plan == nil || len(first.Plan.Steps) != 1 || first.Plan.Steps[0].Setting != "multiNodeMode" || first.Plan.Steps[0].Before != "false" || calls.Load() != 0 {
		t.Fatal(first, calls.Load())
	}
	if multi, e := settings.GetMultiNodeMode(); multi || e != nil {
		t.Fatal("mode changed without confirmation")
	}
	res, did, e := a.Step(ctx, 1, first.Plan.ID, 0)
	if e != nil || res.Error || !did {
		t.Fatal(res, did, e)
	}
	if wait := chat(); wait.Plan != nil || wait.Page != "nodes" || calls.Load() != 0 {
		t.Fatal(wait, calls.Load())
	}
	worker := model.Node{Name: "North Gate", Address: "http://private-fixture:private-fixture@node-a.example:8712/private-fixture", ApiKey: "private-fixture", Enable: true}
	if e := db.Create(&worker).Error; e != nil {
		t.Fatal(e)
	}
	nodeID = worker.Id
	final := chat()
	if final.Plan == nil || len(final.Plan.Steps) != 4 || calls.Load() != 1 {
		t.Fatal(final, calls.Load())
	}
	if final.Plan.Steps[0].NodeID != nodeID || final.Plan.Steps[1].Tool != "create_host" || final.Plan.Steps[2].InboundID != 0 || final.Plan.Steps[3].Tool != "verify_proxy" {
		t.Fatal(final.Plan.Steps)
	}
}
func joinProvisionMessages(messages []AssistantMessage) string {
	var b strings.Builder
	for _, m := range messages {
		b.WriteString(m.Content)
	}
	return b.String()
}

func TestAssistantProvisioningScopeAndCompleteness(t *testing.T) {
	s := AssistantScreen{}
	for _, q := range []string{"Как создать inbound и клиента?", "Открой форму создания inbound и host", "Create a Telemt inbound and client", "Create an inbound/host and edit Xray routing"} {
		if g := assistantProvisioningGoal([]AssistantMessage{{"user", q}}, s); g != "" {
			t.Fatal("stole an outside task", q)
		}
	}
	for _, q := range []string{"Мониторь ноды и журналы. Создай inbound и client", "Не включай режим нод. Создай inbound и client", "Включи журнал нод. Создай inbound и client"} {
		if explicitProvisioningModeOn(q) {
			t.Fatal("invented authorization", q)
		}
	}
	p, err := newAssistantProvisioning(context.Background(), assistantInventory{}, "Создай VLESS на порту 44190 и хост, затем создай клиента Anna")
	if err != nil {
		t.Fatal(err)
	}
	if p.check(assistantInventory{}, []AssistantStep{{Tool: "create_inbound"}, {Tool: "create_client"}}) == nil {
		t.Fatal("accepted omitted host")
	}
	raw, _ := json.Marshal(assistantSchemaFor(p.tools))
	if strings.Contains(string(raw), "clone_profile") || !strings.Contains(string(raw), "create_host") {
		t.Fatal("unrelated tools sent in fallback grammar")
	}
	base := assistantContext{header: assistantInstructions, history: []AssistantMessage{{"user", p.goal}}}
	focused := p.prompt(base, assistantInventory{})
	messages, _ := focused.messages(false)
	retry, _ := focused.messages(true)
	if len(joinProvisionMessages(messages))*2 >= len(assistantInstructions) || strings.Contains(joinProvisionMessages(retry), "set_client_expiry") {
		t.Fatal("planner context did not shrink")
	}
	t.Logf("core instruction bytes=%d, access instruction bytes=%d", len(assistantInstructions), len(focused.header))
}
