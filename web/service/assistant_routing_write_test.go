package service

import (
	"context"
	"encoding/json"
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"

	"github.com/konstpic/sharx-code/v2/database/model"
	"github.com/konstpic/sharx-code/v2/database/testdb"
	"github.com/konstpic/sharx-code/v2/xray"
	"github.com/xtls/xray-core/common/geodata"
	"github.com/xtls/xray-core/infra/conf"
	"google.golang.org/protobuf/proto"
)

const routeTestConfig = `{
 "api":{"tag":"control","services":["RoutingService"]},
 "unrelated":{"large":9007199254740993},
 "outbounds":[{"tag":"control","protocol":"freedom"},{"tag":"direct","protocol":"freedom"},{"tag":"drop","protocol":"blackhole"}],
 "routing":{"domainStrategy":"AsIs","future":{"preserve":true},"balancers":[{"tag":"edge","selector":["direct"]}],
 "rules":[{"inboundTag":["control"],"outboundTag":"control"},{"ip":["geoip:private"],"outboundTag":"drop","extra":9007199254740995}]}
}`

func routeTestStep() AssistantStep {
	return AssistantStep{Tool: "add_routing_rule", RoutingScope: "template", Position: 2, OutboundTag: "drop", Domains: []string{"domain:example.org"}}
}

func TestAssistantRouteConditionsAndTargets(t *testing.T) {
	s := routeTestStep()
	for _, change := range []func(*AssistantStep){
		func(s *AssistantStep) { s.OutboundTag = "missing" }, func(s *AssistantStep) { s.OutboundTag = "control" },
		func(s *AssistantStep) { s.Position = 0 }, func(s *AssistantStep) { s.Position = 1 }, func(s *AssistantStep) { s.Position = 4 },
		func(s *AssistantStep) { s.BalancerTag = "edge" }, func(s *AssistantStep) { s.OutboundTag = ""; s.BalancerTag = "drop" },
		func(s *AssistantStep) { s.Domains = nil }, func(s *AssistantStep) { s.Domains = []string{"ext:/etc/passwd:foo"} },
		func(s *AssistantStep) { s.Domains = []string{"regexp:["} }, func(s *AssistantStep) { s.IPs = []string{"1.2.3.4/100"} },
		func(s *AssistantStep) { s.Protocols = []string{"vless"} },
	} {
		v := s
		change(&v)
		if _, err := insertAssistantRoute(routeTestConfig, v); err == nil {
			t.Errorf("Accepted invalid request %+v", v)
		}
	}
	if _, err := insertAssistantRoute(strings.Replace(routeTestConfig, `"domainStrategy"`, `"script":"ignored","domainStrategy"`, 1), s); err == nil {
		t.Fatal("Accepted script and field rules together")
	}
	if _, err := insertAssistantRoute(strings.Replace(routeTestConfig, `"tag":"direct"`, `"tag":"drop"`, 1), s); err == nil {
		t.Fatal("Accepted ambiguous tag")
	}
	s.OutboundTag, s.BalancerTag = "", "edge"
	s.Domains = []string{"geosite:category-ru", "full:example.org", "regexp:^test[.]", "keyword:news"}
	s.IPs = []string{"geoip:private", "2001:db8::/32", "192.0.2.8"}
	s.Protocols = []string{"quic", "bittorrent"}
	got, err := insertAssistantRoute(routeTestConfig, s)
	if err != nil || !strings.Contains(got.config, `"balancerTag":"edge"`) {
		t.Fatal(err)
	}
	dir := t.TempDir()
	t.Setenv("xray.location.asset", dir)
	for filename, entries := range map[string]proto.Message{
		"geosite.dat": &geodata.GeoSiteList{Entry: []*geodata.GeoSite{{Code: "CATEGORY-RU"}}},
		"geoip.dat":   &geodata.GeoIPList{Entry: []*geodata.GeoIP{{Code: "PRIVATE"}}},
	} {
		b, err := proto.Marshal(entries)
		if err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, filename), b, 0600); err != nil {
			t.Fatal(err)
		}
	}
	var native struct{ Routing conf.RouterConfig }
	if err := json.Unmarshal([]byte(got.config), &native); err != nil {
		t.Fatal(err)
	}
	if _, err := native.Routing.Build(); err != nil {
		t.Fatalf("Pinned Xray did not accept the saved routing table: %v", err)
	}
	s.Position = 3
	if _, err := insertAssistantRoute(got.config, s); err == nil {
		t.Fatal("Duplicate moved without approval")
	}
}

