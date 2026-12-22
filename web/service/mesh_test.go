package service

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"testing"

	"github.com/konstpic/sharx-code/v2/database/model"
	"github.com/konstpic/sharx-code/v2/database/testdb"
	"github.com/konstpic/sharx-code/v2/mesh"
	"gorm.io/gorm"
)

func TestMeshSettingsRejectShellSyntaxAndBadPorts(t *testing.T) {
	good := MeshSettings{Interval: 30, SNI: "probe.example.com", ProbePorts: []int{443}, RelayAddress: "relay.example.com", BalancerUUID: "pool-2"}
	if e := ValidateMeshSettings(good); e != nil {
		t.Fatal(e)
	}
	for _, bad := range []string{"$(id)", "x;touch /tmp/pwn", "a b", "https://probe.example.com/", "-o/tmp/pwn"} {
		c := good
		c.SNI = bad
		if ValidateMeshSettings(c) == nil {
			t.Errorf("unsafe SNI accepted: %q", bad)
		}
	}
	for _, ports := range [][]int{{0}, {65536}, {443, 443}} {
		c := good
		c.ProbePorts = ports
		if ValidateMeshSettings(c) == nil {
			t.Error("bad ports", ports)
		}
	}
	c := good
	c.ProbePorts = nil
	c.SNI = ""
	if e := ValidateMeshSettings(c); e != nil {
		t.Fatal("observe-only mode rejected", e)
	}
}
func TestMeshIPReplacementPreservesAPIURL(t *testing.T) {
	got, e := meshNodeURL("https://185.149.146.159:8443/api/worker", "77.91.72.153")
	if e != nil || got != "https://77.91.72.153:8443/api/worker" {
		t.Fatal(got, e)
	}
	if _, e = meshNodeURL("http://user:password@old:8080", "77.91.72.153"); e == nil {
		t.Fatal("credential-bearing URL accepted")
	}
}
func meshJSON(t *testing.T, v any) json.RawMessage {
	t.Helper()
	b, e := json.Marshal(v)
	if e != nil {
		t.Fatal(e)
	}
	return b
}
func TestMeshStandaloneRejectsAllOperations(t *testing.T) {
	testdb.New(t)
	t.Setenv("XUI_MESH_STATE_DIR", filepath.Join(t.TempDir(), "mesh"))
	if _, e := MeshAction(context.Background(), "enroll", meshJSON(t, map[string]any{})); e == nil {
		t.Fatal("standalone accepted mesh operation")
	}
	if e := SaveMeshConfig(MeshSettings{Enabled: true, Interval: 30}); e == nil {
		t.Fatal("standalone accepted enabling mesh")
	}
	if _, e := os.Stat(meshDirectory()); !os.IsNotExist(e) {
		t.Fatal("standalone created mesh state")
	}
}
func TestMeshHostRelayCompareAndRestorePreservesMetadata(t *testing.T) {
	db := testdb.New(t)
	t.Setenv("XUI_MESH_STATE_DIR", t.TempDir())
	if e := (&SettingService{}).SetMultiNodeMode(true); e != nil {
		t.Fatal(e)
	}
	n := seedNode(t, db, "entry", "http://198.51.100.1:8080")
	ib := seedInbound(t, db, 443, model.VLESS)
	h := model.Host{Name: "direct", Address: "198.51.100.1", Kind: model.HostKindPlacement, NodeId: &n.Id, InboundId: &ib.Id, Port: 0, Enable: true, Customized: false}
	if e := db.Create(&h).Error; e != nil {
		t.Fatal(e)
	}
	patch := map[string]any{"uuid": fmt.Sprint("host-", h.Id), "address": "relay.example.com", "port": 55000, "expectedAddress": h.Address, "expectedPort": 443, "originalPort": 0, "originalCustomized": false}
	if _, e := meshBridge(context.Background(), "host-patch", meshJSON(t, patch)); e != nil {
		t.Fatal(e)
	}
	db.First(&h, h.Id)
	if h.Address != "relay.example.com" || !h.Customized || h.Port != 55000 {
		t.Fatalf("relay not protected from host sync: %+v", h)
	}
	// An operator's concurrent edit must not be overwritten, even with a valid old journal.
	db.Model(&h).Update("address", "manual.example.com")
	patch["restore"] = true
	patch["address"] = "198.51.100.1"
	patch["port"] = 443
	patch["expectedAddress"] = "relay.example.com"
	patch["expectedPort"] = 55000
	if _, e := meshBridge(context.Background(), "host-patch", meshJSON(t, patch)); e == nil {
		t.Fatal("manual host edit overwritten")
	}
	db.Model(&h).Updates(map[string]any{"address": "relay.example.com", "enable": false})
	hosts, e := meshHosts(db)
	if e != nil || len(hosts) != 1 || hosts[0].Enabled {
		t.Fatal("disabled hosts must remain visible for restore", hosts, e)
	}
	if _, e := meshBridge(context.Background(), "host-patch", meshJSON(t, patch)); e != nil {
		t.Fatal(e)
	}
	db.First(&h, h.Id)
	if h.Address != "198.51.100.1" || h.Port != 0 || h.Customized || h.Enable {
		t.Fatalf("restore lost original metadata or re-enabled host: %+v", h)
	}
}
func TestMeshPoolExclusionsDoNotChangeManualSettingsOrOtherPools(t *testing.T) {
	testdb.New(t)
	t.Setenv("XUI_MESH_STATE_DIR", t.TempDir())
	if e := (&SettingService{}).SetMultiNodeMode(true); e != nil {
		t.Fatal(e)
	}
	mesh.AtomicJSON(filepath.Join(meshDirectory(), "settings.json"), MeshSettings{Enabled: true, Interval: 30, BalancerUUID: "pool-1"})
	mesh.AtomicJSON(filepath.Join(meshDirectory(), "balancer.json"), map[string]map[string]bool{"pool-1": {"node-1": true}, "pool-2": {"node-1": true}})
	b := &model.Balancer{Id: 1, Engine: "haproxy"}
	for _, id := range []int{1, 2} {
		b.Pools = append(b.Pools, model.BalancerPool{Id: id, Enable: true, InboundPort: 443 + id, Transport: "tcp", Algorithm: "roundrobin", Members: []model.BalancerPoolMember{{NodeId: 1, Enable: true, Weight: 7, NodeAddr: "10.0.0.1"}, {NodeId: 2, Enable: false, Weight: 9, NodeAddr: "10.0.0.2"}}})
	}
	spec := (&BalancerService{}).buildSpecFor(b)
	if len(spec.Pools) != 1 || spec.Pools[0].ID != 2 || len(spec.Pools[0].Members) != 1 || spec.Pools[0].Members[0].Weight != 7 {
		t.Fatalf("mesh affected manual settings or unselected pool: %+v", spec)
	}
	if !b.Pools[0].Members[0].Enable || b.Pools[0].Members[1].Enable {
		t.Fatal("manual pool flags mutated")
	}
}

