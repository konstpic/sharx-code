package service

import (
	"context"
	"crypto/ecdh"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"

	"github.com/google/uuid"
	"github.com/konstpic/sharx-code/v2/database/model"
	"github.com/konstpic/sharx-code/v2/database/testdb"
)

func TestAssistantRealityUsesNativeKeysAndOnlyPublicProbeParameters(t *testing.T) {
	step := AssistantStep{Tool: "create_inbound", Name: "Vless test", Protocol: "vless", Security: "reality"}
	assistantRealityDefaults(&step)
	if step.Port != 443 || step.ServerName != "www.apple.com" {
		t.Fatal("Missing visible native defaults")
	}
	ib, err := assistantNewInbound(1, step)
	if err != nil {
		t.Fatal(err)
	}
	var stream struct {
		RealitySettings struct {
			PrivateKey, Target    string
			ServerNames, ShortIDs []string
			Settings              struct{ PublicKey string }
		}
	}
	if err := json.Unmarshal([]byte(ib.StreamSettings), &stream); err != nil {
		t.Fatal(err)
	}
	r := stream.RealitySettings
	encoded, err := base64.RawURLEncoding.DecodeString(r.PrivateKey)
	if err != nil {
		t.Fatal("Invalid X25519 key encoding")
	}
	key, err := ecdh.X25519().NewPrivateKey(encoded)
	if err != nil || base64.RawURLEncoding.EncodeToString(key.PublicKey().Bytes()) != r.Settings.PublicKey {
		t.Fatal("Stored client and server keys do not match")
	}
	for _, sid := range r.ShortIDs {
		raw, err := hex.DecodeString(sid)
		if len(raw) != 4 || err != nil {
			t.Fatal("Invalid short ID")
		}
	}
	if len(r.ShortIDs) != 4 || !slices.Equal(r.ServerNames, []string{step.ServerName}) || r.Target != step.ServerName+":443" {
		t.Fatal("Incomplete parameters for native subscription")
	}
	client := &model.ClientEntity{UUID: uuid.NewString()}
	out, err := assistantProbeOutbound(ib, client, "test-worker.example")
	if err != nil {
		t.Fatal(err)
	}
	settings := out["settings"].(map[string]any)
	tr := out["streamSettings"].(map[string]any)["realitySettings"].(map[string]any)
	if tr["password"] != r.Settings.PublicKey || tr["shortId"] != r.ShortIDs[0] || tr["fingerprint"] != "chrome" || tr["serverName"] != step.ServerName || settings["flow"] != "xtls-rprx-vision" || settings["encryption"] != "none" || settings["id"] != client.UUID {
		t.Fatal("Probe does not use this inbound and client")
	}
	wire, _ := json.Marshal(out)
	if strings.Contains(string(wire), r.PrivateKey) {
		t.Fatal("Client configuration includes private key")
	}
	ib.StreamSettings = `{"network":"tcp","security":"reality","realitySettings":{}}`
	if _, err := assistantProbeOutbound(ib, client, "test-worker.example"); err == nil {
		t.Fatal("Missing client parameters must fail")
	}
	if ib, err := assistantNewInbound(1, AssistantStep{Protocol: "vless", Port: 443}); err != nil || !strings.Contains(ib.Settings, vlessEncPrefix) || strings.Contains(ib.StreamSettings, "reality") {
		t.Fatal("Existing VLESS Encryption support changed")
	}
	for _, s := range []AssistantStep{
		{Protocol: "vless", Port: 443, ServerName: "www.apple.com"},
		{Protocol: "shadowsocks", Port: 443, Security: "reality", ServerName: "www.apple.com"},
		{Protocol: "vless", Port: 443, Security: "reality", ServerName: "https://www.apple.com:443/a"},
		{Protocol: "vless", Port: 443, Security: "reality", ServerName: "127.0.0.1"},
		{Protocol: "vless", Port: 65536, Security: "reality", ServerName: "www.apple.com"},
	} {
		if _, err := assistantNewInbound(1, s); err == nil {
			t.Fatal("Unexpected transport accepted")
		}
	}
}

