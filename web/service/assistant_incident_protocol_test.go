package service

import (
	"context"
	"fmt"
	"testing"

	"github.com/konstpic/sharx-code/v2/database/model"
)

func TestAssistantIncidentSelectsNamedProtocol(t *testing.T) {
	db, f := setupIncident(t)
	seq := 0
	create := func(owner int, p model.Protocol, stream string) int {
		seq++
		ib := model.Inbound{Tag: fmt.Sprintf("proto-%d", seq), UserId: owner, Enable: true, Protocol: p, Remark: string(p), StreamSettings: stream}
		if err := db.Create(&ib).Error; err != nil {
			t.Fatal(err)
		}
		return ib.Id
	}
	wg := create(7, model.WireGuard, "")
	awg := create(7, model.AmneziaWG, "")
	mt := create(7, model.Telemt, "")
	xh := create(7, model.VLESS, `{"network":"splithttp"}`)
	create(7, model.VLESS, `{"network":"tcp","nested":{"network":"xhttp"}}`)
	create(8, model.WireGuard, "")
	create(8, model.VLESS, `{"network":"xhttp"}`)
	a := new(Assistant)
	for _, tc := range []struct {
		goal string
		ids  []int
	}{
		{"Почему не работает вайргард?", []int{wg}}, {"Клиенты AmneziaWG жалуются на обрывы", []int{awg}},
		{"Когда у Амнезии был последний handshake?", []int{awg}},
		{"Проверь Telemt", []int{mt}}, {"Проверь XHTTP", []int{xh}}, {"Проверь, скачивается ли большой файл через XHTTP. Настройки не меняй.", []int{xh}}, {"Проверь туннель WireGuard и AmneziaWG", []int{wg, awg}},
		{"Клиенты VLESS жалуются на обрывы прямо во время передачи по XHTTP", []int{xh}},
	} {
		r, e := a.Chat(context.Background(), 1, 7, []AssistantMessage{{"user", tc.goal}}, "", "ru", AssistantScreen{})
		if e != nil || r.Plan == nil {
			t.Fatalf("%s: %v / %v", tc.goal, e, r)
		}
		var ids []int
		for _, s := range r.Plan.Steps {
			if s.Tool == "inspect_connection_path" {
				ids = append(ids, s.InboundID)
			}
		}
		if len(ids) != len(tc.ids) {
			t.Fatalf("%s: got %v want %v (raw VLESS fixture %d)", tc.goal, ids, tc.ids, f.inbound.Id)
		}
		for i, id := range ids {
			if id != tc.ids[i] {
				t.Fatalf("%s: inspected %v wanted %v", tc.goal, ids, tc.ids)
			}
		}
	}
}
