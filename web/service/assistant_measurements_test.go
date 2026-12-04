package service

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/konstpic/sharx-code/v2/database/model"
	"github.com/konstpic/sharx-code/v2/database/testdb"
)

func TestAssistantMeasurementHistoryThroughChat(t *testing.T) {
	db := testdb.New(t)
	settings := SettingService{}
	for _, k := range []string{"assistantEnabled", "multiNodeMode"} {
		if e := settings.setBool(k, true); e != nil {
			t.Fatal(e)
		}
	}
	ctx := context.Background()
	ib := model.Inbound{UserId: 7, Tag: "private-measurement-tag", Protocol: model.VLESS, Port: 44901, Enable: true, Settings: `{"encryption":"none"}`, StreamSettings: `{"network":"tcp","security":"none"}`}
	client := model.ClientEntity{UserId: 7, Name: "private-measurement-client", UUID: "private-measurement-secret", Enable: true}
	node := model.Node{Name: "worker", Address: "http://private-worker.example:1001", Enable: true}
	for _, v := range []any{&ib, &client, &node} {
		if e := db.Create(v).Error; e != nil {
			t.Fatal(e)
		}
	}
	for _, v := range []any{&model.ClientInboundMapping{ClientId: client.Id, InboundId: ib.Id}, &model.InboundNodeMapping{InboundId: ib.Id, NodeId: node.Id}} {
		if e := db.Create(v).Error; e != nil {
			t.Fatal(e)
		}
	}
	a := new(Assistant)
	chat := func(owner int, q string) AssistantReply {
		t.Helper()
		r, e := a.Chat(ctx, 1, owner, []AssistantMessage{{"user", q}}, "", "ru", AssistantScreen{})
		if e != nil {
			t.Fatal(e)
		}
		return r
	}
	target := fmt.Sprintf("подключения #%d для клиента #%d на ноде #%d", ib.Id, client.Id, node.Id)
	propose := func(command string) AssistantStep {
		t.Helper()
		r := chat(7, command)
		if r.Plan == nil || len(r.Plan.Steps) != 1 || len(r.Plan.Results) != 0 || !strings.Contains(r.Text, "HTTPS-запросов") {
			t.Fatalf("expected a measurement proposal: %+v", r)
		}
		step := r.Plan.Steps[0]
		if step.Tool != "measure_tunnel" || step.NodeID != node.Id || step.InboundID != ib.Id || step.ClientID != client.Id || !validMeasurementStep(step) {
			t.Fatal(step)
		}
		return step
	}
	base := propose("Сними базовый замер " + target)
	if base.MeasurementPurpose != "baseline" || base.AttemptCount != 8 || base.IntervalMs != 1000 {
		t.Fatal(base)
	}
	simple := propose(fmt.Sprintf("Проверь потери и скачки задержки по туннелю #%d", ib.Id))
	if simple.ClientID != client.Id || simple.NodeID != node.Id {
		t.Fatal(simple)
	}
	var n int64
	if e := db.Table(measurementTable).Count(&n).Error; e != nil || n != 0 {
		t.Fatal(n, e)
	}
	recheckText := "Повтори замер " + target + " и сравни"
	if r := chat(7, "Не запускай замер "+target+", просто покажи историю"); r.Plan != nil || !strings.Contains(r.Text, "нет сохранённых") {
		t.Fatal(r)
	}
	if r := chat(7, "Проверь историю замеров "+target); r.Plan != nil {
		t.Fatal(r)
	}
	if r := chat(7, "Сними базовый замер "+target+" с интервалом 10 секунд"); r.Plan != nil || !strings.Contains(r.Text, "2 секунд") {
		t.Fatal(r)
	}
	start := time.Date(2026, 1, 2, 9, 10, 11, 0, time.UTC)
	calls := 0
	run := func(s AssistantStep, day int, ms int64, failed bool) (string, error) {
		t.Helper()
		_, result, e := executeTunnelMeasurement(ctx, 7, s, func(_ context.Context, owner int, step AssistantStep, count int, interval time.Duration) ([]assistantProbeSample, error) {
			calls++
			if owner != 7 || step.measurementKey != s.measurementKey || interval != time.Duration(s.IntervalMs)*time.Millisecond {
				t.Fatal(owner, step)
			}
			var samples []assistantProbeSample
			for i := 0; i < count; i++ {
				p := assistantProbeSample{StartedAt: start.AddDate(0, 0, day).Add(time.Duration(i) * time.Second), Elapsed: time.Duration(ms+int64(i)) * time.Millisecond, Outcome: "ok", HTTPStatus: 204}
				if failed && i == count-1 {
					p.Outcome, p.HTTPStatus, p.Phase, p.Elapsed = "timeout", 0, "destination_tls", 5*time.Second
				}
				samples = append(samples, p)
			}
			return samples, nil
		})
		return result, e
	}
	baseReport, e := run(base, 0, 10, false)
	if e != nil || !strings.Contains(baseReport, "HTTPS 204 8/8") || !strings.Contains(baseReport, "медиана 13.5 мс") {
		t.Fatal(baseReport, e)
	}
	if _, e := run(base, 1, 999, false); e != nil || calls != 1 {
		t.Fatal(calls, e)
	}
	repeat := propose(recheckText)
	report, e := run(repeat, 4, 110, true)
	if e != nil {
		t.Fatal(e)
	}
	for _, v := range []string{"HTTPS 204 7/8", "destination_tls", "12.5%", "2026-01-02", "2026-01-06", "Изменение медианы +99.5 мс", "+12.5 п.п."} {
		if !strings.Contains(report, v) {
			t.Fatalf("missing %q: %s", v, report)
		}
	}
	different := propose(recheckText + " с интервалом 2 секунды")
	if report, e := run(different, 5, 21, false); e != nil || !strings.Contains(report, "нет более ранней базовой") {
		t.Fatal(report, e)
	}
	// Starting an unrelated assistant instance simulates a panel restart.
	a = new(Assistant)
	history := chat(7, "Покажи историю замеров "+target)
	for _, v := range []string{"2026-01-02", "2026-01-06", "2026-01-07", "HTTPS 204 8/8"} {
		if !strings.Contains(history.Text, v) {
			t.Fatal(history.Text)
		}
	}
	if history.Plan != nil || strings.Contains(history.Text, "private-") || calls != 3 {
		t.Fatal(history, calls)
	}
	compare := chat(7, "Сравни замеры "+target+" за 2026-01-02 и 06.01.2026")
	if compare.Plan != nil || !strings.Contains(compare.Text, "+99.5 мс") || strings.Contains(compare.Text, "2026-01-07") {
		t.Fatal(compare)
	}
	mismatch := chat(7, "Сравни замеры "+target+" за 2026-01-02 и 2026-01-07")
	if !strings.Contains(mismatch.Text, "нет пары") {
		t.Fatal(mismatch)
	}
	absent := chat(8, "Покажи историю замеров "+target)
	if strings.Contains(absent.Text, "2026-01-") || absent.Plan != nil {
		t.Fatal(absent)
	}
	// Eligibility changes do not erase earlier observations.
	if e := db.Model(&client).Update("enable", false).Error; e != nil {
		t.Fatal(e)
	}
	if r := chat(7, "Покажи историю замеров "+target); !strings.Contains(r.Text, "2026-01-02") {
		t.Fatal(r)
	}
	if r := chat(7, recheckText); r.Plan != nil {
		t.Fatal(r)
	}
	if e := db.Model(&ib).Update("port", 44902).Error; e != nil {
		t.Fatal(e)
	}
	if _, e := run(base, 0, 10, false); !errors.Is(e, errMeasurementTarget) || calls != 3 {
		t.Fatal(e, calls)
	}
	if r := chat(7, "Покажи историю замеров "+target); !strings.Contains(r.Text, "нет сохранённых") {
		t.Fatal(r)
	}
}