func TestAssistantVLESSExplicitTransportIsPreserved(t *testing.T) {
	steps := []AssistantStep{{Tool: "create_inbound", Protocol: "vless", Security: "reality"}}
	for _, req := range []string{"настрой VLESS XHTTP", "VLESS REALITY через gRPC", "create VLESS over WebSocket", "транспорт: HTTPUpgrade", "configure VLESS REALITY/XHTTP"} {
		if assistantPlanIntent(req, steps, assistantInventory{}) == nil {
			t.Errorf("Silently changed requested transport: %s", req)
		}
	}
	for _, req := range []string{"настрой VLESS REALITY TCP", "VLESS без XHTTP", "клиент ws для VLESS REALITY"} {
		if err := assistantPlanIntent(req, steps, assistantInventory{}); err != nil {
			t.Errorf("Rejected a valid listener request: %s", req)
		}
	}
}

func TestAssistantRealityWorkerAssignmentAndNativeClient(t *testing.T) {
	db := testdb.New(t)
	if err := (&SettingService{}).SetMultiNodeMode(true); err != nil {
		t.Fatal(err)
	}
	worker := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		if r.URL.Path == "/api/v1/apply-config" {
			_, _ = w.Write([]byte(`{"xrayRunning":true,"success":true}`))
			return
		}
		_, _ = w.Write([]byte(`{"xrayRunning":true}`))
	}))
	t.Cleanup(worker.Close)
	n := seedNode(t, db, "Bench Worker", worker.URL)
	step := AssistantStep{Tool: "create_inbound", Protocol: "vless", Security: "reality", Name: "Vless test", NodeID: n.Id}
	assistantRealityDefaults(&step)
	if err := validateAssistantPlan(1, assistantInventory{Multi: true}, []AssistantStep{step}); err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	id, _, err := assistantExecute(ctx, 1, step)
	if err != nil {
		t.Fatal(err)
	}
	ids, err := (&XrayService{}).NodeIDsForInboundIDs([]int{id})
	if err != nil || !slices.Equal(ids, []int{n.Id}) {
		t.Fatal("New inbound was not placed on the selected worker")
	}
	inbounds := InboundService{}
	ib, err := inbounds.GetInbound(id)
	if err != nil || ib.Remark != step.Name {
		t.Fatal("Wrong native inbound name")
	}
	cs, err := inbounds.GetClients(ib)
	if err != nil || len(cs) != 0 {
		t.Fatal("Creating an inbound provisioned an unsolicited client")
	}
	idClient, _, err := assistantExecute(ctx, 1, AssistantStep{Tool: "create_client", Name: "konstpic", InboundID: id})
	if err != nil {
		t.Fatal(err)
	}
	c, err := (&ClientService{}).GetClient(idClient)
	if err != nil || c.Name != "konstpic" || !slices.Equal(c.InboundIds, []int{id}) || uuid.Validate(c.UUID) != nil || c.SubID == "" {
		t.Fatal("Missing client, credential or inbound assignment")
	}
	built, err := inbounds.BuildSettingsFromClientEntities(ib, []*model.ClientEntity{c})
	var cfg struct{ Clients []struct{ ID, Flow string } }
	if err != nil || json.Unmarshal([]byte(built), &cfg) != nil || len(cfg.Clients) != 1 || cfg.Clients[0].ID != c.UUID || cfg.Clients[0].Flow != "xtls-rprx-vision" {
		t.Fatal("Worker did not receive the native client UUID and Vision flow")
	}
	if err := validateAssistantPlan(1, assistantInventory{Multi: true}, []AssistantStep{step}); err == nil {
		t.Fatal("A second inbound on the same TCP port should fail")
	}
}
