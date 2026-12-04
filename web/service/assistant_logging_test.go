package service

import (
	"context"
	"strings"
	"testing"

	"github.com/konstpic/sharx-code/v2/database/model"
	"github.com/konstpic/sharx-code/v2/database/testdb"
	"github.com/konstpic/sharx-code/v2/logger"
)

func TestAssistantLoggingQuestion(t *testing.T) {
	for _, q := range []string{"какие текущие настройки логирования", "Покажи настройки логов панели!", "подскажи текущий уровень логирования в Telemt", "What are the current logging settings?", "show me AmneziaWG logging settings"} {
		if !assistantLoggingQuestion.MatchString(q) {
			t.Errorf("missed %q", q)
		}
	}
	for _, q := range []string{"какие текущие настройки логирования и включи debug", "покажи последние логи", "включи debug", "как поменять настройки логирования?"} {
		if assistantLoggingQuestion.MatchString(q) {
			t.Errorf("unexpected direct lookup for %q", q)
		}
	}
}

func TestAssistantLoggingXrayDefaults(t *testing.T) {
	for _, tc := range []struct{ raw, want string }{
		{`{}`, "Access log — off, error log — console"}, {`{"log":{}}`, "Access log — console, error log — console"}, {`{"log":{"loglevel":"none","error":"/var/log/errors.log"}}`, "level none. Access log — off, error log — off"}, {`{"log":{"dnsLog":true,"maskAddress":"half"}}`, "DNS query logging — yes, address masking — half"}, {`{"log":{"maskAddress":"/24+/64"}}`, "address masking — IPv4 /24, IPv6 /64"}, {`{"log":{"error":"https://invalid.local/route?token=x"}}`, "file (path withheld)"},
	} {
		if got := savedXrayLog("en", tc.raw); !strings.Contains(got, tc.want) {
			t.Errorf("%q: %s", tc.want, got)
		}
	}
}

func TestAssistantLoggingUsesStoredAndRunningEvidence(t *testing.T) {
	db := testdb.New(t)
	ctx := context.Background()
	a := &Assistant{}
	s := &SettingService{}
	history := []AssistantMessage{{Role: "user", Content: "какие текущие настройки логирования"}}
	if _, err := a.Chat(ctx, 1, 1, history, "", "ru"); err == nil {
		t.Fatal("served disabled assistant")
	}
	for k, v := range map[string]string{
		"assistantEnabled": "true", "panelLogLevel": "error", "grafanaEnable": "true", "grafanaLokiUrl": "https://should-never-be-shared.example/?key=secret", "logRotateMaxSizeMB": "17", "logRotateMaxAgeDays": "9", "logRotateMaxBackups": "6", "logRotateCompress": "false", "xrayTemplateConfig": `{"log":{"error":"/var/log/xray/error.log","loglevel":"debug","access":"none","dnsLog":true},"unrelated":"should-never-be-shared"}`,
	} {
		if err := s.setString(k, v); err != nil {
			t.Fatal(err)
		}
	}
	if err := s.SetMultiNodeMode(true); err != nil {
		t.Fatal(err)
	}
	old := logger.CurrentRuntimeStatus()
	logger.SetMinEmitLevel("warning")
	t.Cleanup(func() { logger.SetMinEmitLevel(old.EmitLevel) })
	p := model.XrayCoreConfigProfile{UserId: 1, Name: "Owned", ConfigJson: `{"log":{"loglevel":"none"},"secret":"should-never-be-shared"}`}
	other := model.XrayCoreConfigProfile{UserId: 2, Name: "should-never-be-shared", ConfigJson: `{"log":{"loglevel":"info"}}`}
	for _, row := range []any{&p, &other} {
		if err := db.Create(row).Error; err != nil {
			t.Fatal(err)
		}
	}
	node := seedNode(t, db, "log-worker", "127.0.0.1")
	if err := db.Create(&model.ProfileNodeMapping{ProfileId: p.Id, NodeId: node.Id}).Error; err != nil {
		t.Fatal(err)
	}
	in := seedInbound(t, db, 47809, model.Telemt)
	seedInbound(t, db, 47810, model.AmneziaWG)
	if err := db.Model(in).Update("settings", `{"telemt":{"logLevel":"verbose","params":{"logging.destination":"file","logging.path":"/var/log/telemt.log","logging.rotation":"daily","logging.max_files":12},"upstreams":[{"password":"should-never-be-shared"}]}}`).Error; err != nil {
		t.Fatal(err)
	}
	reply, err := a.Chat(ctx, 1, 1, history, "", "ru")
	if err != nil {
		t.Fatal(err)
	}
	if reply.Plan != nil || reply.Page != "settings/general" {
		t.Fatal(reply.Plan, reply.Page)
	}
	for _, want := range []string{"Сохранённый уровень — error", "порог журнала в интерфейсе — warning (предупреждения и ошибки)", "17 МБ на файл, хранение до 9 дней, до 6 архивных файлов, gzip — нет", "Адрес Loki задан — да", "уровень debug", "/var/log/xray/error.log", "DNS-запросов — да", "на панели не запущен", "Owned", "Явных назначений на ноды — 1", "уровень none", "/dev/stderr", "уровень verbose, вывод — file", "Ротация — daily", "12 файлов", "AmneziaWG. Сохранённых входящих подключений — 1"} {
		if !strings.Contains(reply.Text, want) {
			t.Errorf("missing %q in %s", want, reply.Text)
		}
	}
	if strings.Contains(reply.Text, "should-never-be-shared") {
		t.Fatal("private settings or different owner exposed")
	}
	for _, core := range []string{"telemt", "amneziawg"} {
		history[0].Content = "покажи настройки логирования для " + core
		single, err := a.Chat(ctx, 1, 1, history, "", "ru")
		if err != nil || single.Page != "inbounds" || single.Plan != nil || !strings.Contains(strings.ToLower(single.Text), core) || strings.Contains(single.Text, "Loki") {
			t.Fatal(single, err)
		}
	}
}
