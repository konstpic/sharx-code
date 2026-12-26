package service

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/konstpic/sharx-code/v2/database/model"
	"github.com/konstpic/sharx-code/v2/database/testdb"
	"github.com/konstpic/sharx-code/v2/mesh"
	"gorm.io/gorm"
)

func TestMeshSettingsMTUBounds(t *testing.T) {
	for _, tc := range []struct {
		mtu int
		ok  bool
	}{{0, true}, {1280, true}, {1308, true}, {1420, true}, {1279, false}, {1421, false}, {-1, false}} {
		e := ValidateMeshSettings(MeshSettings{Interval: 30, ProbePorts: []int{}, MTU: tc.mtu})
		if (e == nil) != tc.ok {
			t.Errorf("mtu %d: %v", tc.mtu, e)
		}
	}
}

// A request from a client that predates the MTU settings carries neither
// field: it must keep the stored values instead of resetting every link.
func TestMeshSettingsLegacyRequestKeepsStoredMTU(t *testing.T) {
	testdb.New(t)
	t.Setenv("XUI_MESH_STATE_DIR", filepath.Join(t.TempDir(), "mesh"))
	if e := (&SettingService{}).SetMultiNodeMode(true); e != nil {
		t.Fatal(e)
	}
	decode := func(body string) MeshSettings {
		var c MeshSettings
		if e := json.Unmarshal([]byte(body), &c); e != nil {
			t.Fatal(e)
		}
		return c
	}
	if c, e := MeshConfig(); e != nil || c.MTU != 1280 || c.MTUAuto {
		t.Fatalf("defaults before any save: %+v %v", c, e)
	}
	if e := SaveMeshConfig(decode(`{"enabled":false,"interval":30,"mtu":1360,"mtu_auto":true}`)); e != nil {
		t.Fatal(e)
	}
	for _, tc := range []struct {
		body   string
		mtu    int
		auto   bool
		reject bool
	}{
		{`{"enabled":false,"interval":30}`, 1360, true, false},                 // legacy client: both fields absent
		{`{"enabled":false,"interval":30,"mtu_auto":true}`, 1360, true, false}, // auto flag alone: mtu inherited
		{`{"enabled":false,"interval":30,"mtu":0}`, 1360, true, true},          // explicit zero is not a value
		{`{"enabled":false,"interval":30,"mtu":1308,"mtu_auto":false}`, 1308, false, false},
		{`{"enabled":false,"interval":30,"mtu":1421}`, 1308, false, true},
		{`{"enabled":false,"interval":30,"mtu":1279,"mtu_auto":true}`, 1308, false, true},
	} {
		e := SaveMeshConfig(decode(tc.body))
		if (e != nil) != tc.reject {
			t.Fatalf("%s: rejected=%v err=%v", tc.body, tc.reject, e)
		}
		c, _ := MeshConfig()
		if c.MTU != tc.mtu || c.MTUAuto != tc.auto {
			t.Errorf("%s: stored mtu=%d auto=%v, want %d/%v", tc.body, c.MTU, c.MTUAuto, tc.mtu, tc.auto)
		}
	}
	raw, _ := os.ReadFile(filepath.Join(meshDirectory(), "settings.json"))
	if !strings.Contains(string(raw), `"mtu": 1308`) || !strings.Contains(string(raw), `"mtu_auto": false`) {
		t.Fatalf("settings.json: %s", raw)
	}
}

func TestMeshHostsReportUDPTransport(t *testing.T) {
	db := testdb.New(t)
	n := seedNode(t, db, "exit", "http://198.51.100.1:8080")
	hy2 := seedInbound(t, db, 8443, model.Hysteria2)
	tcp := seedInbound(t, db, 443, model.VLESS)
	quic := seedInbound(t, db, 8444, model.VLESS)
	db.Model(quic).Update("stream_settings", `{"network":"quic","security":"none"}`)
	for _, ib := range []*model.Inbound{hy2, tcp, quic} {
		h := model.Host{Name: "h" + ib.Tag, Address: "198.51.100.1", Kind: model.HostKindPlacement, NodeId: &n.Id, InboundId: &ib.Id, Port: 0, Enable: true}
		if e := db.Create(&h).Error; e != nil {
			t.Fatal(e)
		}
	}
	hosts, e := meshHosts(db)
	if e != nil {
		t.Fatal(e)
	}
	got := map[string]bool{}
	for _, h := range hosts {
		got[fmt.Sprint("inbound-", h.InboundID)] = h.UDP
	}
	if !got[fmt.Sprint("inbound-", hy2.Id)] || got[fmt.Sprint("inbound-", tcp.Id)] || !got[fmt.Sprint("inbound-", quic.Id)] || len(got) != 3 {
		t.Fatalf("udp flags: %v", got)
	}
}

