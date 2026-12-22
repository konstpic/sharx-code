package service

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/konstpic/sharx-code/v2/database/model"
	"github.com/konstpic/sharx-code/v2/database/testdb"
)

func masqueRow() *model.Inbound {
	return &model.Inbound{UserId: 1, Tag: "masque-test", Protocol: model.Masque, Port: 15443, Settings: `{"address":["10.77.0.1/24"],"mtu":1280}`, StreamSettings: `{"network":"masque","masqueSettings":{"path":"/.well-known/masque/ip/*/*/"},"security":"tls","tlsSettings":{"alpn":["h3"],"certificates":[{"certificateFile":"cert.pem","keyFile":"key.pem"}]}}`, Sniffing: "{}"}
}

func TestMasqueClientsAndTLS(t *testing.T) {
	ib := masqueRow()
	if err := validateInterfaceInbound(ib); err != nil {
		t.Fatal(err)
	}
	svc := InboundService{}
	settings, err := svc.BuildSettingsFromClientEntities(ib, []*model.ClientEntity{
		{Name: "active", Enable: true, Password: "example"},
		{Name: "disabled", Password: "example"},
		{Name: "expired", Enable: true, Status: "expired_time", Password: "example"},
	})
	if err != nil {
		t.Fatal(err)
	}
	ib.Settings = settings
	if err := ApplyPanelInboundTransformsForXray(ib); err != nil {
		t.Fatal(err)
	}
	var result struct {
		Clients []struct{ Email, Pass string }
	}
	if err := json.Unmarshal(BuildInboundXrayConfig(ib, "", "").Settings, &result); err != nil || len(result.Clients) != 1 || result.Clients[0].Email != "active" || result.Clients[0].Pass != "example" {
		t.Fatal("incorrect MASQUE accounts")
	}
	ib = masqueRow()
	ib.StreamSettings = strings.Replace(ib.StreamSettings, "h3", "h2", 1)
	if validateInterfaceInbound(ib) == nil {
		t.Fatal("accepted TCP listener")
	}
	ib = masqueRow()
	ib.Settings = `{"address":["bad"]}`
	if validateInterfaceInbound(ib) == nil {
		t.Fatal("accepted invalid subnet")
	}
}

func TestTunWithoutListener(t *testing.T) {
	ib := &model.Inbound{Protocol: model.Tun, Tag: "tun-test", Port: 9000, Listen: "127.0.0.1", Settings: `{"gateway":["10.78.0.1/30"],"mtu":1500}`, Sniffing: "{}"}
	if err := validateInterfaceInbound(ib); err != nil {
		t.Fatal(err)
	}
	raw, err := json.Marshal(BuildInboundXrayConfig(ib, "", ""))
	if err != nil || strings.Contains(string(raw), `"port"`) || strings.Contains(string(raw), `"listen"`) {
		t.Fatalf("%s %v", raw, err)
	}
	ib.Settings = `{"gateway":["invalid"],"mtu":1500}`
	if validateInterfaceInbound(ib) == nil {
		t.Fatal("accepted invalid gateway")
	}
}

func TestMasqueSaveAndEdit(t *testing.T) {
	db := testdb.New(t)
	svc := InboundService{}
	ib, _, err := svc.AddInbound(masqueRow())
	if err != nil {
		t.Fatal(err)
	}
	c := &model.ClientEntity{Name: "masque-user", Password: "example", Enable: true, UserId: 1}
	if err := db.Create(c).Error; err != nil {
		t.Fatal(err)
	}
	cs := ClientService{}
	if err := cs.AssignClientToInbounds(db, c.Id, []int{ib.Id}); err != nil {
		t.Fatal(err)
	}
	ib.Settings = `{"address":["10.79.0.1/24"],"mtu":1400}`
	if _, _, err := svc.UpdateInbound(ib); err != nil {
		t.Fatal(err)
	}
	got, err := svc.GetInbound(ib.Id)
	if err != nil || !strings.Contains(got.Settings, "masque-user") || !strings.Contains(got.Settings, "1400") {
		t.Fatal("edit lost settings or assigned client", err)
	}
	if ok, err := svc.checkPortExist("", 15443, model.Hysteria2, 0); err != nil || !ok {
		t.Fatal("missing UDP conflict", err)
	}
}
