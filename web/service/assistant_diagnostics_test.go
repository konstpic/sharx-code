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
	"github.com/konstpic/sharx-code/v2/logger"
)

func diagnosticLine(core, channel, level, msg string) string {
	b, _ := json.Marshal(logger.Entry{Source: "node", Component: core, Channel: channel, Level: level, Msg: msg})
	return string(b)
}

func TestAssistantDiagnosticClassCountsAndPrivacy(t *testing.T) {
	secret := "10.9.9.14 private.invalid access_token=unused-fixture"
	lines := []string{
		diagnosticLine("xray", "access", "info", "accepted "+secret),
		diagnosticLine("telemt", "service", "warn", "DNS lookup failed: i/o timeout "+secret),
		diagnosticLine("telemt", "service", "error", "internal "+secret),
		diagnosticLine("telemt", "service", "info", "previous instance resolved timeout"),
		diagnosticLine("amneziawg", "service", "error", "bind: address already in use "+secret),
		diagnosticLine("xray", "service", "error", "connection refused "+secret),
		diagnosticLine("unknown", "service", "error", secret),
		"unstructured " + secret,
	}
	d := summarizeDiagnosticTail(lines)
	report := d.report(7, []int{0, 1, 2}, "en")
	for _, part := range []string{"Worker #7", "8 recent records", "Xray · service — 1 records, WARN 0, ERROR 1", "Xray · access — 1 records, WARN 0, ERROR 0", "Telemt · service — 3 records, WARN 1, ERROR 1", "timeout 1", "DNS failure 1", "unclassified 1", "address in use 1", "structure — 1"} {
		if !strings.Contains(report, part) {
			t.Errorf("missing %q in %s", part, report)
		}
	}
	for _, s := range strings.Fields(secret) {
		if strings.Contains(report, s) {
			t.Fatal("exposed worker data")
		}
	}
	x := d.report(7, []int{0}, "ru")
	if strings.Contains(x, "Telemt") || strings.Contains(x, "AmneziaWG") {
		t.Fatal(x)
	}
	if v := summarizeDiagnosticTail(nil).report(7, []int{2}, "ru"); !strings.Contains(v, "записей компонента в этой выборке нет") {
		t.Fatal(v)
	}
}