func TestAssistantRouteWriteAndStalePreviews(t *testing.T) {
	db := testdb.New(t)
	ctx := context.Background()
	svc := XrayCoreConfigProfileService{}
	p, err := svc.AddProfile(&model.XrayCoreConfigProfile{UserId: 1, Name: "test", Description: "unchanged", ConfigJson: routeTestConfig})
	if err != nil {
		t.Fatal(err)
	}
	s := routeTestStep()
	s.RoutingScope, s.ProfileID = "profile", p.Id
	plan := []AssistantStep{s}
	if err := validateAssistantPlan(2, assistantInventory{}, plan); err == nil {
		t.Fatal("Foreign profile preview allowed")
	}
	if _, _, err := assistantExecute(ctx, 2, s); err == nil {
		t.Fatal("Foreign profile changed")
	}
	if err := validateAssistantPlan(1, assistantInventory{}, plan); err != nil {
		t.Fatal(err)
	}
	// Simulate a manual edit to an unrelated section after the operator saw the order.
	updated := strings.Replace(routeTestConfig, "9007199254740993", "9007199254740997", 1)
	if err := db.Model(p).Update("config_json", updated).Error; err != nil {
		t.Fatal(err)
	}
	var wg sync.WaitGroup
	for i := 0; i < 2; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			_, detail, e := assistantExecute(ctx, 1, plan[0])
			if e != nil || !strings.Contains(detail, "not_requested") {
				t.Errorf("Retry or concurrent apply: %s %v", detail, e)
			}
		}()
	}
	wg.Wait()
	p, err = svc.GetProfile(p.Id)
	if err != nil || strings.Count(p.ConfigJson, "domain:example.org") != 1 || !strings.Contains(p.ConfigJson, "9007199254740997") || !strings.Contains(p.ConfigJson, "9007199254740995") || p.Description != "unchanged" {
		t.Fatalf("Lost fields or duplicated rule: %v", err)
	}
	var saved struct {
		Routing struct{ Rules []map[string]any }
	}
	if err := json.Unmarshal([]byte(p.ConfigJson), &saved); err != nil || len(saved.Routing.Rules) != 3 || saved.Routing.Rules[0]["outboundTag"] != "control" || saved.Routing.Rules[1]["domain"] == nil || saved.Routing.Rules[2]["extra"] == nil {
		t.Fatal("Lost prior routing order")
	}
	if err := db.Model(p).Update("config_json", strings.Replace(p.ConfigJson, "blackhole", "freedom", 1)).Error; err != nil {
		t.Fatal(err)
	}
	if _, _, err := assistantExecute(ctx, 1, plan[0]); err == nil {
		t.Fatal("Changed target behind the same tag was accepted")
	}
	// Save a different rule while an earlier plan is waiting for approval.
	s.OutboundTag = "direct"
	s.Domains = []string{"full:two.test"}
	plan = []AssistantStep{s}
	if err := validateAssistantPlan(1, assistantInventory{}, plan); err != nil {
		t.Fatal(err)
	}
	s.Domains = []string{"full:three.test"}
	if _, _, err := assistantExecute(ctx, 1, s); err != nil {
		t.Fatal(err)
	}
	if _, _, err := assistantExecute(ctx, 1, plan[0]); err == nil {
		t.Fatal("Stale rule position accepted")
	}
}

func TestAssistantRouteStandaloneAndModeChange(t *testing.T) {
	testdb.New(t)
	t.Setenv("XUI_BIN_FOLDER", t.TempDir()) // local preflight must fail without a binary.
	if err := (&XraySettingService{}).SaveXraySetting(routeTestConfig); err != nil {
		t.Fatal(err)
	}
	s := routeTestStep()
	plan := []AssistantStep{s}
	s.Apply = true
	if err := validateAssistantPlan(1, assistantInventory{}, plan); err != nil {
		t.Fatal(err)
	}
	if err := (&SettingService{}).SetMultiNodeMode(true); err != nil {
		t.Fatal(err)
	}
	if _, _, err := assistantExecute(context.Background(), 1, plan[0]); err == nil {
		t.Fatal("Edited standalone template after mode changed")
	}
	if err := (&SettingService{}).SetMultiNodeMode(false); err != nil {
		t.Fatal(err)
	}
	_, _, err := assistantExecute(context.Background(), 1, s)
	if err == nil || !strings.Contains(err.Error(), "saved") || !strings.Contains(err.Error(), "before restart") {
		t.Fatal(err)
	}
	raw, err := (&SettingService{}).GetXrayConfigTemplate()
	if err != nil || !strings.Contains(raw, "domain:example.org") || !strings.Contains(raw, "9007199254740993") {
		t.Fatal("Missing saved rule or unrelated key")
	}
}

