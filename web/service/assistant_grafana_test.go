package service

import (
	"context"
	"testing"

	"github.com/konstpic/sharx-code/v2/database/testdb"
)

func TestAssistantStageGrafanaCollector(t *testing.T) {
	testdb.New(t)
	ctx := context.Background()
	a := &Assistant{}
	s := SettingService{}
	const endpoint = "http://127.0.0.1:3100/loki/api/v1/push"
	plan := func(request string) AssistantStep {
		t.Helper()
		r, ok, e := a.grafanaDraft(ctx, 1, 1, "ru", request)
		if e != nil || !ok || r.Plan == nil {
			t.Fatalf("expected a reviewed collector plan: %v", e)
		}
		return r.Plan.Steps[0]
	}
	st := plan("Сохрани адрес Loki " + endpoint)
	if _, _, e := applyGrafanaDraft(ctx, st); e != nil {
		t.Fatal(e)
	}
	if v, e := s.getString("grafanaLokiUrl"); e != nil || v != endpoint {
		t.Fatal("collector was not stored")
	}
	for _, q := range []string{"Сохрани адрес Loki http://test:password@example.org/loki/api/v1/push", "Сохрани адрес Loki http://example.org/loki/api/v1/push?token=example"} {
		r, ok, e := a.grafanaDraft(ctx, 1, 1, "ru", q)
		if e != nil || !ok || r.Plan != nil {
			t.Fatal("credentials in collector URL must not reach a plan")
		}
	}
	clear := plan("Очисти адрес Loki")
	if err := s.setString("grafanaEnable", "true"); err != nil {
		t.Fatal(err)
	}
	if _, _, e := applyGrafanaDraft(ctx, clear); e == nil {
		t.Fatal("running collector was changed")
	}
	if err := s.setString("grafanaEnable", "false"); err != nil {
		t.Fatal(err)
	}
	if err := s.setString("grafanaLokiUrl", "new native value"); err != nil {
		t.Fatal(err)
	}
	if _, _, e := applyGrafanaDraft(ctx, clear); e == nil {
		t.Fatal("outdated draft overwrote another configuration")
	}
	clear = plan("Clear Loki endpoint")
	if _, _, e := applyGrafanaDraft(ctx, clear); e != nil {
		t.Fatal(e)
	}
	if v, e := s.getString("grafanaLokiUrl"); e != nil || v != "" {
		t.Fatal("collector was not cleared")
	}
}
