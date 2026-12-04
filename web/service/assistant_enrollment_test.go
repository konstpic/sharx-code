package service

import (
	"context"
	"testing"

	"github.com/konstpic/sharx-code/v2/database/model"
	"github.com/konstpic/sharx-code/v2/database/testdb"
)

func TestPreparedNodeDraftFromOperatorInput(t *testing.T) {
	for _, tc := range []struct {
		text, name, address string
	}{
		{"Подключи подготовленную ноду «Bench Worker» по адресу http://bench-worker.test:8080", "Bench Worker", "http://bench-worker.test:8080"},
		{"Зарегистрируй ноду Bench Worker по адресу https://worker.test:443", "Bench Worker", "https://worker.test:443"},
		{"Register the prepared worker named Lab East at http://[fd00::a]:80", "Lab East", "http://[fd00::a]:80"},
		{"Добавь ноду «Север»", "Север", ""},
		{"Зарегистрируй ноду по адресу http://worker.test:8080", "", "http://worker.test:8080"},
		{"Register the node called Blue", "Blue", ""},
		{"Подключи ноду «Север» по адресу http://worker.test", "Север", ""},
		{"Подключи ноду «Север» и проверь сайт https://example.test:8443", "Север", ""},
		{"Подключи ноду и проверь https://example.test:8443", "", ""},
		{"Подключи ноду «Север» по адресу http://user:pass@worker.test:8080", "Север", ""},
		{"Подключи ноду «Север» по адресу http://worker.test:8080/?token=fake", "Север", ""},
		{"Подключи ноду «Север» по адресу http://169.254.169.254:8080", "Север", ""},
		{"Подключи ноду «Север» по адресу https://worker.test:8080. Пароль: тест", "", ""},
		{"Подключи ноду «Север», не заполняй форму", "", ""},
	} {
		got := assistantPreparedNodeHandoff(tc.text, "ru")
		if got.Page != "nodes" || got.Plan != nil || got.Control != 0 || got.NodeEnrollment == nil || got.NodeEnrollment.Name != tc.name || got.NodeEnrollment.Address != tc.address {
			t.Errorf("%s: draft=%+v", tc.text, got.NodeEnrollment)
		}
	}
	for _, q := range []string{"Как подключить подготовленную ноду?", "Не добавь ноду", "Подключи ноду только если она уже есть?", "Register a worker, do not open a form"} {
		if directPreparedNodeRequest(q) {
			t.Errorf("unexpected wizard for %q", q)
		}
	}
}

func TestPreparedWorkerHandoffNeverRegisters(t *testing.T) {
	db := testdb.New(t)
	cfg := &SettingService{}
	if err := cfg.setBool("assistantEnabled", true); err != nil {
		t.Fatal(err)
	}
	for _, multi := range []bool{false, true} {
		if err := cfg.setBool("multiNodeMode", multi); err != nil {
			t.Fatal(err)
		}
		q := []AssistantMessage{{Role: "user", Content: "Подключи подготовленную ноду «Москва» по адресу https://192.168.10.11:8080"}}
		r, err := (&Assistant{}).Chat(context.Background(), 1, 1, q, "", "ru")
		if err != nil || r.Plan != nil || (r.NodeEnrollment != nil) != multi || (r.Page == "nodes") != multi {
			t.Fatalf("multi=%t: %+v, %v", multi, r, err)
		}
		var n int64
		if err := db.Model(&model.Node{}).Count(&n).Error; err != nil || n != 0 {
			t.Fatal(n, err)
		}
	}
}
