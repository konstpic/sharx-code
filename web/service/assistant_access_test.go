package service

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/konstpic/sharx-code/v2/database/model"
	"github.com/konstpic/sharx-code/v2/database/testdb"
)

func TestAssistantClientLifecycleAndBundleHostPatch(t *testing.T) {
	db := testdb.New(t)
	ctx := context.Background()
	prefs := SettingService{}
	if err := prefs.SetBundlesEnabled(true); err != nil {
		t.Fatal(err)
	}
	if err := prefs.SetMultiNodeMode(true); err != nil {
		t.Fatal(err)
	}
	client := seedClient(t, db, "max")
	a := seedInbound(t, db, 47822, model.VLESS)
	b := seedInbound(t, db, 47823, model.VLESS)
	ha := seedHost(t, db, "first", "a.example", a.Id)
	hb := seedHost(t, db, "second", "b.example", b.Id)
	bundles := BundleService{}
	pkg, err := bundles.Create(1, &model.Bundle{Name: "original", Description: "unchanged", Enable: true}, []BundleHostRef{{HostId: ha.Id, Hidden: true}})
	if err != nil {
		t.Fatal(err)
	}
	if _, err = bundles.AddClients(pkg.Id, []int{client.Id}); err != nil {
		t.Fatal(err)
	}
	orig := mappingRows(t, db, client.Id)[0]
	run := func(s AssistantStep) {
		t.Helper()
		if err := validateAssistantPlan(1, assistantInventory{Multi: true, Bundles: true}, []AssistantStep{s}); err != nil {
			t.Fatal(err)
		}
		if _, _, err := assistantExecute(ctx, 1, s); err != nil {
			t.Fatal(err)
		}
	}
	add := AssistantStep{Tool: "add_bundle_host", BundleID: pkg.Id, HostID: hb.Id}
	run(add)
	run(add)
	run(AssistantStep{Tool: "rename_bundle", Name: "new", BundleID: pkg.Id})
	verified, err := bundles.Get(pkg.Id)
	if err != nil || verified.Name != "new" || verified.Description != "unchanged" || len(verified.Hosts) != 2 || !verified.Hosts[0].Hidden || verified.Hosts[0].HostId != ha.Id || verified.Hosts[1].HostId != hb.Id {
		t.Fatal("Unrelated bundle fields or host ordering changed", err)
	}
	if rows := mappingRows(t, db, client.Id); len(rows) != 2 || rows[0].Id != orig.Id || rows[1].InboundId != b.Id {
		t.Fatal(rows)
	}
	remove := AssistantStep{Tool: "remove_bundle_host", BundleID: pkg.Id, HostID: hb.Id}
	if _, _, err := assistantExecute(ctx, 2, remove); err == nil {
		t.Fatal("Foreign bundle modified")
	}
	run(remove)
	run(remove)
	if rows := mappingRows(t, db, client.Id); len(rows) != 1 || rows[0].Id != orig.Id {
		t.Fatal("Access wasn't recomputed", rows)
	}
	toggle := AssistantStep{Tool: "set_client_enabled", ClientID: client.Id, Value: "false"}
	if _, _, err := assistantExecute(ctx, 2, toggle); err == nil {
		t.Fatal("Foreign client modified")
	}
	run(toggle)
	toggle.Value = "true"
	run(toggle)
	exp := AssistantStep{Tool: "set_client_expiry", ClientID: client.Id, Value: "2000-01-01T04:00:00+04:00"}
	run(exp)
	got, err := (&ClientService{}).GetClient(client.Id)
	if err != nil || got.Status != "expired_time" || got.ExpiryTime != 946684800000 || !got.Enable {
		t.Fatal("Incorrect expiry", err)
	}
	exp.Value = "none"
	run(exp)
	got, err = (&ClientService{}).GetClient(client.Id)
	if err != nil || got.Status != "active" || got.ExpiryTime != 0 || got.UUID != client.UUID || !slices.Equal(got.InboundIds, []int{a.Id}) {
		t.Fatal("Lost other client properties", err)
	}
	if err := prefs.SetBundlesEnabled(false); err != nil {
		t.Fatal(err)
	}
	if _, _, err := assistantExecute(ctx, 1, add); err == nil {
		t.Fatal("Bundle mode switched off after preview")
	}
}

