package service

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/konstpic/sharx-code/v2/database/model"
	"github.com/konstpic/sharx-code/v2/database/testdb"
)

func TestAssistantApprovalOwnershipAndReplay(t *testing.T) {
	db := testdb.New(t)
	const owner = 1
	ib := model.Inbound{UserId: owner, Remark: "demo", Port: 44883, Listen: "127.0.0.1", Protocol: model.VLESS, Settings: `{"clients":[],"privateKey":"never-send-this"}`}
	if err := db.Create(&ib).Error; err != nil {
		t.Fatal(err)
	}
	if err := (&SettingService{}).SetBundlesEnabled(true); err != nil {
		t.Fatal(err)
	}
	proposal := assistantDecision{Kind: "plan", Steps: []AssistantStep{
		{Tool: "create_host", Name: "Demo host", InboundID: ib.Id, Address: "host.example"},
		{Tool: "create_bundle", Name: "Demo bundle", HostIDs: []int{0}},
	}}
	var calls atomic.Int32
	provider := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		var data struct{ Messages []AssistantMessage }
		if err := json.NewDecoder(r.Body).Decode(&data); err != nil {
			t.Error(err)
		}
		for _, m := range data.Messages {
			if strings.Contains(m.Content, "never-send-this") {
				t.Error("Panel secret sent to model")
			}
		}
		raw, _ := json.Marshal(proposal)
		json.NewEncoder(w).Encode(map[string]any{"choices": []any{map[string]any{"message": AssistantMessage{"assistant", string(raw)}}}})
	}))
	defer provider.Close()
	t.Setenv("SHARX_ASSISTANT_BASE_URL", provider.URL)
	t.Setenv("SHARX_ASSISTANT_MODEL", "test")
	a := &Assistant{}
	chat := func() (AssistantReply, error) {
		return a.Chat(context.Background(), 9, owner, []AssistantMessage{{"user", "create host and bundle"}}, "", "en")
	}
	if _, err := chat(); err == nil || calls.Load() != 0 {
		t.Fatal("disabled feature called provider")
	}
	if err := a.Enable(true); err != nil {
		t.Fatal(err)
	}
	r, err := chat()
	if err != nil {
		t.Fatal(err)
	}
	p := r.Plan
	if p == nil {
		t.Fatal("missing proposal")
	}
	var count int64
	db.Model(&model.Host{}).Where("name = ?", "Demo host").Count(&count)
	if count != 0 {
		t.Fatal("planning applied changes")
	}
	if _, _, err = a.Step(context.Background(), 8, p.ID, 0); err == nil {
		t.Fatal("another user ran the plan")
	}
	if _, _, err = a.Step(context.Background(), 9, p.ID, 1); err == nil {
		t.Fatal("out-of-order step ran")
	}
	first, executed, err := a.Step(context.Background(), 9, p.ID, 0)
	if !executed || err != nil || first.Error || first.ID <= 0 {
		t.Fatal(first, err)
	}
	again, executed, err := a.Step(context.Background(), 9, p.ID, 0)
	if executed || err != nil || again != first {
		t.Fatal("replay", again, err)
	}
	db.Model(&model.Host{}).Where("name = ?", "Demo host").Count(&count)
	if count != 1 {
		t.Fatal("duplicate host")
	}
	b, _, err := a.Step(context.Background(), 9, p.ID, 1)
	if err != nil || b.Error {
		t.Fatal(b, err)
	}
	bundle, err := (&BundleService{}).Get(b.ID)
	if err != nil || len(bundle.Hosts) != 1 || bundle.Hosts[0].HostId != first.ID {
		t.Fatal("broken host reference", err)
	}
	if err = a.Enable(false); err != nil {
		t.Fatal(err)
	}
	if _, _, err = a.Step(context.Background(), 9, p.ID, 0); err == nil {
		t.Fatal("disabled plan remained usable")
	}
	if err = a.Enable(true); err != nil {
		t.Fatal(err)
	}
	if _, _, err = a.Step(context.Background(), 9, p.ID, 0); err == nil {
		t.Fatal("old plan revived")
	}
}

func TestAssistantRejectsInventedToolsAndObjects(t *testing.T) {
	testdb.New(t)
	for _, s := range []AssistantStep{
		{Tool: "shell", Name: "test"},
		{Tool: "check_node", NodeID: 98765},
		{Tool: "check_balancer", BalancerID: 0},
		{Tool: "create_inbound", Name: "test", Protocol: "vless", Port: 443, Address: "foreign.example"},
		{Tool: "create_host", Name: "test", Address: "http://user:pass@bad.example"},
		{Tool: "verify_proxy", InboundID: 0, ClientID: 0},
	} {
		if err := validateAssistantPlan(1, assistantInventory{}, []AssistantStep{s}); err == nil {
			t.Fatalf("invalid step accepted: %s", s.Tool)
		}
	}
}

func TestAssistantEvidenceUsesFilteredRecords(t *testing.T) {
	db := testdb.New(t)
	record := model.Inbound{UserId: 1, Remark: "North Office", Port: 44889, Protocol: model.VLESS, Settings: `{"password":"not-for-model"}`}
	if err := db.Create(&record).Error; err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		owner int
		id    int
		name  string
		count int64
	}{
		{1, 0, "office", 1}, {1, record.Id, "", 1}, {2, record.Id, "", 0}, {1, 98765, "", 0}, {1, 0, "%", 0},
	} {
		got, err := assistantReadPanel(context.Background(), tc.owner, assistantRead{Resource: "inbounds", ID: tc.id, Search: tc.name})
		if err != nil || got.Count != tc.count || int64(len(got.Rows)) != tc.count || got.ID != tc.id || got.Search != tc.name {
			t.Fatalf("evidence: %+v, %v", got, err)
		}
		b, _ := json.Marshal(got)
		if strings.Contains(string(b), "not-for-model") {
			t.Fatal("configuration secret in evidence")
		}
	}
}
func TestAssistantAddsOneRealTrafficCheck(t *testing.T) {
	for _, explicit := range []bool{false, true} {
		steps := []AssistantStep{{Tool: "create_inbound"}, {Tool: "create_client"}}
		if explicit {
			steps = append(steps, AssistantStep{Tool: "verify_proxy"})
		}
		steps = withAssistantChecks(steps)
		if len(steps) != 3 || steps[2].Tool != "verify_proxy" {
			t.Fatalf("steps: %+v", steps)
		}
	}
}

func TestAssistantPreservesExplicitObjectNumber(t *testing.T) {
	for _, phrase := range []string{"Жив ли узел #87412?", "Узел номер 87412 доступен?", "Посмотри ID 87412"} {
		reads, err := assistantReadTargets(phrase, []assistantRead{{Resource: "nodes"}})
		if err != nil || reads[0].ID != 87412 {
			t.Fatalf("%s: %+v %v", phrase, reads, err)
		}
		if _, err := assistantReadTargets(phrase, []assistantRead{{Resource: "nodes", ID: 1}}); err == nil {
			t.Fatalf("accepted substituted object: %s", phrase)
		}
	}
}
