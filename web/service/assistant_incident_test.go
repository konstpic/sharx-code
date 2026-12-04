package service

import (
	"context"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/konstpic/sharx-code/v2/database/model"
	"github.com/konstpic/sharx-code/v2/database/testdb"
	"gorm.io/gorm"
)

type testIncidentRoute struct {
	inbound          model.Inbound
	client           model.ClientEntity
	bundle           model.Bundle
	row              model.BundleHost
	old, new         model.Node
	oldHost, newHost model.Host
}

func seedIncidentRoute(t *testing.T, db *gorm.DB, owner int) testIncidentRoute {
	t.Helper()
	var f testIncidentRoute
	save := func(v any) {
		t.Helper()
		if err := db.Create(v).Error; err != nil {
			t.Fatal(err)
		}
	}
	f.inbound = model.Inbound{UserId: owner, Tag: fmt.Sprintf("incident-%d", owner), Remark: fmt.Sprintf("Connection %d", owner), Enable: true, Protocol: model.VLESS, Port: 44901, Settings: `{"encryption":"none"}`, StreamSettings: `{"network":"tcp","security":"none"}`}
	// An invalid/absent credential intentionally stops the real HTTPS runner before any public traffic.
	f.client = model.ClientEntity{UserId: owner, Name: fmt.Sprintf("fixture-%d", owner), Enable: true}
	f.bundle = model.Bundle{UserId: owner, Name: fmt.Sprintf("Subscribers %d", owner), Enable: true}
	save(&f.inbound)
	save(&f.client)
	save(&f.bundle)
	save(&model.ClientInboundMapping{ClientId: f.client.Id, InboundId: f.inbound.Id})
	save(&model.ClientBundle{ClientId: f.client.Id, BundleId: f.bundle.Id})
	add := func(n *model.Node, h *model.Host, suffix int) {
		addr := fmt.Sprintf("127.%d.0.%d", owner, suffix)
		n.Name = fmt.Sprintf("Worker %d-%d", owner, suffix)
		n.Address = "http://" + addr + ":1"
		n.Enable = true
		save(n)
		save(&model.InboundNodeMapping{InboundId: f.inbound.Id, NodeId: n.Id, IncludeInSubscription: true})
		*h = model.Host{UserId: owner, Name: n.Name, Address: addr, Enable: true, Kind: model.HostKindPlacement, Source: model.HostSourcePlacement, NodeId: &n.Id, InboundId: &f.inbound.Id}
		save(h)
	}
	add(&f.old, &f.oldHost, 2)
	add(&f.new, &f.newHost, 3)
	f.row = model.BundleHost{HostId: f.oldHost.Id, BundleId: f.bundle.Id}
	save(&f.row)
	return f
}

func setupIncident(t *testing.T) (*gorm.DB, testIncidentRoute) {
	t.Helper()
	db := testdb.New(t)
	s := SettingService{}
	for _, k := range []string{"assistantEnabled", "bundlesEnabled", "multiNodeMode"} {
		if e := s.setBool(k, true); e != nil {
			t.Fatal(e)
		}
	}
	return db, seedIncidentRoute(t, db, 7)
}

