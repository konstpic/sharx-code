package service

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/konstpic/sharx-code/v2/database/model"
	"github.com/konstpic/sharx-code/v2/database/testdb"
)

func TestAssistantScopedEnrollmentThroughPlanner(t *testing.T) {
	testdb.New(t)
	t.Setenv("XUI_ASSISTANT_WORKER_NAME", "North")
	t.Setenv("XUI_ASSISTANT_WORKER_API_URL", "http://worker:2054")
	t.Setenv("XUI_ASSISTANT_WORKER_PUBLIC_HOST", "node.example")
	s := SettingService{}
	if err := s.setBool("assistantEnabled", true); err != nil {
		t.Fatal(err)
	}
	if err := s.setBool("multiNodeMode", true); err != nil {
		t.Fatal(err)
	}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var body struct{ Messages []AssistantMessage }
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			t.Error(err)
		}
		messages := joinProvisionMessages(body.Messages)
		if !strings.Contains(messages, "register_worker(name)") || strings.Contains(messages, "http://worker:2054") {
			t.Error("wrong capability or exposed management endpoint")
		}
		data := assistantDecision{Kind: "plan", Steps: []AssistantStep{{Tool: "register_worker", Name: "North"}, {Tool: "check_node"}}}
		raw, _ := json.Marshal(data)
		_ = json.NewEncoder(w).Encode(map[string]any{"choices": []any{map[string]any{"message": AssistantMessage{"assistant", string(raw)}}}})
	}))
	defer server.Close()
	t.Setenv("SHARX_ASSISTANT_BASE_URL", server.URL)
	t.Setenv("SHARX_ASSISTANT_MODEL", "test")
	a := &Assistant{}
	r, e := a.Chat(context.Background(), 1, 1, []AssistantMessage{{"user", "Зарегистрируй ноду «North» и проверь состояние ноды."}}, "", "ru")
	if e != nil || r.Plan == nil || len(r.Plan.Steps) != 2 || !r.Plan.Steps[0].preparedWorker {
		t.Fatalf("%#v %v", r, e)
	}
	for _, q := range []string{"Не зарегистрируй ноду North", "Зарегистрируй ноду «Other»", "Как зарегистрировать ноду?", "Register node North at https://unknown.example:2054"} {
		if requestedPreparedWorker(q) != nil {
			t.Errorf("unexpected capability %q", q)
		}
	}
	if err := bindPreparedWorkerPlan(nil, "", true, []AssistantStep{{Tool: "register_worker", Name: "North"}}); err == nil {
		t.Fatal("unbound registration")
	}
}

func TestAssistantKernelFactsExcludeCredentials(t *testing.T) {
	db := testdb.New(t)
	for _, row := range []struct {
		proto                  model.Protocol
		settings, stream, want string
	}{
		{model.VLESS, `{"clients":[{"id":"sensitive-fixture"}]}`, `{"security":"reality","network":"tcp","realitySettings":{"privateKey":"sensitive-fixture"}}`, "reality"},
		{model.Telemt, `{"apiAuthHeader":"sensitive-fixture","logLevel":"debug","modes":{"classic":true},"params":{"api.auth_header":"sensitive-fixture"}}`, "", "debug"},
		{model.AmneziaWG, `{"mtu":1350,"secretKey":"sensitive-fixture","obfuscation":{"headerProtectionKey":"sensitive-fixture","randomTrailers":true}}`, "", "1350"},
	} {
		in := model.Inbound{UserId: 1, Protocol: row.proto, Tag: string(row.proto), Settings: row.settings, StreamSettings: row.stream, Port: 443}
		if err := db.Create(&in).Error; err != nil {
			t.Fatal(err)
		}
		v, e := assistantInboundEvidence(1, in.Id)
		data, _ := json.Marshal(v)
		if e != nil || !strings.Contains(string(data), row.want) || strings.Contains(string(data), "sensitive-fixture") {
			t.Fatal(row.proto, e)
		}
		if _, e := assistantInboundEvidence(8, in.Id); e == nil {
			t.Fatal("unowned inbound")
		}
	}
}