func TestAssistantDiagnosticWorkerReadAndMode(t *testing.T) {
	db := testdb.New(t)
	if err := db.Create(&model.PanelPairing{Id: 1, AuthSecret: "fixture-local-worker-pairing"}).Error; err != nil {
		t.Fatal(err)
	}
	s := SettingService{}
	if e := s.setBool("assistantEnabled", true); e != nil {
		t.Fatal(e)
	}
	var count atomic.Int32
	api := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		count.Add(1)
		if r.Method != "GET" || r.URL.Path != "/api/v1/service-logs" || r.URL.Query().Get("count") != "100" || r.URL.Query().Get("level") != "debug" || !strings.HasPrefix(r.Header.Get("Authorization"), "Bearer ") {
			t.Error("wrong worker API request")
		}
		_ = json.NewEncoder(w).Encode(map[string]any{"logs": []string{diagnosticLine("telemt", "service", "error", "connection refused mock-private.invalid"), diagnosticLine("xray", "access", "info", "accepted private")}})
	}))
	defer api.Close()
	node := model.Node{Name: "North Gate", Address: api.URL, Enable: true}
	if e := db.Create(&node).Error; e != nil {
		t.Fatal(e)
	}
	a := Assistant{}
	chat := func(q, id string) AssistantReply {
		t.Helper()
		r, e := a.Chat(context.Background(), 1, 1, []AssistantMessage{{"user", q}}, "", "ru", AssistantScreen{QuestionID: id})
		if e != nil {
			t.Fatal(e)
		}
		return r
	}
	q := fmt.Sprintf("Проанализируй ошибки Xray на ноде #%d", node.Id)
	if r := chat(q, ""); r.Page != "settings/general" || r.Plan != nil || count.Load() != 0 {
		t.Fatal(r)
	}
	if e := s.setBool("multiNodeMode", true); e != nil {
		t.Fatal(e)
	}
	if r := chat(q, ""); count.Load() != 1 || !strings.Contains(r.Text, "Xray · access") || strings.Contains(r.Text, "Telemt") {
		t.Fatal(r)
	}
	if r := chat("Посмотри ошибки Telemt на ноде North Gate", ""); count.Load() != 2 || !strings.Contains(r.Text, "отказ в соединении 1") || strings.Contains(r.Text, "private") {
		t.Fatal(r)
	}
	r := chat("Проверь журналы ноды", "")
	if r.Question == nil || r.Question.Field != "diagnosticNode" || count.Load() != 2 {
		t.Fatal(r)
	}
	if v := chat("North Gate", r.Question.ID); v.Question != nil || !strings.Contains(v.Text, "AmneziaWG") || count.Load() != 3 {
		t.Fatal(v)
	}
	if e := db.Model(&node).Update("enable", false).Error; e != nil {
		t.Fatal(e)
	}
	if r := chat(q, ""); count.Load() != 3 || !strings.Contains(r.Text, "отключена") {
		t.Fatal(r)
	}
	for _, q := range []string{"Как настроить логирование Xray на ноде #1?", "Проверь журнал ноды #1 и перезапусти Xray", "Do not check worker logs", "удали логи на ноде #1", "Покажи журнал балансира на ноде #1"} {
		if _, ok, _ := assistantNodeDiagnostics(context.Background(), assistantConversation{goal: q}, "ru"); ok {
			t.Fatal("took unrelated request", q)
		}
	}
}

func TestAssistantDiagnosticBoundsAndRedirect(t *testing.T) {
	db := testdb.New(t)
	var outbound atomic.Int32
	other := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { outbound.Add(1) }))
	defer other.Close()
	path := "ok"
	api := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch path {
		case "redirect":
			http.Redirect(w, r, other.URL, http.StatusFound)
		case "auth":
			w.WriteHeader(http.StatusUnauthorized)
			fmt.Fprint(w, "private error body")
		case "oversize":
			fmt.Fprint(w, strings.Repeat("x", diagnosticBytes+1))
		case "count":
			json.NewEncoder(w).Encode(map[string]any{"logs": make([]string, diagnosticTail+1)})
		case "invalid":
			fmt.Fprint(w, `{"other":"private"}`)
		default:
			fmt.Fprint(w, `{"logs":null}`)
		}
	}))
	defer api.Close()
	n := &model.Node{Address: api.URL}
	ctx := context.Background()
	if _, err := diagnosticWorkerTail(ctx, n); err == nil {
		t.Fatal("diagnostics initialized missing credentials")
	}
	var count int64
	if err := db.Model(&model.PanelPairing{}).Count(&count).Error; err != nil || count != 0 {
		t.Fatal("pairing store changed")
	}
	if err := db.Create(&model.PanelPairing{Id: 1, AuthSecret: "fixture-local-worker-pairing"}).Error; err != nil {
		t.Fatal(err)
	}
	for _, p := range []string{"redirect", "auth", "oversize", "count", "invalid", "ok"} {
		path = p
		_, e := diagnosticWorkerTail(ctx, n)
		if (p == "ok") != (e == nil) {
			t.Fatal(p, e)
		}
		if e != nil && (strings.Contains(e.Error(), "private") || strings.Contains(e.Error(), api.URL)) {
			t.Fatal("raw worker data exposed")
		}
	}
	if outbound.Load() != 0 {
		t.Fatal("followed worker redirect")
	}
	cancelled, cancel := context.WithCancel(ctx)
	cancel()
	if _, err := diagnosticWorkerTail(cancelled, n); err == nil {
		t.Fatal("ignored cancellation")
	}
}