func TestAssistantRouteWorkerAcknowledgement(t *testing.T) {
	db := testdb.New(t)
	ctx := context.Background()
	if err := (&SettingService{}).SetMultiNodeMode(true); err != nil {
		t.Fatal(err)
	}
	svc := XrayCoreConfigProfileService{}
	p, err := svc.AddProfile(&model.XrayCoreConfigProfile{UserId: 1, Name: "default", IsDefault: true, ConfigJson: routeTestConfig})
	if err != nil {
		t.Fatal(err)
	}
	s := routeTestStep()
	s.ProfileID, s.RoutingScope, s.Apply = p.Id, "profile", true
	run := func() (string, error) { _, detail, e := assistantExecute(ctx, 1, s); return detail, e }
	if detail, err := run(); err != nil || !strings.Contains(detail, "no_assigned_workers") {
		t.Fatal(detail, err)
	}
	var calls atomic.Int32
	var mismatch atomic.Bool
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != "POST" || r.URL.Path != "/api/v1/apply-config" {
			w.Write([]byte("{}"))
			return
		}
		calls.Add(1)
		var payload struct {
			CoreProfileHash                         string
			Config                                  json.RawMessage
			ExpectedConfigSha256                    string
			Telemt, AmneziaWG, TelemtWeb, UDPHopNat json.RawMessage
		}
		if err := json.NewDecoder(r.Body).Decode(&payload); err != nil || payload.CoreProfileHash == "" || !strings.Contains(string(payload.Config), "domain:example.org") {
			t.Error("Invalid native apply envelope", err)
		}
		if len(payload.Telemt)+len(payload.AmneziaWG)+len(payload.TelemtWeb)+len(payload.UDPHopNat) > 0 {
			t.Error("Routing apply included unrelated sidecars or NAT")
		}
		if mismatch.Load() {
			payload.CoreProfileHash = "unexpected"
		}
		hash := coreConfigContentHash(string(payload.Config))
		json.NewEncoder(w).Encode(map[string]any{"coreProfileHash": payload.CoreProfileHash, "configSha256": hash, "configSha256Match": hash == payload.ExpectedConfigSha256, "xrayRunning": true})
	}))
	defer srv.Close()
	n := seedNode(t, db, "implicit-default", srv.URL)
	ib := seedInbound(t, db, 47856, model.VLESS)
	if err := db.Create(&model.InboundNodeMapping{InboundId: ib.Id, NodeId: n.Id}).Error; err != nil {
		t.Fatal(err)
	}
	if detail, err := run(); err != nil || !strings.Contains(detail, "workers_acknowledged") {
		t.Fatal(detail, err)
	}
	mismatch.Store(true)
	if _, err := run(); err == nil || !strings.Contains(err.Error(), "0 of 1 acknowledged") {
		t.Fatal("Invalid hash accepted", err)
	}
	if c := calls.Load(); c != 2 {
		t.Fatalf("Worker apply calls: %d", c)
	}
}

func TestAssistantRouteAppliesToRunningStandaloneXray(t *testing.T) {
	binary, err := exec.LookPath("xray")
	if err != nil {
		t.Skip("Real Xray binary unavailable")
	}
	testdb.New(t)
	dir := t.TempDir()
	t.Setenv("XUI_BIN_FOLDER", dir)
	t.Setenv("XUI_LOG_FOLDER", dir)
	t.Setenv("XUI_DATA_FOLDER", dir)
	if err := os.Symlink(binary, filepath.Join(dir, xray.GetBinaryName())); err != nil {
		t.Fatal(err)
	}
	listener, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	port := listener.Addr().(*net.TCPAddr).Port
	_ = listener.Close()
	raw := fmt.Sprintf(`{"log":{"loglevel":"error"},"api":{"tag":"api","services":["RoutingService","StatsService"]},"inbounds":[{"tag":"api","listen":"127.0.0.1","port":%d,"protocol":"dokodemo-door","settings":{"address":"127.0.0.1"}}],"outbounds":[{"tag":"direct","protocol":"freedom"},{"tag":"drop","protocol":"blackhole"},{"tag":"api","protocol":"freedom"}],"routing":{"rules":[{"type":"field","inboundTag":["api"],"outboundTag":"api"}]}}`, port)
	if err := (&XraySettingService{}).SaveXraySetting(raw); err != nil {
		t.Fatal(err)
	}
	xs := NewXrayService()
	t.Cleanup(func() { _ = xs.StopXray(); xs.CloseAPIConnections(); p = nil })
	s := routeTestStep()
	s.Apply = true
	if _, detail, err := assistantExecute(context.Background(), 1, s); err != nil || !strings.Contains(detail, "local_verified") {
		t.Fatal(detail, err)
	}
	if !xs.IsXrayRunning() {
		t.Fatal("Expected running Xray process")
	}
}