func TestAssistantBundleConversionAndPoolOptions(t *testing.T) {
	db := testdb.New(t)
	// SavePool launches native apply and host reconciliation. Let both finish
	// before testdb rolls back and clears the process-global database handle.
	t.Cleanup(func() {
		deadline := time.Now().Add(5 * time.Second)
		for time.Now().Before(deadline) {
			var pending int64
			err := db.Model(&model.Balancer{}).Where("id IN (?) AND coalesce(last_error,'')=''", db.Model(&model.BalancerPool{}).Select("balancer_id")).Count(&pending).Error
			hostSyncMu.Lock()
			running := hostSyncRunning
			hostSyncMu.Unlock()
			if err == nil && pending == 0 && !running {
				return
			}
			time.Sleep(10 * time.Millisecond)
		}
		t.Error("pool reconciliation did not finish")
	})
	settings := SettingService{}
	SetBundleConversionHook(func() (any, error) { return nil, settings.SetBundlesEnabled(true) })
	t.Cleanup(func() { SetBundleConversionHook(nil) })
	if err := settings.setBool("multiNodeMode", true); err != nil {
		t.Fatal(err)
	}
	convert := AssistantStep{Tool: "convert_bundles"}
	if err := assistantPlanIntent("Create a bundle", []AssistantStep{convert}, assistantInventory{}); err == nil {
		t.Fatal("unrequested site-wide conversion")
	}
	if err := assistantPlanIntent("Включи режим пакетов", []AssistantStep{convert}, assistantInventory{}); err != nil {
		t.Fatal(err)
	}
	if _, _, err := assistantExecute(context.Background(), 1, convert); err != nil {
		t.Fatal(err)
	}
	ib := model.Inbound{UserId: 1, Protocol: model.VLESS, Tag: "pool-target", Port: 443, Settings: "{}", StreamSettings: "{}"}
	node := model.Node{Name: "Worker", Address: "http://worker:2054", Enable: true}
	bal := model.Balancer{Name: "Balancer", Engine: model.BalancerEngineHAProxy}
	for _, o := range []any{&ib, &node, &bal} {
		if err := db.Create(o).Error; err != nil {
			t.Fatal(err)
		}
	}
	if err := db.Create(&model.InboundNodeMapping{InboundId: ib.Id, NodeId: node.Id}).Error; err != nil {
		t.Fatal(err)
	}
	on, off := true, false
	step := AssistantStep{Tool: "create_pool", BalancerID: bal.Id, InboundID: ib.Id, Port: 4433, Algorithm: "leastconn", WeightMode: "ping", ProxyProtocol: &on, HealthCheck: &off, SubMode: "replace"}
	if err := validateAssistantPlan(1, assistantInventory{Multi: true}, []AssistantStep{step}); err != nil {
		t.Fatal(err)
	}
	id, _, err := assistantExecute(context.Background(), 1, step)
	if err != nil {
		t.Fatal(err)
	}
	var pool model.BalancerPool
	if err := db.First(&pool, id).Error; err != nil || pool.Algorithm != "leastconn" || pool.WeightMode != "ping" || !pool.ProxyProtocol || pool.HealthCheck || pool.SubMode != "replace" || !pool.SubEnabled || !pool.AutoMembers {
		t.Fatal(pool, err)
	}
	edit := AssistantStep{Tool: "set_pool_subscription", PoolID: id, SubEnabled: &off}
	if err := validateAssistantPlan(2, assistantInventory{Multi: true}, []AssistantStep{edit}); err == nil {
		t.Fatal("cross-owner pool accepted")
	}
	if _, _, err := assistantExecute(context.Background(), 2, edit); err == nil {
		t.Fatal("cross-owner update succeeded")
	}
	if _, _, err := assistantExecute(context.Background(), 1, edit); err != nil {
		t.Fatal(err)
	}
	if err := db.First(&pool, id).Error; err != nil || pool.SubEnabled || pool.HealthCheck || pool.Algorithm != "leastconn" {
		t.Fatal("incorrect pool after publication edit", pool, err)
	}

	other := model.Balancer{Name: "Internal pool only", Engine: model.BalancerEngineHAProxy}
	if err := db.Create(&other).Error; err != nil {
		t.Fatal(err)
	}
	step.BalancerID, step.SubEnabled = other.Id, &off
	second, _, err := assistantExecute(context.Background(), 1, step)
	var internal model.BalancerPool
	if err != nil {
		t.Fatal(err)
	}
	if err = db.First(&internal, second).Error; err != nil || internal.SubEnabled {
		t.Fatal("explicit subscription opt-out was lost", err)
	}

}