func TestAssistantIncidentComplaintAndWriteIntent(t *testing.T) {
	db, f := setupIncident(t)
	other := seedIncidentRoute(t, db, 8)
	a := new(Assistant)
	ctx := context.Background()
	chat := func(q string) AssistantReply {
		t.Helper()
		r, e := a.Chat(ctx, 1, 7, []AssistantMessage{{"user", q}}, "", "ru", AssistantScreen{})
		if e != nil {
			t.Fatal(e)
		}
		return r
	}
	for _, tc := range []struct{ q, last string }{
		{"Пользователи жалуются: время от времени обрывается связь. Разберись, пожалуйста.", "summarize_disconnects"},
		{"Найди причину обрывов у клиентов и исправь.", "repair_measured_route"},
		{"У клиентов обрывается соединение. Не меняй настройки, даже если можно исправить.", "summarize_disconnects"},
		{"Как мне исправить обрывы у клиентов?", "summarize_disconnects"},
		{"Исправь обрывы у клиентов, но пока оставь настройки как есть.", "summarize_disconnects"},
	} {
		t.Run(tc.q, func(t *testing.T) {
			r := chat(tc.q)
			if r.Plan == nil || len(r.Plan.Steps) != 3 || len(r.Plan.Results) != 0 {
				t.Fatalf("expected two own placements and a conclusion: %+v", r)
			}
			for _, p := range r.Plan.Steps[:2] {
				if p.Tool != "inspect_connection_path" || p.InboundID != f.inbound.Id || p.ClientID != f.client.Id || p.NodeID != f.old.Id && p.NodeID != f.new.Id {
					t.Fatalf("scope %+v", p)
				}
			}
			last := r.Plan.Steps[2]
			if last.Tool != tc.last {
				t.Fatalf("got %s, expected %s", last.Tool, tc.last)
			}
			if tc.last == "repair_measured_route" && (len(last.incidentRemedies) != 1 || last.incidentRemedies[0].BundleID != f.bundle.Id) {
				t.Fatal(last)
			}
		})
	}
	foreign := chat(fmt.Sprintf("Исправь обрывы у клиентов подключения #%d", other.inbound.Id))
	if foreign.Plan != nil || !strings.Contains(foreign.Text, "не найдено") {
		t.Fatal(foreign)
	}
	var actual model.BundleHost
	if err := db.First(&actual, f.row.Id).Error; err != nil || actual.HostId != f.oldHost.Id {
		t.Fatal(actual, err)
	}
}

func TestAssistantIncidentDisabledAndMissingPlacement(t *testing.T) {
	db, f := setupIncident(t)
	ctx := context.Background()
	if e := db.Model(&f.old).Update("enable", false).Error; e != nil {
		t.Fatal(e)
	}
	s := AssistantStep{Tool: "inspect_connection_path", NodeID: f.old.Id, InboundID: f.inbound.Id, ClientID: f.client.Id, measurementLang: "ru"}
	run := func(exp string) {
		t.Helper()
		r, e := executeIncidentStep(ctx, 7, s, nil)
		if e != nil || r.observation == nil || !strings.Contains(strings.ToLower(r.Detail), exp) || r.observation.httpsSent != 0 || r.observation.udp.Sent != 0 {
			t.Fatal(r, e)
		}
		sum, e := executeIncidentStep(ctx, 7, AssistantStep{Tool: "summarize_disconnects", measurementLang: "ru"}, []AssistantResult{r})
		if e != nil || !strings.Contains(strings.ToLower(sum.Detail), exp) {
			t.Errorf("final conclusion discarded observed issue %q: %s (%v)", exp, sum.Detail, e)
		}
	}
	run("отключена")
	if e := db.Where("inbound_id=?", f.inbound.Id).Delete(&model.InboundNodeMapping{}).Error; e != nil {
		t.Fatal(e)
	}
	s.NodeID = 0
	run("нет назначенной ноды")
}