func TestMeshParticipantMustLeaveBeforeMetadataDeletion(t *testing.T) {
	db := testdb.New(t)
	t.Setenv("XUI_MESH_STATE_DIR", t.TempDir())
	n := seedNode(t, db, "mesh worker", "http://192.0.2.1:8080")
	b := model.Balancer{Name: "mesh balancer", Address: "192.0.2.2", ApiAddress: "http://192.0.2.2:8080", Engine: "haproxy", Enable: true}
	if e := db.Create(&b).Error; e != nil {
		t.Fatal(e)
	}
	path := filepath.Join(meshDirectory(), "enrolled.json")
	if e := mesh.AtomicJSON(path, map[string]mesh.Enrolled{"n1": {Node: fmt.Sprint("node-", n.Id), Transport: "embedded"}, "b1": {Node: fmt.Sprint("balancer-", b.Id), Transport: "embedded"}}); e != nil {
		t.Fatal(e)
	}
	if e := (&NodeService{}).DeleteNode(n.Id); e == nil {
		t.Fatal("enrolled worker metadata deleted")
	}
	if e := (&BalancerService{}).Delete(b.Id); e == nil {
		t.Fatal("enrolled balancer metadata deleted")
	}
	var count int64
	db.Model(&model.Node{}).Where("id=?", n.Id).Count(&count)
	if count != 1 {
		t.Fatal("worker changed on rejection")
	}
	if e := os.Remove(path); e != nil {
		t.Fatal(e)
	}
	if e := (&NodeService{}).DeleteNode(n.Id); e != nil {
		t.Fatal(e)
	}
	if e := (&BalancerService{}).Delete(b.Id); e != nil {
		t.Fatal(e)
	}
}

