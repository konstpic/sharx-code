package service

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	"github.com/konstpic/sharx-code/v2/database/model"
	"github.com/konstpic/sharx-code/v2/database/testdb"
)

func TestAssistantClientStatisticsAndLimitScope(t *testing.T) {
	db := testdb.New(t)
	c := model.ClientEntity{UserId: 1, Name: "stats", Up: 12, Down: 34, AllTime: 87, Enable: true, Password: "private-example"}
	other := model.ClientEntity{UserId: 2, Name: "other", Up: 500}
	for _, record := range []*model.ClientEntity{&c, &other} {
		if err := db.Create(record).Error; err != nil {
			t.Fatal(err)
		}
	}
	ctx := context.Background()
	for _, tool := range []string{"set_client_hwid_limit", "set_client_ip_limit"} {
		s := AssistantStep{Tool: tool, ClientID: c.Id, Value: "3"}
		if err := validateAssistantPlan(1, assistantInventory{}, []AssistantStep{s}); err != nil {
			t.Fatal(err)
		}
		if id, _, err := assistantExecute(ctx, 1, s); err != nil || id != c.Id {
			t.Fatalf("%s: %d %v", tool, id, err)
		}
		if _, _, err := assistantExecute(ctx, 2, s); err == nil {
			t.Fatal("cross-owner limit changed")
		}
	}
	result, err := assistantClientStats(ctx, 1, "en")
	if err != nil || !strings.Contains(result.Text, "Clients · 1") || !strings.Contains(result.Text, "HWID limit enabled · 1") || !strings.Contains(result.Text, "12 bytes uploaded, 34 bytes downloaded") {
		t.Fatalf("stats result %+v %v", result, err)
	}
	evidence, err := assistantInspect(1, "clients", c.Id)
	if err != nil {
		t.Fatal(err)
	}
	b, err := json.Marshal(evidence)
	if err != nil || strings.Contains(string(b), "private-example") || !strings.Contains(string(b), `"maxHwid":3`) {
		t.Fatal("unexpected client evidence")
	}
	_, _, err = assistantExecute(ctx, 1, AssistantStep{Tool: "set_client_hwid_limit", ClientID: c.Id, Value: "off"})
	if err != nil {
		t.Fatal(err)
	}
	for _, value := range []string{"0", "-1", "bad", "2.1"} {
		if _, err := assistantClientLimit(value); err == nil {
			t.Fatal(value)
		}
	}
}