func TestAssistantIncidentRemedyDatabaseState(t *testing.T) {
	db, f := setupIncident(t)
	ctx := context.Background()
	steps := []AssistantStep{{InboundID: f.inbound.Id, ClientID: f.client.Id, NodeID: f.old.Id}, {InboundID: f.inbound.Id, ClientID: f.client.Id, NodeID: f.new.Id}}
	opts, e := findIncidentRemedies(ctx, 7, steps)
	v := incidentRemedy{BundleID: f.bundle.Id, RowID: f.row.Id, OldHost: f.oldHost.Id, NewHost: f.newHost.Id, OldNode: f.old.Id, NewNode: f.new.Id, InboundID: f.inbound.Id, ClientID: f.client.Id, oldEndpoint: udpRegistrationFingerprint(f.old.Address), newEndpoint: udpRegistrationFingerprint(f.new.Address)}
	if e != nil || len(opts) != 1 || opts[0] != v {
		t.Fatal(opts, e)
	}
	if opts, e := findIncidentRemedies(ctx, 8, steps); e != nil || len(opts) != 0 {
		t.Fatal(opts, e)
	}
	if opts, e := findIncidentRemedies(ctx, 7, steps[:1]); e != nil || len(opts) != 0 {
		t.Fatal(opts, e)
	}
	for _, tc := range []struct {
		name            string
		model           any
		fields, restore map[string]any
	}{
		{"hidden", &f.row, map[string]any{"hidden": true}, map[string]any{"hidden": false}},
		{"customized", &f.oldHost, map[string]any{"customized": true}, map[string]any{"customized": false}},
		{"manual host override", &f.newHost, map[string]any{"subscription_security": "tls", "subscription_sni": "private.example"}, map[string]any{"subscription_security": "", "subscription_sni": ""}},
		{"automatic bundle", &f.bundle, map[string]any{"follow_placements": true}, map[string]any{"follow_placements": false}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if e := db.Model(tc.model).Updates(tc.fields).Error; e != nil {
				t.Fatal(e)
			}
			t.Cleanup(func() {
				if e := db.Model(tc.model).Updates(tc.restore).Error; e != nil {
					t.Fatal(e)
				}
			})
			if opts, e := findIncidentRemedies(ctx, 7, steps); e != nil || len(opts) > 0 {
				t.Fatal(opts, e)
			}
		})
	}
	t.Run("same advertised HTTPS endpoint", func(t *testing.T) {
		if e := db.Model(&f.new).Update("address", "http://"+f.oldHost.Address+":2").Error; e != nil {
			t.Fatal(e)
		}
		if e := db.Model(&f.newHost).Update("address", f.oldHost.Address).Error; e != nil {
			t.Fatal(e)
		}
		if opts, e := findIncidentRemedies(ctx, 7, steps); e != nil || len(opts) != 0 {
			t.Fatal(opts, e)
		}
	})
}

func TestAssistantIncidentCASThenRollback(t *testing.T) {
	db, f := setupIncident(t)
	ctx := context.Background()
	steps := []AssistantStep{{InboundID: f.inbound.Id, ClientID: f.client.Id, NodeID: f.old.Id}, {InboundID: f.inbound.Id, ClientID: f.client.Id, NodeID: f.new.Id}}
	opts, e := findIncidentRemedies(ctx, 7, steps)
	if e != nil || len(opts) != 1 {
		t.Fatal(opts, e)
	}
	repair := AssistantStep{Tool: "repair_measured_route", incidentRemedies: opts, measurementLang: "ru"}
	old, next := fixtureIncidentObservations()
	old.inbound, next.inbound = f.inbound.Id, f.inbound.Id
	old.client, next.client = f.client.Id, f.client.Id
	old.node, next.node = f.old.Id, f.new.Id
	prior := []AssistantResult{{observation: old}, {observation: next}}
	assertRow := func(expected int) {
		t.Helper()
		var row model.BundleHost
		if e := db.First(&row, f.row.Id).Error; e != nil || row.HostId != expected {
			t.Fatal(row, e)
		}
	}
	// Even if the worker ID and published address still match, a different
	// registered UDP/API endpoint invalidates observations made before the edit.
	oldEndpoint := f.new.Address
	if err := db.Model(&f.new).Update("address", "http://"+f.newHost.Address+":4").Error; err != nil {
		t.Fatal(err)
	}
	if r, err := executeIncidentStep(ctx, 7, repair, prior); err == nil || !strings.Contains(err.Error(), "changed") {
		t.Fatal("stale worker endpoint accepted", r, err)
	}
	assertRow(f.oldHost.Id)
	if err := db.Model(&f.new).Update("address", oldEndpoint).Error; err != nil {
		t.Fatal(err)
	}
	// An administrator independently selected the new row after the old preview.
	if e := db.Model(&f.row).Update("host_id", f.newHost.Id).Error; e != nil {
		t.Fatal(e)
	}
	if r, e := executeIncidentStep(ctx, 7, repair, prior); e == nil {
		t.Fatal("stale CAS accepted", r)
	}
	assertRow(f.newHost.Id)
	if e := db.Model(&f.row).Update("host_id", f.oldHost.Id).Error; e != nil {
		t.Fatal(e)
	}
	// No usable worker pairing or client credential exists. The required repeat
	// cannot confirm the reserve and must leave the published row as it was.
	r, e := executeIncidentStep(ctx, 7, repair, prior)
	if e == nil || !strings.Contains(strings.ToLower(e.Error()), "отменено") {
		t.Fatal(r, e)
	}
	assertRow(f.oldHost.Id)
	old.at = time.Now().Add(-6 * time.Minute)
	r, e = executeIncidentStep(ctx, 7, repair, prior)
	if e != nil || r.ID != 0 || strings.Contains(r.Detail, "сменил") {
		t.Fatal(r, e)
	}
	assertRow(f.oldHost.Id)
}

