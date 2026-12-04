package service

import (
	"context"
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

func TestAssistantTunnelDiagnosisThenExplicitProbe(t *testing.T) {
	db := testdb.New(t)
	s := SettingService{}
	for _, k := range []string{"assistantEnabled", "multiNodeMode"} {
		if e := s.setBool(k, true); e != nil {
			t.Fatal(e)
		}
	}
	if e := db.Create(&model.PanelPairing{Id: 1, AuthSecret: "fixture-local-worker-pairing"}).Error; e != nil {
		t.Fatal(e)
	}
	neverModel := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		t.Error("read-only diagnostic unexpectedly reached the LLM")
		w.WriteHeader(500)
	}))
	defer neverModel.Close()
	t.Setenv("SHARX_ASSISTANT_BASE_URL", neverModel.URL)
	t.Setenv("SHARX_ASSISTANT_MODEL", "mock")
	var statusCalls atomic.Int32
	api := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != "GET" || !strings.HasPrefix(r.Header.Get("Authorization"), "Bearer ") {
			t.Error("wrong worker API method or auth")
		}
		switch r.URL.Path {
		case "/api/v1/status":
			statusCalls.Add(1)
			fmt.Fprint(w, `{"running":true,"private":"secret-worker-domain.invalid"}`)
		case "/api/v1/inbound-listener":
			http.NotFound(w, r)
		default:
			t.Error("unexpected worker request", r.URL.Path)
		}
	}))
	defer api.Close()
	worker := model.Node{Name: "Private worker", Address: api.URL, Enable: true}
	if e := db.Create(&worker).Error; e != nil {
		t.Fatal(e)
	}
	ib := model.Inbound{UserId: 7, Tag: "private-runtime-tag", Protocol: model.VLESS, Port: 44201, Enable: true, Up: 2, Down: 3, Total: 9999, Settings: `{"encryption":"none","clients":[{"id":"private-client"}]}`, StreamSettings: `{"network":"tcp","security":"none"}`}
	if e := db.Create(&ib).Error; e != nil {
		t.Fatal(e)
	}
	if e := db.Create(&model.InboundNodeMapping{InboundId: ib.Id, NodeId: worker.Id}).Error; e != nil {
		t.Fatal(e)
	}
	client := model.ClientEntity{Name: "private-client", UserId: 7, UUID: "private-credential", Enable: true}
	if e := db.Create(&client).Error; e != nil {
		t.Fatal(e)
	}
	if e := db.Create(&model.ClientInboundMapping{ClientId: client.Id, InboundId: ib.Id}).Error; e != nil {
		t.Fatal(e)
	}
	a := Assistant{}
	chat := func(owner int, q, question string) AssistantReply {
		t.Helper()
		r, e := a.Chat(context.Background(), 1, owner, []AssistantMessage{{"user", q}}, "", "ru", AssistantScreen{QuestionID: question})
		if e != nil {
			t.Fatal(e)
		}
		return r
	}
	q := fmt.Sprintf("Почему не работает туннель #%d?", ib.Id)
	probe := fmt.Sprintf("Проверь HTTPS через подключение #%d для клиента #%d на ноде #%d", ib.Id, client.Id, worker.Id)
	r := chat(7, q, "")
	for _, part := range []string{"включено", "5 байт из 9999", "назначенных нод — 1", "Xray запущен", probe, "Клиентский трафик не проверялся"} {
		if !strings.Contains(r.Text, part) {
			t.Errorf("missing %q in %s", part, r.Text)
		}
	}
	if strings.Contains(r.Text, "private") || strings.Contains(r.Text, api.URL) || r.Plan != nil || r.Control != 0 || r.Page != "" || statusCalls.Load() != 1 {
		t.Fatal(r, statusCalls.Load())
	}
	missing := chat(8, q, "")
	if !strings.Contains(missing.Text, "недоступно в этой панели") || statusCalls.Load() != 1 {
		t.Fatal(missing)
	}
	ask := chat(7, "Диагностика подключения", "")
	if ask.Question == nil || ask.Question.Field != "tunnelInbound" {
		t.Fatal(ask)
	}
	answer := chat(7, fmt.Sprintf("#%d", ib.Id), ask.Question.ID)
	if !strings.Contains(answer.Text, probe) || statusCalls.Load() != 2 {
		t.Fatal(answer, statusCalls.Load())
	}
	for _, msg := range []string{probe, strings.Replace(probe, "HTTPS", "реальный трафик", 1)} {
		p := chat(7, msg, "")
		if p.Plan == nil || len(p.Plan.Steps) != 1 || statusCalls.Load() != 2 {
			t.Fatal(p, statusCalls.Load())
		}
		step := p.Plan.Steps[0]
		if step.Tool != "verify_proxy" || step.NodeID != worker.Id || step.InboundID != ib.Id || step.ClientID != client.Id || len(p.Plan.Results) != 0 {
			t.Fatal(p.Plan)
		}
	}
	if e := db.Model(&client).Update("expiry_time", time.Now().Add(-time.Hour).UnixMilli()).Error; e != nil {
		t.Fatal(e)
	}
	if p := chat(7, probe, ""); p.Plan != nil || statusCalls.Load() != 2 {
		t.Fatal(p)
	}
	if v := chat(7, q, ""); !strings.Contains(v.Text, "не найден включённый назначенный клиент") || strings.Contains(v.Text, probe) {
		t.Fatal(v)
	}
	if e := db.Model(&ib).Updates(map[string]any{"enable": false, "expiry_time": time.Now().Add(-time.Hour).UnixMilli(), "total": 5}).Error; e != nil {
		t.Fatal(e)
	}
	if e := db.Where("inbound_id=?", ib.Id).Delete(&model.InboundNodeMapping{}).Error; e != nil {
		t.Fatal(e)
	}
	r = chat(7, fmt.Sprintf("Диагностика подключения #%d", ib.Id), "")
	for _, part := range []string{"отключено", "Срок истёк", "Лимит исчерпан", "назначенных нод — 0"} {
		if !strings.Contains(r.Text, part) {
			t.Fatal(r)
		}
	}
	if statusCalls.Load() != 3 || r.Plan != nil {
		t.Fatal(r, statusCalls.Load())
	}
	if e := s.setBool("multiNodeMode", false); e != nil {
		t.Fatal(e)
	}
	r = chat(7, q, "")
	if !strings.Contains(r.Text, "локальная панель") || statusCalls.Load() != 3 {
		t.Fatal(r)
	}
}

