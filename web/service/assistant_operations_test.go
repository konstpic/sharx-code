package service

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/konstpic/sharx-code/v2/database/model"
	"github.com/konstpic/sharx-code/v2/database/testdb"
)

func TestAssistantWorkerOperationsRequireModeAtPlanAndExecution(t *testing.T) {
	testdb.New(t)
	if err := (&SettingService{}).SetMultiNodeMode(false); err != nil {
		t.Fatal(err)
	}
	for _, step := range []AssistantStep{
		{Tool: "manage_node_core", NodeID: 8, Core: "telemt", Action: "stop"},
		{Tool: "assign_profile_node", ProfileID: 1, NodeID: 8},
		{Tool: "check_node", NodeID: 8},
		{Tool: "create_pool", InboundID: 1, BalancerID: 1},
		{Tool: "apply_balancer", BalancerID: 1},
		{Tool: "check_balancer", BalancerID: 1},
		{Tool: "verify_proxy", InboundID: 1, ClientID: 1, NodeID: 8},
	} {
		if err := validateAssistantPlan(1, assistantInventory{}, []AssistantStep{step}); !errors.Is(err, errAssistantNodeMode) {
			t.Errorf("%s plan: %v", step.Tool, err)
		}
		if _, _, err := assistantExecute(context.Background(), 1, step); !errors.Is(err, errAssistantNodeMode) {
			t.Errorf("%s run: %v", step.Tool, err)
		}
	}
}

func TestAssistantNodeCoreVerifiesRunningFlag(t *testing.T) {
	db := testdb.New(t)
	if err := (&SettingService{}).SetMultiNodeMode(true); err != nil {
		t.Fatal(err)
	}
	for _, core := range []string{"xray", "telemt", "amneziawg"} {
		var wantRunning atomic.Bool
		var commands atomic.Int32
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			switch {
			case r.Method == "POST":
				commands.Add(1)
				if r.URL.Path != "/api/v1/stop-"+core {
					t.Errorf("%s: wrong native operation %s", core, r.URL.Path)
				}
				w.Write([]byte("{}"))
			case r.URL.Path == "/api/v1/status":
				json.NewEncoder(w).Encode(map[string]bool{assistantWorkerCores[core].status: wantRunning.Load()})
			default:
				http.NotFound(w, r)
			}
		}))
		t.Cleanup(srv.Close)
		n := seedNode(t, db, "native-"+core, srv.URL)
		step := AssistantStep{Tool: "manage_node_core", NodeID: n.Id, Core: core, Action: "stop"}
		if err := validateAssistantPlan(1, assistantInventory{Multi: true}, []AssistantStep{step}); err != nil {
			t.Fatal(err)
		}
		if _, detail, err := assistantExecute(context.Background(), 1, step); err != nil || !strings.Contains(detail, "false") {
			t.Fatalf("%s verified stop: %q, %v", core, detail, err)
		}
		wantRunning.Store(true)
		if _, _, err := assistantExecute(context.Background(), 1, step); err == nil {
			t.Errorf("%s reported a successful stop for a running core", core)
		}
		if n := commands.Load(); n != 2 {
			t.Errorf("%s sent %d commands", core, n)
		}
	}
}

