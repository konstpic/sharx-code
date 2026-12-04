package service

import (
	"context"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"

	"github.com/konstpic/sharx-code/v2/database/model"
	"github.com/konstpic/sharx-code/v2/database/testdb"
)

func TestAssistantPreparedWorkerTarget(t *testing.T) {
	testdb.New(t)
	t.Setenv("XUI_ASSISTANT_WORKER_NAME", "Bench Worker")
	t.Setenv("XUI_ASSISTANT_WORKER_API_URL", "http://worker:8080/")
	t.Setenv("XUI_ASSISTANT_WORKER_PUBLIC_HOST", "192.168.0.64")
	t.Setenv("XUI_ASSISTANT_WORKER_PUBLIC_PORT", "44455")
	name, host, port, err := assistantPreparedWorkerTarget()
	if err != nil || name != "Bench Worker" || host != "192.168.0.64" || port != 44455 {
		t.Fatalf("wrong configured worker: %v", err)
	}
	if _, _, err = registerAssistantPreparedWorker(context.Background(), "hallucinated name"); err == nil {
		t.Fatal("accepted a different worker")
	}
	for _, endpoint := range []string{"http://worker:8080?secret=bad", "http://u:p@worker:8080", "http://worker:8080/private", "http://127.0.0.1:8080"} {
		t.Setenv("XUI_ASSISTANT_WORKER_API_URL", endpoint)
		if _, _, _, err := assistantPreparedWorkerTarget(); err == nil {
			t.Fatal("accepted invalid API origin")
		}
	}
}

func TestAssistantPreparedWorkerRegistration(t *testing.T) {
	db := testdb.New(t)
	var calls atomic.Int32
	status := http.StatusUnauthorized
	redirect := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { t.Error("followed worker redirect") }))
	defer redirect.Close()
	worker := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		if r.URL.Path != "/api/v1/status" || r.Header.Get("Authorization") == "" {
			t.Error("missing authenticated native status request")
		}
		if status == http.StatusFound {
			w.Header().Set("Location", redirect.URL)
		}
		w.WriteHeader(status)
		w.Write([]byte(`{"running":false,"sharxVersion":"fixture"}`))
	}))
	defer worker.Close()
	target := assistantPreparedWorker{name: "Prepared worker", api: worker.URL}
	ctx := context.Background()
	if _, _, err := target.register(ctx); err == nil || calls.Load() != 0 {
		t.Fatal("contacted worker while mode disabled")
	}
	if err := (&SettingService{}).SetMultiNodeMode(true); err != nil {
		t.Fatal(err)
	}
	for _, code := range []int{http.StatusUnauthorized, http.StatusFound, http.StatusServiceUnavailable} {
		status = code
		if _, _, err := target.register(ctx); err == nil {
			t.Fatal("registered an unverified worker")
		}
	}
	var count int64
	if err := db.Model(&model.Node{}).Count(&count).Error; err != nil || count != 0 {
		t.Fatal("failed probes persisted a node")
	}
	status = http.StatusOK
	id, name, err := target.register(ctx)
	if err != nil || id == 0 || name != target.name {
		t.Fatalf("registration failed %v", err)
	}
	if again, _, err := target.register(ctx); err != nil || again != id {
		t.Fatalf("registration retry duplicated worker: %v", err)
	}
	target.name = "Another name"
	if _, _, err := target.register(ctx); err == nil {
		t.Fatal("conflicting endpoint was reused")
	}
}

func TestAssistantPreparedWorkerPanelOverride(t *testing.T) {
	testdb.New(t)
	t.Setenv("XUI_ASSISTANT_WORKER_NAME", "Docker worker")
	t.Setenv("XUI_ASSISTANT_WORKER_API_URL", "http://worker:2054")
	t.Setenv("XUI_ASSISTANT_WORKER_PUBLIC_HOST", "worker.example.com")
	t.Setenv("XUI_ASSISTANT_WORKER_PUBLIC_PORT", "443")
	a := Assistant{plans: map[string]*AssistantPlan{
		"pending-worker": {Steps: []AssistantStep{{Tool: "register_worker"}}},
		"unrelated":      {Steps: []AssistantStep{{Tool: "create_group"}}},
	}}
	cfg, saved, err := a.PreparedWorkerSettings()
	if err != nil || saved || cfg.Name != "Docker worker" {
		t.Fatal("deployment fallback unavailable", err)
	}
	invalid := cfg
	invalid.APIURL = "http://worker:2054?token=secret-fixture"
	if err := a.ConfigurePreparedWorker(&invalid); err == nil || a.plans["pending-worker"] == nil {
		t.Fatal("invalid URL accepted or pending plan invalidated")
	}
	cfg.Name = "Panel worker"
	cfg.PublicPort = 8443
	if err := a.ConfigurePreparedWorker(&cfg); err != nil {
		t.Fatal(err)
	}
	if a.plans["pending-worker"] != nil || a.plans["unrelated"] == nil {
		t.Fatal("incorrect plan invalidation")
	}
	name, _, port, err := assistantPreparedWorkerTarget()
	if err != nil || name != cfg.Name || port != 8443 {
		t.Fatal("panel override not selected", err)
	}
	if _, _, err := applyAssistantSetting(context.Background(), AssistantStep{Setting: "assistantPreparedWorker", Value: "{}"}); err == nil {
		t.Fatal("agent can modify its trusted target")
	}
	if err := a.ConfigurePreparedWorker(nil); err != nil {
		t.Fatal(err)
	}
	cfg, saved, err = a.PreparedWorkerSettings()
	if err != nil || saved || cfg.Name != "Docker worker" {
		t.Fatal("failed to restore deployment target", err)
	}
	t.Setenv("XUI_ASSISTANT_WORKER_API_URL", "https://bad:secret-fixture@worker:2054")
	cfg, _, err = a.PreparedWorkerSettings()
	if err != nil || cfg.APIURL != "" {
		t.Fatal("invalid deployment credential exposed in response")
	}
}