// Placement hosts are read in the controller cycle, so meshHosts must not
// query each inbound separately: the number of queries stays constant while
// every host still gets its own transport flag and port/eligibility.
func TestMeshHostsLoadsInboundsInBatch(t *testing.T) {
	db := testdb.New(t)
	n := seedNode(t, db, "exit", "http://198.51.100.1:8080")
	const hostCount = 6
	wantUDP := map[int]bool{}
	for i := 0; i < hostCount; i++ {
		proto := model.VLESS
		if i%2 == 0 {
			proto = model.Hysteria2
		}
		ib := seedInbound(t, db, 8000+i, proto)
		h := model.Host{Name: fmt.Sprint("h", i), Address: fmt.Sprintf("198.51.100.%d", 10+i), Kind: model.HostKindPlacement, NodeId: &n.Id, InboundId: &ib.Id, Port: 0, Enable: true}
		if e := db.Create(&h).Error; e != nil {
			t.Fatal(e)
		}
		wantUDP[ib.Id] = i%2 == 0
	}
	queries := 0
	record := func(*gorm.DB) { queries++ }
	db.Callback().Query().Before("gorm:query").Register("test:count_mesh_queries", record)
	db.Callback().Row().Before("gorm:row").Register("test:count_mesh_rows", record)
	defer func() {
		db.Callback().Query().Remove("test:count_mesh_queries")
		db.Callback().Row().Remove("test:count_mesh_rows")
	}()
	hosts, e := meshHosts(db)
	if e != nil {
		t.Fatal(e)
	}
	if len(hosts) != hostCount {
		t.Fatalf("hosts: %d, want %d", len(hosts), hostCount)
	}
	if queries > 3 {
		t.Fatalf("%d queries for %d hosts: meshHosts still loads inbounds one by one", queries, len(hosts))
	}
	for _, h := range hosts {
		if h.Port <= 0 || !h.Eligible || h.UDP != wantUDP[h.InboundID] {
			t.Fatalf("host %s: port=%d eligible=%v udp=%v, want udp=%v", h.UUID, h.Port, h.Eligible, h.UDP, wantUDP[h.InboundID])
		}
	}
}

func TestMeshMTUExplicitValues(t *testing.T) {
	for _, body := range []string{
		`{"interval":30,"mtu":null}`,
		`{"interval":30,"mtu_auto":null}`,
		`{"interval":30,"MTU":0}`,
	} {
		var cfg MeshSettings
		if err := json.Unmarshal([]byte(body), &cfg); err == nil && ValidateMeshSettings(cfg) == nil {
			t.Errorf("accepted invalid MTU setting in %s", body)
		}
	}
	var cfg MeshSettings
	if err := json.Unmarshal([]byte(`{"interval":30,"MTU_AUTO":false}`), &cfg); err != nil || !cfg.MTUAutoSet {
		t.Fatalf("explicit false lost during binding: %+v %v", cfg, err)
	}
}

func TestMeshStatusKeepsSavedMTUWhileRuntimeReloads(t *testing.T) {
	testdb.New(t)
	t.Setenv("XUI_MESH_STATE_DIR", t.TempDir())
	if err := (&SettingService{}).SetMultiNodeMode(true); err != nil {
		t.Fatal(err)
	}
	settings := MeshSettings{Enabled: true, Interval: 30, MTU: 1280}
	path := filepath.Join(meshDirectory(), "settings.json")
	if err := mesh.AtomicJSON(path, settings); err != nil {
		t.Fatal(err)
	}
	StartMesh(t.Context())
	defer StopMesh()
	r := getMeshRuntime()
	until := time.Now().Add(5 * time.Second)
	for r.State()["running"] != true {
		if time.Now().After(until) {
			t.Fatalf("runtime failed to start: %v", r.State())
		}
		time.Sleep(10 * time.Millisecond)
	}
	// Reproduce a status read between the atomic settings write and restart.
	settings.MTU, settings.MTUAuto = 1400, true
	if err := mesh.AtomicJSON(path, settings); err != nil {
		t.Fatal(err)
	}
	raw, err := MeshAction(t.Context(), "status", nil)
	if err != nil {
		t.Fatal(err)
	}
	stored := raw.(map[string]any)["settings"]
	if cfg, ok := stored.(MeshSettings); !ok || cfg.MTU != 1400 || !cfg.MTUAuto {
		t.Errorf("controller snapshot replaced the saved settings: %T %+v", stored, stored)
	}
	if _, err := assistantFleetReport(t.Context(), "en", "nodes/mesh"); err != nil {
		t.Errorf("running mesh unavailable in status report: %v", err)
	}
}