func fixtureIncidentObservations() (*incidentObservation, *incidentObservation) {
	variationOld, variationNew := 45.0, 2.0
	a := incidentObservation{at: time.Now(), httpsOK: 1, httpsSent: 3, median: 450, udp: NodeUDPMeasurement{Status: "complete", Sent: 8, Received: 7, Unanswered: 1, MeanRTTVariationMs: &variationOld}}
	b := incidentObservation{at: time.Now(), httpsOK: 3, httpsSent: 3, median: 60, udp: NodeUDPMeasurement{Status: "complete", Sent: 8, Received: 8, MeanRTTVariationMs: &variationNew}}
	return &a, &b
}

func TestAssistantIncidentEvidenceScoring(t *testing.T) {
	for _, tc := range []struct {
		name   string
		mutate func(*incidentObservation, *incidentObservation)
		ok     bool
	}{
		{"improves both", func(a, b *incidentObservation) {}, true},
		{"unconfirmed loss through NAT", func(a, b *incidentObservation) {
			a.udp.Status = "no_response"
			a.udp.Unanswered = 8
			a.udp.Received = 0
		}, false},
		{"alternate UDP management failed", func(a, b *incidentObservation) { b.udp.Status = "control_error" }, false},
		{"alternate assessed with a partial HTTPS series", func(a, b *incidentObservation) { b.httpsSent = 2; b.httpsOK = 2 }, false},
		{"UDP variation unavailable", func(a, b *incidentObservation) { b.udp.MeanRTTVariationMs = nil }, false},
		{"insufficient time difference", func(a, b *incidentObservation) { a.httpsOK = 3; a.median = 149; b.median = 60 }, false},
		{"larger RTT but similar HTTPS ratio", func(a, b *incidentObservation) { a.httpsOK = 3; a.median = 450; b.median = 340 }, false},
		{"both stable even with slow HTTPS", func(a, b *incidentObservation) { a.udp = b.udp }, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			a, b := fixtureIncidentObservations()
			tc.mutate(a, b)
			if got := incidentImproves(a, b); got != tc.ok {
				t.Fatal(got)
			}
		})
	}
}

func TestAssistantIncidentWorkerClarification(t *testing.T) {
	db, _ := setupIncident(t)
	var chosen model.Node
	for i := 0; i < 8; i++ {
		chosen = model.Node{Name: fmt.Sprintf("Scope worker %d", i), Address: fmt.Sprintf("http://127.1.1.%d:1", i+1), Enable: true}
		if e := db.Create(&chosen).Error; e != nil {
			t.Fatal(e)
		}
	}
	a := Assistant{}
	chat := func(q, id string) AssistantReply {
		t.Helper()
		r, e := a.Chat(context.Background(), 1, 7, []AssistantMessage{{"user", q}}, "", "ru", AssistantScreen{QuestionID: id})
		if e != nil {
			t.Fatal(e)
		}
		return r
	}
	q := chat("Проверь потери пакетов на нодах", "")
	if q.Question == nil || q.Question.Field != "incidentScope" {
		t.Fatal(q)
	}
	r := chat(chosen.Name, q.Question.ID)
	if r.Question != nil || r.Plan == nil || len(r.Plan.Steps) != 1 || r.Plan.Steps[0].NodeID != chosen.Id {
		t.Fatal("worker selection was not applied", r)
	}
}

func TestAssistantActiveTransferSymptom(t *testing.T) {
	for _, tc := range []struct {
		goal   string
		active bool
	}{
		{"Клиенты жалуются на обрывы прямо во время передачи данных. Разберись и исправь", true},
		{"У клиента зависает соединение при скачивании файла", true},
		{"Файлы не докачиваются", true},
		{"Connections drop during a file transfer", true},
		{"Клиента отключает после простоя", false},
	} {
		if incidentTransfer.MatchString(tc.goal) != tc.active || (tc.active && !incidentSymptom.MatchString(tc.goal)) {
			t.Errorf("unexpected transfer classification for %q", tc.goal)
		}
	}
}