func TestMeshHostsFrontedPlacementHostEligibility(t *testing.T) {
	db := testdb.New(t)
	t.Setenv("XUI_MESH_STATE_DIR", t.TempDir())
	n := seedNode(t, db, "n160", "http://198.51.100.1:8080")
	n2 := seedNode(t, db, "n161", "http://198.51.100.11:8080")
	ib42 := seedInbound(t, db, 28210, model.VLESS)
	ib45 := seedInbound(t, db, 443, model.Hysteria2)
	for _, m := range []model.InboundNodeMapping{
		{InboundId: ib42.Id, NodeId: n.Id, IncludeInSubscription: true, PublishedPort: 443},
		{InboundId: ib42.Id, NodeId: n2.Id, IncludeInSubscription: true},
		{InboundId: ib45.Id, NodeId: n.Id, IncludeInSubscription: true},
	} {
		if e := db.Create(&m).Error; e != nil {
			t.Fatal(e)
		}
	}
	fronted := model.Host{Name: "fronted", Address: "exit0.example.com", Kind: model.HostKindPlacement, NodeId: &n.Id, InboundId: &ib42.Id, Port: 443, Enable: true}
	inherited := model.Host{Name: "inherited", Address: "exit1.example.com", Kind: model.HostKindPlacement, NodeId: &n2.Id, InboundId: &ib42.Id, Port: 0, Enable: true}
	for _, h := range []*model.Host{&fronted, &inherited} {
		if e := db.Create(h).Error; e != nil {
			t.Fatal(e)
		}
	}
	hosts, e := meshHosts(db)
	if e != nil || len(hosts) != 2 {
		t.Fatal(hosts, e)
	}
	for _, h := range hosts {
		if !h.Eligible || h.InboundID != ib42.Id || h.InboundPort != 28210 {
			t.Fatalf("host not eligible or missing inbound metadata: %+v", h)
		}
		if h.UUID == fmt.Sprint("host-", fronted.Id) && (h.Port != 443 || h.RawPort != 443) {
			t.Fatalf("fronted host lost its own port: %+v", h)
		}
	}
	// eligibility of the fronted host comes from its own binding published
	// port, not from another inbound sharing port 443 on the node
	db.Model(&model.Inbound{}).Where("id = ?", ib45.Id).Update("enable", false)
	hosts, e = meshHosts(db)
	if e != nil {
		t.Fatal(e)
	}
	for _, h := range hosts {
		if !h.Eligible {
			t.Fatalf("disabling hy2 changed fronted eligibility: %+v", h)
		}
	}
	// with its own binding no longer publishing 443, another enabled inbound on
	// 443 must not make the fronted host eligible
	db.Model(&model.Inbound{}).Where("id = ?", ib45.Id).Update("enable", true)
	db.Model(&model.InboundNodeMapping{}).Where("inbound_id = ? AND node_id = ?", ib42.Id, n.Id).Update("published_port", 0)
	hosts, e = meshHosts(db)
	if e != nil {
		t.Fatal(e)
	}
	for _, h := range hosts {
		want := h.UUID == fmt.Sprint("host-", inherited.Id)
		if h.Eligible != want {
			t.Fatalf("unexpected eligibility %+v (want %v)", h, want)
		}
	}
}