func TestAssistantTunnelScopeAndCoreEvidence(t *testing.T) {
	for _, q := range []string{"не проверяй туннель #1", "Создай подключение и проверь туннель #1", "Проверь реальный трафик через подключение #1 для клиента #2 на ноде #3", "check HTTPS through inbound #1 for client #2 on node #3"} {
		if _, ok, _ := assistantTunnelDiagnostics(context.Background(), 7, assistantConversation{goal: q}, "ru"); ok {
			t.Fatal("captured a different task", q)
		}
	}
	for _, q := range []string{"Проверь HTTPS через подключение #1 для клиента #2 на ноде #3 через example.invalid:5555", "Проверь HTTPS через подключение #1 для клиента #2 на ноде #3 и останови Xray"} {
		if tunnelProbeCommand.MatchString(q) {
			t.Fatal("accepted additional target or action", q)
		}
	}
	yes, no, n := true, false, 3
	for _, tc := range []struct {
		s          tunnelCoreStatus
		core, part string
	}{
		{tunnelCoreStatus{}, "Xray", "unknown"}, {tunnelCoreStatus{Running: &no}, "Xray", "stopped"},
		{tunnelCoreStatus{AmneziaWGCount: &n, AmneziaWGRunning: &yes}, "AmneziaWG", "3"},
		{tunnelCoreStatus{TelemtCount: &n, TelemtRunning: &no}, "Telemt", "unknown"},
	} {
		if got := tc.s.describe(tc.core, "en"); !strings.Contains(got, tc.part) {
			t.Fatal(tc, got)
		}
	}
	if (tunnelCoreStatus{TelemtCount: &n, TelemtRunning: &no}).telemtActive() {
		t.Fatal("ambiguous DC status treated as running")
	}
}