func TestAssistantMeasurementPartialStandalone(t *testing.T) {
	db := testdb.New(t)
	if e := (&SettingService{}).setBool("multiNodeMode", false); e != nil {
		t.Fatal(e)
	}
	ib := model.Inbound{UserId: 9, Tag: "standalone", Enable: true, Protocol: model.VLESS, Port: 443}
	cl := model.ClientEntity{UserId: 9, Name: "standalone-client", Enable: true}
	for _, v := range []any{&ib, &cl} {
		if e := db.Create(v).Error; e != nil {
			t.Fatal(e)
		}
	}
	if e := db.Create(&model.ClientInboundMapping{ClientId: cl.Id, InboundId: ib.Id}).Error; e != nil {
		t.Fatal(e)
	}
	s := AssistantStep{Tool: "measure_tunnel", InboundID: ib.Id, ClientID: cl.Id, MeasurementPurpose: "baseline", AttemptCount: 8, IntervalMs: 1000}
	ctx := context.Background()
	if e := prepareMeasurement(ctx, 9, &s, "ru"); e != nil {
		t.Fatal(e)
	}
	runner := func(context.Context, int, AssistantStep, int, time.Duration) ([]assistantProbeSample, error) {
		return nil, errors.New("secret-private-domain.invalid sensitive-input")
	}
	_, report, e := executeTunnelMeasurement(ctx, 9, s, runner)
	if e != nil || strings.Contains(report, "secret") || !strings.Contains(report, "HTTPS 204 0/0") || !strings.Contains(report, "probe_unavailable") || strings.Contains(report, "100.0%") {
		t.Fatal(report, e)
	}
	if e := prepareMeasurement(ctx, 9, &s, "ru"); e != nil {
		t.Fatal(e)
	}
	runner = func(context.Context, int, AssistantStep, int, time.Duration) ([]assistantProbeSample, error) {
		return []assistantProbeSample{{StartedAt: time.Now(), Elapsed: time.Second, Outcome: "canceled", Phase: "private url"}}, errors.New("probe_canceled: secret-input")
	}
	_, report, e = executeTunnelMeasurement(ctx, 9, s, runner)
	if e != nil || strings.Contains(report, "private") || strings.Contains(report, "secret") || !strings.Contains(report, "отменено 1") {
		t.Fatal(report, e)
	}
}
