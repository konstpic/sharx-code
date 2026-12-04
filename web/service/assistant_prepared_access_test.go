package service

import (
	"context"
	"slices"
	"testing"

	"github.com/konstpic/sharx-code/v2/database/testdb"
)

func TestAssistantPreparedAccessFromEmptyPanel(t *testing.T) {
	testdb.New(t)
	t.Setenv("XUI_ASSISTANT_WORKER_NAME", "Bench Worker")
	t.Setenv("XUI_ASSISTANT_WORKER_API_URL", "http://worker:2054")
	t.Setenv("XUI_ASSISTANT_WORKER_PUBLIC_HOST", "node.example.com")
	t.Setenv("XUI_ASSISTANT_WORKER_PUBLIC_PORT", "9443")
	settings := SettingService{}
	if err := settings.setBool("assistantEnabled", true); err != nil {
		t.Fatal(err)
	}
	if err := settings.setBool("subEnable", true); err != nil {
		t.Fatal(err)
	}
	a := &Assistant{}
	const goal = "Включи мультинод, зарегистрируй подготовленную ноду «Bench Worker», создай на ней подключение VLESS REALITY «Vless test» и хост по публичному адресу ноды, создай клиента konstpic, назначь подключение, проверь трафик и выдай ссылку подписки."
	r, err := a.Chat(context.Background(), 1, 1, []AssistantMessage{{"user", goal}}, "", "ru")
	if err != nil || r.Plan == nil {
		t.Fatalf("plan unavailable: %#v %v", r, err)
	}
	var tools []string
	for _, s := range r.Plan.Steps {
		tools = append(tools, s.Tool)
	}
	if !slices.Equal(tools, []string{"set_setting", "register_worker", "create_inbound", "create_host", "create_client", "verify_proxy", "show_subscription"}) {
		t.Fatal(tools)
	}
	ib, host, client := r.Plan.Steps[2], r.Plan.Steps[3], r.Plan.Steps[4]
	if ib.Name != "Vless test" || ib.Security != "reality" || ib.Port != 443 || ib.ServerName != assistantRealityServerName || ib.publishedPort != 9443 || host.Address != "node.example.com" || host.Port != 9443 || client.Name != "konstpic" {
		t.Fatal(ib, host, client)
	}
	shorthand := "Включи мультинод, зарегистрируй ноду, настрой хост и VLESS REALITY, создай konstpic и выдай подписку."
	short, err := a.Chat(context.Background(), 1, 1, []AssistantMessage{{"user", shorthand}}, "", "ru")
	if err != nil || short.Plan == nil || short.Plan.Steps[4].Name != "konstpic" {
		t.Fatalf("short-form plan unavailable: %#v %v", short, err)
	}
	if err := validateAssistantPlan(1, assistantInventory{Multi: true}, []AssistantStep{{Tool: "register_worker", Name: "Bench Worker"}}); err == nil {
		t.Fatal("unreviewed model enrollment accepted")
	}
}