func TestMeshPortsReturnsListenAndPublishedPorts(t *testing.T) {
	db := testdb.New(t)
	t.Setenv("XUI_MESH_STATE_DIR", t.TempDir())
	if e := (&SettingService{}).SetMultiNodeMode(true); e != nil {
		t.Fatal(e)
	}
	n := seedNode(t, db, "n160", "http://198.51.100.1:8080")
	ib42 := seedInbound(t, db, 28210, model.VLESS)
	ib45 := seedInbound(t, db, 40449, model.Hysteria2)
	ib45.Enable = false
	if e := db.Save(ib45).Error; e != nil {
		t.Fatal(e)
	}
	ib46 := seedInbound(t, db, 40450, model.Telemt)
	for _, m := range []model.InboundNodeMapping{
		{InboundId: ib42.Id, NodeId: n.Id, IncludeInSubscription: true, PublishedPort: 443},
		{InboundId: ib45.Id, NodeId: n.Id, IncludeInSubscription: true, PublishedPort: 444},
		{InboundId: ib46.Id, NodeId: n.Id, IncludeInSubscription: true},
	} {
		if e := db.Create(&m).Error; e != nil {
			t.Fatal(e)
		}
	}
	got, e := meshBridge(context.Background(), "ports", meshJSON(t, map[string]any{"ids": []int{n.Id}}))
	if e != nil {
		t.Fatal(e)
	}
	ports := got.([]int)
	if len(ports) != 3 || ports[0] != 443 || ports[1] != 28210 || ports[2] != 40450 {
		t.Fatal("unexpected ports", ports)
	}
}

func TestMeshHostPatchManagesSubscriptionSNI(t *testing.T) {
	db := testdb.New(t)
	t.Setenv("XUI_MESH_STATE_DIR", t.TempDir())
	if e := (&SettingService{}).SetMultiNodeMode(true); e != nil {
		t.Fatal(e)
	}
	n := seedNode(t, db, "n113", "http://198.51.100.2:8080")
	ib := seedInbound(t, db, 28210, model.VLESS)
	h := model.Host{Name: "fronted", Address: "exit113.example.com", Kind: model.HostKindPlacement, NodeId: &n.Id, InboundId: &ib.Id, Port: 443, Enable: true}
	if e := db.Create(&h).Error; e != nil {
		t.Fatal(e)
	}
	enable := map[string]any{
		"uuid": fmt.Sprint("host-", h.Id), "address": "198.51.100.10", "port": 55200,
		"expectedAddress": h.Address, "expectedPort": 443,
		"originalPort": 443, "originalCustomized": false,
		"manageSni": true, "sni": "exit113.example.com", "expectedSni": "",
	}
	if _, e := meshBridge(context.Background(), "host-patch", meshJSON(t, enable)); e != nil {
		t.Fatal(e)
	}
	db.First(&h, h.Id)
	if h.Address != "198.51.100.10" || h.Port != 55200 || !h.Customized || h.SubscriptionSNI != "exit113.example.com" {
		t.Fatalf("relay did not set SNI: %+v", h)
	}
	restore := map[string]any{
		"uuid": fmt.Sprint("host-", h.Id), "address": "exit113.example.com", "port": 443,
		"expectedAddress": "198.51.100.10", "expectedPort": 55200,
		"originalPort": 443, "originalCustomized": false, "restore": true,
		"manageSni": true, "sni": "", "expectedSni": "exit113.example.com",
	}
	if _, e := meshBridge(context.Background(), "host-patch", meshJSON(t, restore)); e != nil {
		t.Fatal(e)
	}
	db.First(&h, h.Id)
	if h.Address != "exit113.example.com" || h.Port != 443 || h.Customized || h.SubscriptionSNI != "" {
		t.Fatalf("restore did not clear SNI: %+v", h)
	}
	// a manual SNI edit stops the relay patch
	db.Model(&h).Update("subscription_sni", "manual.example.com")
	if _, e := meshBridge(context.Background(), "host-patch", meshJSON(t, enable)); e == nil {
		t.Fatal("manual SNI edit overwritten")
	}
	db.First(&h, h.Id)
	if h.SubscriptionSNI != "manual.example.com" || h.Address != "exit113.example.com" {
		t.Fatalf("manual SNI changed despite conflict: %+v", h)
	}
}