func TestAssistantExpiryDoesNotReportFailedWorkerApplyAsSuccess(t *testing.T) {
	db := testdb.New(t)
	if err := (&SettingService{}).SetMultiNodeMode(true); err != nil {
		t.Fatal(err)
	}
	var posts atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == "POST" {
			posts.Add(1)
		}
		http.Error(w, "internal-diagnostic-do-not-display", http.StatusServiceUnavailable)
	}))
	defer server.Close()
	n := seedNode(t, db, "test", server.URL)
	in := seedInbound(t, db, 47846, model.VLESS)
	if err := db.Create(&model.InboundNodeMapping{NodeId: n.Id, InboundId: in.Id}).Error; err != nil {
		t.Fatal(err)
	}
	c := seedClient(t, db, "worker-user")
	if err := db.Create(&model.ClientInboundMapping{ClientId: c.Id, InboundId: in.Id}).Error; err != nil {
		t.Fatal(err)
	}
	s := AssistantStep{Tool: "set_client_enabled", ClientID: c.Id, Value: "false"}
	for range 2 {
		id, _, err := assistantExecute(context.Background(), 1, s)
		if id != c.Id || err == nil || !strings.Contains(err.Error(), fmt.Sprintf("node #%d", n.Id)) || strings.Contains(err.Error(), "internal-diagnostic") {
			t.Fatalf("Expected committed edit, failed apply: %d %v", id, err)
		}
	}
	if posts.Load() < 2 {
		t.Fatal("Retry didn't contact worker")
	}
}

func TestAssistantExplicitClientExpiry(t *testing.T) {
	for _, value := range []string{"", "tomorrow", "0", "2030-01-01", "1960-01-01T00:00:00Z", "2030-01-01T00:00:00.123456Z"} {
		if _, err := clientAccessValue(AssistantStep{Tool: "set_client_expiry", Value: value}); err == nil {
			t.Errorf("Accepted %q", value)
		}
	}
}

func TestAssistantTelemtExpiryAppliesOnlySidecars(t *testing.T) {
	db := testdb.New(t)
	if err := (&SettingService{}).SetMultiNodeMode(true); err != nil {
		t.Fatal(err)
	}
	payloads := make(chan string, 2)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == "POST" {
			if r.URL.Path != "/api/v1/apply-sidecars" {
				t.Errorf("Unexpected core operation: %s", r.URL.Path)
			}
			var data struct{ Telemt []TelemtNodePayload }
			if err := json.NewDecoder(r.Body).Decode(&data); err != nil || len(data.Telemt) != 1 {
				t.Errorf("Invalid Telemt payload: %v", err)
				http.Error(w, "bad request", 400)
				return
			}
			payloads <- data.Telemt[0].Toml
		}
		w.Write([]byte("{}"))
	}))
	defer server.Close()
	n := seedNode(t, db, "test", server.URL)
	in := seedInbound(t, db, 47847, model.Telemt)
	if err := db.Create(&model.InboundNodeMapping{NodeId: n.Id, InboundId: in.Id}).Error; err != nil {
		t.Fatal(err)
	}
	c := seedClient(t, db, "demo")
	if err := db.Create(&model.ClientInboundMapping{ClientId: c.Id, InboundId: in.Id, TelemtSecret: strings.Repeat("a", 32)}).Error; err != nil {
		t.Fatal(err)
	}
	for _, value := range []string{"2099-12-01T10:27:00Z", "none"} {
		s := AssistantStep{Tool: "set_client_expiry", ClientID: c.Id, Value: value}
		if _, _, err := assistantExecute(context.Background(), 1, s); err != nil {
			t.Fatal(err)
		}
		select {
		case toml := <-payloads:
			if has := strings.Contains(toml, "[access.user_expirations]"); has != (value != "none") || has && !strings.Contains(toml, value) {
				t.Fatalf("Worker expiration does not match %s", value)
			}
		default:
			t.Fatal("Missing worker apply")
		}
	}
}
