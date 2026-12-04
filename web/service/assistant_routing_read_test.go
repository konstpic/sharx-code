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

	"github.com/konstpic/sharx-code/v2/database/model"
	"github.com/konstpic/sharx-code/v2/database/testdb"
)

const sampleRoutingProfile = `{"api":{"tag":"management"},"outbounds":[{"tag":"api"},{"tag":"management"},{"tag":"pass","protocol":"freedom"},{"tag":"deny","protocol":"blackhole"},{"tag":"exit","protocol":"vless","settings":{"password":"never-send-this"}},{"tag":"sk-never-send-this"},{"tag":"duplicate"},{"tag":"duplicate"}],"routing":{"domainStrategy":"IPOnDemand","balancers":[{"tag":"pool","selector":["private-never-send-this"]}],"rules":[{"inboundTag":["api"],"outboundTag":"management"},{"balancerTag":"pool","domain":["domain:example.org","regexp:never-send-this"],"user":["never-send-this"],"attrs":{"api":"never-send-this"},"webhook":{"url":"https://never-send-this/"}}]}}`

func TestAssistantRoutingProjection(t *testing.T) {
	v, err := projectAssistantRouting(44, sampleRoutingProfile)
	if err != nil {
		t.Fatal(err)
	}
	out := v.summary("ru", 1)
	feedback := v.observation("используй exit", 1)
	if out.Page != "xray-core-config-profiles" || !strings.Contains(out.Text, "IPOnDemand") || !strings.Contains(out.Text, "#2 domain=domain:example.org,…") || !strings.Contains(out.Text, "balancer pool") {
		t.Fatal(out)
	}
	for _, s := range []string{out.Text, feedback} {
		if strings.Contains(s, "never-send-this") || strings.Contains(s, "duplicate") || !strings.Contains(s, "pass (freedom)") || !strings.Contains(s, "deny (blackhole)") {
			t.Fatal(s)
		}
	}
	if len(feedback) > 1200 || len(v.Outbounds) != 3 || len(v.Balancers) != 1 {
		t.Fatal(v, feedback)
	}
	script, err := projectAssistantRouting(0, `{"routing":{"script":"never-send-this"}}`)
	if err != nil || !script.Script || strings.Contains(script.summary("ru", 1).Text, "never-send-this") {
		t.Fatal(script, err)
	}
	if _, err := projectAssistantRouting(5, `{"routing":{"rules":[42]}}`); err == nil {
		t.Fatal("invalid rule silently replaced")
	}
	if got := v.summary("ru", int(^uint(0)>>1)); !strings.Contains(got.Text, "номером нет") {
		t.Fatal(got)
	}
}

func TestAssistantRoutingShowsLocalHostConditions(t *testing.T) {
	v, err := projectAssistantRouting(2, `{"routing":{"rules":[
		{"domain":["full:localhost","domain:office-lan","printer"],"outboundTag":"local"},
		{"domains":["full:cache.lan.","geosite:cn@ads","regexp:private-pattern"],"outboundTag":"direct"},
		{"domain":["full:sk-secret","domain:node.0123456789abcdef0123456789abcdef","full:https://user:password@host"],"outboundTag":"direct"}
	]}}`)
	if err != nil {
		t.Fatal(err)
	}
	for _, report := range []string{v.summary("ru", 1).Text, v.observation("правила профиля 2", 1)} {
		for _, want := range []string{"domain=full:localhost,domain:office-lan,printer", "domains=full:cache.lan.,geosite:cn@ads,…", "#3 domain=…"} {
			if !strings.Contains(report, want) {
				t.Fatalf("missing %q in %q", want, report)
			}
		}
		for _, forbidden := range []string{"sk-secret", "0123456789abcdef", "password", "private-pattern"} {
			if strings.Contains(report, forbidden) {
				t.Fatalf("exposed %q in routing report", forbidden)
			}
		}
	}
}

func TestAssistantRoutingPlanRejectsGuessedIntent(t *testing.T) {
	v, _ := projectAssistantRouting(0, sampleRoutingProfile)
	step := AssistantStep{Tool: "add_routing_rule", RoutingScope: "template", Domains: []string{"domain:example.org"}, OutboundTag: "deny", Position: 2}
	for _, q := range []string{"настрой маршрутизацию", "хочу направить example.org через pass", "как заблокировать example.org?", "не блокируй example.org, разреши этот домен", "хочу заблокировать another.example.org"} {
		if e := assistantRoutingPlanCheck(&v, q, step); e == nil {
			t.Errorf("accepted %s", q)
		}
	}
	plain := step
	plain.Domains = []string{"example.org"}
	if e := assistantRoutingPlanCheck(&v, "заблокируй another.example.org", plain); e == nil {
		t.Fatal("plain substring condition broadened")
	}
	if e := assistantRoutingPlanCheck(&v, "заблокируй example.org", step); e != nil {
		t.Fatal(e)
	}
	step.Apply = true
	if e := assistantRoutingPlanCheck(&v, "заблокируй example.org, но не применяй", step); e == nil {
		t.Fatal("unrequested apply")
	}
	if e := assistantRoutingPlanCheck(&v, "заблокируй example.org и примени", step); e != nil {
		t.Fatal(e)
	}
}