func TestMeshHostPatchEqualSNIAndGuardedUpdate(t *testing.T) {
	db := testdb.New(t)
	t.Setenv("XUI_MESH_STATE_DIR", t.TempDir())
	if e := (&SettingService{}).SetMultiNodeMode(true); e != nil {
		t.Fatal(e)
	}
	n := seedNode(t, db, "n99", "http://198.51.100.3:8080")
	ib := seedInbound(t, db, 28210, model.VLESS)
	h := model.Host{Name: "fronted", Address: "exit0.example.com", Kind: model.HostKindPlacement, NodeId: &n.Id, InboundId: &ib.Id, Port: 443, Enable: true, SubscriptionSNI: "exit0.example.com"}
	if e := db.Create(&h).Error; e != nil {
		t.Fatal(e)
	}
	enable := map[string]any{
		"uuid": fmt.Sprint("host-", h.Id), "address": "198.51.100.10", "port": 55200,
		"expectedAddress": h.Address, "expectedPort": 443,
		"originalPort": 443, "originalCustomized": false,
		"manageSni": true, "sni": "exit0.example.com", "expectedSni": "exit0.example.com",
	}
	if _, e := meshBridge(context.Background(), "host-patch", meshJSON(t, enable)); e != nil {
		t.Fatal(e)
	}
	db.First(&h, h.Id)
	if h.Address != "198.51.100.10" || h.Port != 55200 || h.SubscriptionSNI != "exit0.example.com" {
		t.Fatalf("enable did not guard equal SNI: %+v", h)
	}
	restore := map[string]any{
		"uuid": fmt.Sprint("host-", h.Id), "address": "exit0.example.com", "port": 443,
		"expectedAddress": "198.51.100.10", "expectedPort": 55200,
		"originalPort": 443, "originalCustomized": false, "restore": true,
		"manageSni": true, "sni": "exit0.example.com", "expectedSni": "exit0.example.com",
	}
	if _, e := meshBridge(context.Background(), "host-patch", meshJSON(t, restore)); e != nil {
		t.Fatal(e)
	}
	db.First(&h, h.Id)
	if h.Address != "exit0.example.com" || h.Port != 443 || h.SubscriptionSNI != "exit0.example.com" {
		t.Fatalf("restore did not preserve equal SNI: %+v", h)
	}
	// manual SNI edit detected by the transaction guard
	db.Model(&model.Host{}).Where("id = ?", h.Id).Update("subscription_sni", "manual.example")
	if _, e := meshBridge(context.Background(), "host-patch", meshJSON(t, enable)); e == nil {
		t.Fatal("manual SNI edit overwritten")
	}
	db.Model(&model.Host{}).Where("id = ?", h.Id).Update("subscription_sni", "exit0.example.com")

	// simulate a concurrent SNI edit between the transaction read and UPDATE:
	// the COALESCE(subscription_sni,'') WHERE guard must reject the stale patch
	hookName := "test_mesh_sni_race"
	race := true
	if e := db.Callback().Update().Before("gorm:update").Register(hookName, func(tx *gorm.DB) {
		if race && tx.Statement.Table == "hosts" {
			race = false
			tx.Session(&gorm.Session{NewDB: true}).Exec("UPDATE hosts SET subscription_sni = ? WHERE id = ?", "race.example", h.Id)
		}
	}); e != nil {
		t.Fatal(e)
	}
	defer db.Callback().Update().Remove(hookName)
	if _, e := meshBridge(context.Background(), "host-patch", meshJSON(t, enable)); e == nil {
		t.Fatal("concurrent SNI edit overwritten")
	}
	if race {
		t.Fatal("race hook did not run")
	}
}