func TestAssistantOwnedGroupsAndProfiles(t *testing.T) {
	db := testdb.New(t)
	ctx := context.Background()
	c := seedClient(t, db, "maria")
	g := &model.ClientGroup{Name: "Office"}
	if err := (&ClientGroupService{}).AddGroup(1, g); err != nil {
		t.Fatal(err)
	}
	groupStep := AssistantStep{Tool: "assign_group", ClientID: c.Id, GroupID: g.Id}
	if _, _, err := assistantExecute(ctx, 2, groupStep); err == nil {
		t.Fatal("Assigned someone else's client")
	}
	if _, _, err := assistantExecute(ctx, 1, groupStep); err != nil {
		t.Fatal(err)
	}
	data, err := assistantInspect(1, "clients", c.Id)
	if err != nil || *data.(map[string]any)["groupId"].(*int) != g.Id {
		t.Fatalf("Client group: %#v %v", data, err)
	}

	svc := XrayCoreConfigProfileService{}
	p, err := svc.AddProfile(&model.XrayCoreConfigProfile{UserId: 1, Name: "Origin", ConfigJson: `{"log":{"loglevel":"debug"}}`})
	if err != nil {
		t.Fatal(err)
	}
	copyStep := AssistantStep{Tool: "clone_profile", ProfileID: p.Id, Name: "Copy"}
	if _, _, err = assistantExecute(ctx, 2, copyStep); err == nil {
		t.Fatal("Copied another owner's profile")
	}
	id, detail, err := assistantExecute(ctx, 1, copyStep)
	if err != nil || id == p.Id || detail != "Copy" {
		t.Fatal(id, detail, err)
	}
	got, err := svc.GetProfile(id)
	if err != nil || got.ConfigHash != p.ConfigHash || got.IsDefault || len(got.NodeIds) != 0 {
		t.Fatal("Wrong profile copy", err)
	}

	a := seedNode(t, db, "a", "http://127.0.0.1:31001")
	b := seedNode(t, db, "b", "http://127.0.0.1:31002")
	if err = svc.AssignProfileToNodes(p.Id, []int{a.Id}); err != nil {
		t.Fatal(err)
	}
	if err = svc.AssignProfileToNodes(id, []int{b.Id}); err != nil {
		t.Fatal(err)
	}
	if err = svc.AddNodesToProfile(p.Id, []int{b.Id, b.Id}); err != nil {
		t.Fatal(err)
	}
	nodes, err := svc.GetNodesForProfile(p.Id)
	slices.Sort(nodes)
	if err != nil || !slices.Equal(nodes, []int{a.Id, b.Id}) {
		t.Fatal("Lost an existing profile assignment", nodes, err)
	}
	if nodes, err = svc.GetNodesForProfile(id); err != nil || len(nodes) != 0 {
		t.Fatal("Node remains bound to old profile", nodes, err)
	}
	if err = svc.AssignProfileToNodes(p.Id, []int{424242}); err == nil {
		t.Fatal("Missing target should fail")
	}
	nodes, err = svc.GetNodesForProfile(p.Id)
	if err != nil || len(nodes) != 2 {
		t.Fatal("Failed replacement lost existing assignments", nodes, err)
	}
}

func TestAssistantSpacedClientNameUsesNativeCardAndUsername(t *testing.T) {
	db := testdb.New(t)
	ctx := context.Background()
	// In worker mode an inbound without a node has no local core to restart.
	if err := (&SettingService{}).SetMultiNodeMode(true); err != nil {
		t.Fatal(err)
	}
	ib := seedInbound(t, db, 44880, model.Shadowsocks)
	step := AssistantStep{Tool: "create_client", Name: "Andrew Agent", InboundID: ib.Id}
	if err := validateAssistantPlan(1, assistantInventory{Multi: true}, []AssistantStep{step}); err != nil {
		t.Fatal(err)
	}
	id, _, err := assistantExecute(ctx, 1, step)
	if err != nil {
		t.Fatal(err)
	}
	c, err := (&ClientService{}).GetClient(id)
	if err != nil || c.Name != "andrew_agent" || c.Comment != "Andrew Agent" || !slices.Contains(c.InboundIds, ib.Id) {
		t.Fatalf("incorrect native card or assignment for #%d: %v", id, err)
	}
	if err := (&SettingService{}).setBool("subEnable", true); err != nil {
		t.Fatal(err)
	}
	link := AssistantStep{Tool: "show_subscription", ClientID: id}
	if got, detail, err := assistantExecute(ctx, 1, link); got != id || err != nil || detail != "" {
		t.Fatal("The subscription action must return only the native client identifier")
	}
	if _, _, err := assistantExecute(ctx, 2, link); err == nil {
		t.Fatal("A subscription must belong to the requesting administrator")
	}
	request := assistantConversation{goal: "Дай ссылку подписки для клиента Andrew Agent"}
	reply, handled, err := directAssistantSubscription(ctx, 1, request, "ru")
	if err != nil || !handled || reply.SubscriptionClientID != id || strings.Contains(reply.Text, c.SubID) {
		t.Fatal("The direct request should resolve the card and keep its private feed out of the conversation")
	}
	for _, goal := range []string{"Выдай ссылку подписки клиента andrew_agent.", "Покажи ссылку подписки клиента «Andrew Agent».", "Show subscription link for client Andrew Agent!"} {
		got, handled, err := directAssistantSubscription(ctx, 1, assistantConversation{goal: goal}, "ru")
		if !handled || err != nil || got.SubscriptionClientID != id {
			t.Fatalf("Failed to resolve a punctuated subscription request: %q", goal)
		}
	}
	reply, _, err = directAssistantSubscription(ctx, 2, request, "ru")
	if err != nil || reply.SubscriptionClientID != 0 {
		t.Fatal("A different administrator must not receive this subscription")
	}
}