func TestAssistantRoutingReadAndPlanning(t *testing.T) {
	db := testdb.New(t)
	s := SettingService{}
	if err := s.setBool("assistantEnabled", true); err != nil {
		t.Fatal(err)
	}
	if err := s.setString("xrayTemplateConfig", sampleRoutingProfile); err != nil {
		t.Fatal(err)
	}
	profile := model.XrayCoreConfigProfile{UserId: 1, Name: "East", ConfigJson: sampleRoutingProfile}
	other := model.XrayCoreConfigProfile{UserId: 7, Name: "Other", ConfigJson: `{"outbounds":[{"tag":"other-private"}]}`}
	for _, p := range []*model.XrayCoreConfigProfile{&profile, &other} {
		if err := db.Create(p).Error; err != nil {
			t.Fatal(err)
		}
	}
	var calls atomic.Int32
	provider := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		var body struct{ Messages []AssistantMessage }
		if e := json.NewDecoder(r.Body).Decode(&body); e != nil {
			t.Error(e)
		}
		var last string
		for _, m := range body.Messages {
			last += m.Content
		}
		if !strings.Contains(last, "deny (blackhole)") || strings.Contains(last, "never-send-this") {
			t.Error("missing model evidence or leak")
		}
		decision := `{"kind":"plan","steps":[{"tool":"add_routing_rule","routingScope":"template","position":2,"domains":["domain:example.net"],"outboundTag":"deny"}]}`
		_ = json.NewEncoder(w).Encode(map[string]any{"choices": []any{map[string]any{"message": AssistantMessage{"assistant", decision}}}})
	}))
	defer provider.Close()
	t.Setenv("SHARX_ASSISTANT_BASE_URL", provider.URL)
	t.Setenv("SHARX_ASSISTANT_MODEL", "integration")
	a := &Assistant{}
	ctx := context.Background()
	chat := func(q string) AssistantReply {
		t.Helper()
		r, e := a.Chat(ctx, 1, 1, []AssistantMessage{{"user", q}}, "", "ru")
		if e != nil {
			t.Fatal(e)
		}
		return r
	}
	q := fmt.Sprintf("Покажи правила маршрутизации в профиле #%d", profile.Id)
	if r := chat(q); r.Plan != nil || !strings.Contains(r.Text, "балансировщиков Xray — pool") {
		t.Fatal(r)
	}
	if r := chat("какие настройки маршрутизации в профиле East?"); !strings.Contains(r.Text, fmt.Sprintf("профиль Xray #%d", profile.Id)) {
		t.Fatal(r)
	}
	if r := chat(fmt.Sprintf("Покажи правила маршрутизации в профиле #%d", other.Id)); r.Text != routingScopeReply("ru").Text {
		t.Fatal(r)
	}
	if err := s.SetMultiNodeMode(true); err != nil {
		t.Fatal(err)
	}
	if r := chat("покажи настройки маршрутизации"); r.Text != routingScopeReply("ru").Text {
		t.Fatal(r)
	}
	r, e := a.Chat(ctx, 1, 1, []AssistantMessage{{"user", "покажи настройки маршрутизации"}, {"assistant", routingScopeReply("ru").Text}, {"user", "профиль East"}}, "", "ru")
	if e != nil || !strings.Contains(r.Text, "IPOnDemand") || calls.Load() != 0 {
		t.Fatal(r, e, calls.Load())
	}
	if err := s.SetMultiNodeMode(false); err != nil {
		t.Fatal(err)
	}
	r = chat("добавь в шаблон панели правило маршрутизации: заблокируй example.net")
	if r.Plan == nil || len(r.Plan.Steps) != 1 || r.Plan.Steps[0].Apply || r.Plan.Steps[0].routingRevision == "" || calls.Load() != 1 {
		t.Fatal(r, calls.Load())
	}
	got, _ := s.GetXrayConfigTemplate()
	if got != sampleRoutingProfile {
		t.Fatal("preview altered routing")
	}
}

func TestAssistantRoutingSaveOnlyGoal(t *testing.T) {
	const goal = "В глобальный шаблон маршрутизации Xray добавь первым правило для точного домена qa.invalid → direct. Сохрани в шаблон без применения к ядру."
	if !firstTrafficRule.MatchString(goal) || !routedWriteGoal(goal) || !saveRoutingWithoutRuntime(goal, []AssistantStep{{Tool: "add_routing_rule"}}) {
		t.Fatal("explicitly saving a template must work without activating it")
	}
	for _, request := range []string{
		goal + " Не сохраняй.",
		goal + " Не отправляй.",
		goal + " И создай клиента Andrew.",
		"Только покажи, как добавить правило в Xray.",
		"Как добавить правило для домена?",
	} {
		if routedWriteGoal(request) {
			t.Errorf("selected a write-only rule planner for %q", request)
		}
	}
	for _, steps := range [][]AssistantStep{nil, {{Tool: "add_routing_rule", Apply: true}}, {{Tool: "add_routing_rule"}, {Tool: "create_client"}}} {
		if saveRoutingWithoutRuntime(goal, steps) {
			t.Fatal("plan exceeds the save-only request")
		}
	}
}

func TestAssistantRoutingFirstTrafficPosition(t *testing.T) {
	v, err := projectAssistantRouting(0, `{"api":{"tag":"control"},"routing":{"rules":[{"outboundTag":"api"},{"outboundTag":"control"},{"outboundTag":"direct"}]}}`)
	if err != nil || v.FirstTrafficPosition != 3 || firstTrafficRule.MatchString("добавь правило в позицию 1") {
		t.Fatal(v.FirstTrafficPosition, err)
	}
}
