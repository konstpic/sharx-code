package service

import (
	"context"
	"encoding/json"
	"testing"

	"github.com/konstpic/sharx-code/v2/database/model"
	"github.com/konstpic/sharx-code/v2/database/testdb"
)

func TestAssistantCoreParameterPreservesDisabledInboundAndPrivateSettings(t *testing.T) {
	db := testdb.New(t)
	ctx := context.Background()
	for i, tc := range []struct {
		protocol                 model.Protocol
		field, key, before, next string
	}{{model.Telemt, "server.max_connections", "maxConnections", "7000", "7201"}, {model.AmneziaWG, "mtu", "mtu", "1420", "1356"}} {
		ib := model.Inbound{UserId: 1, Tag: tc.key, Enable: false, Port: 44080 + i, Protocol: tc.protocol, Settings: `{"private":"fixture","` + tc.key + `":` + tc.before + `}`}
		if err := db.Create(&ib).Error; err != nil {
			t.Fatal(err)
		}
		if err := db.Model(&ib).Update("enable", false).Error; err != nil {
			t.Fatal(err)
		}
		s := AssistantStep{Tool: "set_core_parameter", InboundID: ib.Id, Setting: tc.field, Value: tc.next}
		if err := assistantCoreFieldPreview(ctx, 2, &s); err == nil {
			t.Fatal("cross owner accepted")
		}
		if err := assistantCoreFieldPreview(ctx, 1, &s); err != nil || s.Before != tc.before {
			t.Fatal(s.Before, err)
		}
		if _, _, err := setAssistantCoreField(ctx, 1, s); err != nil {
			t.Fatal(err)
		}
		if _, _, err := setAssistantCoreField(ctx, 1, s); err == nil {
			t.Fatal("stale draft applied")
		}
		if err := db.First(&ib, ib.Id).Error; err != nil {
			t.Fatal(err)
		}
		var stored map[string]json.RawMessage
		if err := json.Unmarshal([]byte(ib.Settings), &stored); err != nil {
			t.Fatal(err)
		}
		if ib.Enable || string(stored[tc.key]) != tc.next || string(stored["private"]) != `"fixture"` {
			t.Fatal("core edit corrupted state")
		}
	}
}
