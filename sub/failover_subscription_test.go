package sub

import (
	"encoding/json"
	"reflect"
	"testing"

	"github.com/konstpic/sharx-code/v2/database/model"
	"github.com/konstpic/sharx-code/v2/database/testdb"
	"github.com/konstpic/sharx-code/v2/web/service"
)

func failoverTestInbound() *model.Inbound {
	return &model.Inbound{
		Id:       1,
		UserId:   1,
		Enable:   true,
		Port:     8443,
		Protocol: model.VLESS,
		Remark:   "DE",
		Tag:      "inbound-1",
		Settings: `{"clients":[],"decryption":"none","encryption":"none"}`,
		StreamSettings: `{"network":"tcp","security":"reality","realitySettings":{` +
			`"serverNames":["www.example.com"],"shortIds":["abcd"],` +
			`"settings":{"publicKey":"MUjgt587g4_jMMqTpgyuzBFZ6_p3sapFdszSvovu4EM","fingerprint":"firefox","mldsa65Verify":""}}}`,
		Sniffing: "{}",
	}
}

func TestBuildFailoverConfig(t *testing.T) {
	inbound := failoverTestInbound()
	svc := NewSubJsonService("", "", "", "", "", &SubService{showInfo: false, remarkModel: "-ieo", address: "example.org"})
	client := model.Client{ID: "11111111-2222-3333-4444-555555555555", Email: "u1"}
	baseStream := svc.streamData(inbound.StreamSettings)
	delete(baseStream, "externalProxy")
	entry := service.BalancerFailoverEntry{Address: "lb.example.com", Port: 443, Name: "LB", PoolId: 7}
	reserves := []AddressPort{
		{Address: "10.0.0.1", Port: 8443},
		{Address: "edge.example.com", Port: 9443},
	}
	raw := svc.buildFailoverConfig(inbound, client, entry, reserves, baseStream, nil, "DE", map[int]struct{}{})
	if len(raw) == 0 {
		t.Fatal("empty failover config")
	}

	var cfg struct {
		Remarks   string           `json:"remarks"`
		Outbounds []map[string]any `json:"outbounds"`
		Routing   struct {
			Rules     []map[string]any `json:"rules"`
			Balancers []map[string]any `json:"balancers"`
		} `json:"routing"`
		BurstObservatory map[string]any `json:"burstObservatory"`
	}
	if err := json.Unmarshal(raw, &cfg); err != nil {
		t.Fatalf("invalid json: %v", err)
	}
	if cfg.Remarks != "DE" {
		t.Fatalf("remarks = %q", cfg.Remarks)
	}

	outbounds := map[string]map[string]any{}
	var tags []string
	for _, ob := range cfg.Outbounds {
		tag, _ := ob["tag"].(string)
		tags = append(tags, tag)
		outbounds[tag] = ob
	}
	wantTags := []string{"proxy", "reserve-1", "reserve-2", "chain-2", "chain-3", "direct", "block"}
	if !reflect.DeepEqual(tags, wantTags) {
		t.Fatalf("outbound tags = %v, want %v", tags, wantTags)
	}

	checkVLESS := func(tag, address string, port float64) {
		t.Helper()
		ob := outbounds[tag]
		if ob == nil || ob["protocol"] != "vless" {
			t.Fatalf("%s: not a vless outbound: %v", tag, ob)
		}
		s := ob["settings"].(map[string]any)
		if s["address"] != address || s["port"] != port || s["id"] != client.ID {
			t.Fatalf("%s settings = %v", tag, s)
		}
		stream := ob["streamSettings"].(map[string]any)
		if stream["security"] != "reality" {
			t.Fatalf("%s stream = %v", tag, stream)
		}
	}
	checkVLESS("proxy", "lb.example.com", 443)
	checkVLESS("reserve-1", "10.0.0.1", 8443)
	checkVLESS("reserve-2", "edge.example.com", 9443)

	for tag, inboundTag := range map[string]string{"chain-2": "chain-2-in", "chain-3": "chain-3-in"} {
		ob := outbounds[tag]
		if ob["protocol"] != "loopback" {
			t.Fatalf("%s protocol = %v", tag, ob["protocol"])
		}
		if got := ob["settings"].(map[string]any)["inboundTag"]; got != inboundTag {
			t.Fatalf("%s inboundTag = %v, want %s", tag, got, inboundTag)
		}
	}

	if len(cfg.Routing.Balancers) != 3 {
		t.Fatalf("balancers = %v", cfg.Routing.Balancers)
	}
	bals := map[string]map[string]any{}
	for _, b := range cfg.Routing.Balancers {
		bals[b["tag"].(string)] = b
	}
	checkBalancer := func(tag, selector, fallback string) {
		t.Helper()
		b := bals[tag]
		if b == nil {
			t.Fatalf("missing balancer %s", tag)
		}
		if sel := b["selector"].([]any); len(sel) != 1 || sel[0] != selector {
			t.Fatalf("%s selector = %v, want [%s]", tag, sel, selector)
		}
		if fallback == "" {
			if _, ok := b["fallbackTag"]; ok {
				t.Fatalf("%s must not have fallbackTag: %v", tag, b)
			}
		} else if b["fallbackTag"] != fallback {
			t.Fatalf("%s fallbackTag = %v, want %s", tag, b["fallbackTag"], fallback)
		}
	}
	checkBalancer("se-auto", "proxy", "chain-2")
	checkBalancer("se-chain-2", "reserve-1", "chain-3")
	checkBalancer("se-chain-3", "reserve-2", "")

	if len(cfg.Routing.Rules) != 3 {
		t.Fatalf("routing rules = %v", cfg.Routing.Rules)
	}
	if cfg.Routing.Rules[0]["inboundTag"].([]any)[0] != "chain-2-in" || cfg.Routing.Rules[0]["balancerTag"] != "se-chain-2" {
		t.Fatalf("rule[0] = %v", cfg.Routing.Rules[0])
	}
	if cfg.Routing.Rules[1]["inboundTag"].([]any)[0] != "chain-3-in" || cfg.Routing.Rules[1]["balancerTag"] != "se-chain-3" {
		t.Fatalf("rule[1] = %v", cfg.Routing.Rules[1])
	}
	last := cfg.Routing.Rules[2]
	if last["balancerTag"] != "se-auto" || last["outboundTag"] != nil || last["network"] != "tcp,udp" {
		t.Fatalf("final rule = %v", last)
	}

	subjects := cfg.BurstObservatory["subjectSelector"].([]any)
	if !reflect.DeepEqual(subjects, []any{"proxy", "reserve-1", "reserve-2"}) {
		t.Fatalf("subjectSelector = %v", subjects)
	}
	ping := cfg.BurstObservatory["pingConfig"].(map[string]any)
	if ping["destination"] != failoverProbeDestination || ping["interval"] != "60s" || ping["timeout"] != "10s" || ping["sampling"] != float64(1) || ping["httpMethod"] != "HEAD" {
		t.Fatalf("pingConfig = %v", ping)
	}

	// The shared template must not be mutated by building a failover config.
	routing := svc.configJson["routing"].(map[string]any)
	if _, ok := routing["balancers"]; ok {
		t.Fatal("template routing was mutated")
	}
	if _, ok := svc.configJson["burstObservatory"]; ok {
		t.Fatal("template burstObservatory was mutated")
	}
}

func TestBuildFailoverConfigWithoutReserves(t *testing.T) {
	inbound := failoverTestInbound()
	svc := NewSubJsonService("", "", "", "", "", &SubService{showInfo: false, remarkModel: "-ieo", address: "example.org"})
	baseStream := svc.streamData(inbound.StreamSettings)
	delete(baseStream, "externalProxy")
	entry := service.BalancerFailoverEntry{Address: "lb.example.com", Port: 443}
	raw := svc.buildFailoverConfig(inbound, model.Client{ID: "uuid", Email: "u1"}, entry, nil, baseStream, nil, "DE", nil)
	if len(raw) == 0 {
		t.Fatal("empty config")
	}
	var cfg struct {
		Outbounds        []map[string]any `json:"outbounds"`
		Routing          map[string]any   `json:"routing"`
		BurstObservatory map[string]any   `json:"burstObservatory"`
	}
	if err := json.Unmarshal(raw, &cfg); err != nil {
		t.Fatal(err)
	}
	if len(cfg.Outbounds) != 3 || cfg.Outbounds[0]["tag"] != "proxy" || cfg.Outbounds[1]["tag"] != "direct" || cfg.Outbounds[2]["tag"] != "block" {
		t.Fatalf("outbounds = %v", cfg.Outbounds)
	}
	if _, ok := cfg.Routing["balancers"]; ok {
		t.Fatal("unexpected balancers without reserves")
	}
	if cfg.BurstObservatory != nil {
		t.Fatal("unexpected burstObservatory without reserves")
	}
}

// TestFailoverEntriesIntegration exercises the DB-backed pool lookup and direct-reserve address
// resolution. It is skipped unless SHARX_TEST_DB points at a PostgreSQL admin DSN.
func TestFailoverEntriesIntegration(t *testing.T) {
	db := testdb.New(t)
	if err := (&service.SettingService{}).SetMultiNodeMode(true); err != nil {
		t.Fatal(err)
	}
	n1 := &model.Node{Name: "DE-1", Address: "http://10.0.0.1:8080", Enable: true, Status: "online"}
	n2 := &model.Node{Name: "DE-2", Address: "http://10.0.0.2:8080", Enable: true, Status: "online"}
	n3 := &model.Node{Name: "DE-3", Address: "http://10.0.0.3:8080", Enable: true, Status: "online"}
	for _, n := range []*model.Node{n1, n2, n3} {
		if err := db.Create(n).Error; err != nil {
			t.Fatal(err)
		}
	}
	inbound := failoverTestInbound()
	if err := db.Create(inbound).Error; err != nil {
		t.Fatal(err)
	}
	if err := db.Create(&model.InboundNodeMapping{InboundId: inbound.Id, NodeId: n1.Id, IncludeInSubscription: true, SortOrder: 0}).Error; err != nil {
		t.Fatal(err)
	}
	if err := db.Create(&model.InboundNodeMapping{InboundId: inbound.Id, NodeId: n2.Id, IncludeInSubscription: true, PublishedAddress: "edge.example.com", PublishedPort: 9443, SortOrder: 10}).Error; err != nil {
		t.Fatal(err)
	}
	if err := db.Create(&model.InboundNodeMapping{InboundId: inbound.Id, NodeId: n3.Id, IncludeInSubscription: false, SortOrder: 20}).Error; err != nil {
		t.Fatal(err)
	}
	bal := &model.Balancer{Name: "IHOR", Address: "157.228.187.86", Engine: model.BalancerEngineHAProxy, Enable: true}
	if err := db.Create(bal).Error; err != nil {
		t.Fatal(err)
	}
	pool := &model.BalancerPool{BalancerId: bal.Id, InboundId: inbound.Id, ListenPort: 443, Algorithm: model.BalancerAlgoLeastConn, SubEnabled: true, SubMode: model.BalancerSubFailover, AutoMembers: true, Enable: true}
	if err := db.Save(pool).Error; err != nil {
		t.Fatal(err)
	}
	// A second failover pool on another inbound must not leak into this inbound.
	other := failoverTestInbound()
	other.Id = 0
	other.Port = 444
	other.Tag = "inbound-2"
	if err := db.Create(other).Error; err != nil {
		t.Fatal(err)
	}
	if err := db.Create(&model.BalancerPool{BalancerId: bal.Id, InboundId: other.Id, ListenPort: 444, SubEnabled: true, SubMode: model.BalancerSubFailover, AutoMembers: true, Enable: true}).Error; err != nil {
		t.Fatal(err)
	}

	svc := service.BalancerService{}
	entries := svc.FailoverEntries(inbound.Id, inbound.Port)
	if len(entries) != 1 {
		t.Fatalf("failover entries = %v", entries)
	}
	e := entries[0]
	if e.Address != "157.228.187.86" || e.Port != 443 || e.PoolId != pool.Id {
		t.Fatalf("entry = %+v", e)
	}
	if len(e.Members) != 3 {
		t.Fatalf("members = %+v", e.Members)
	}

	subSvc := NewPanelSubService("example.org")
	jsonSvc := NewSubJsonService("", "", "", "", "", subSvc)
	reserves := jsonSvc.failoverReserveRows(inbound, e)
	if len(reserves) != 3 {
		t.Fatalf("reserves = %+v", reserves)
	}
	if reserves[0].Address != "10.0.0.1" || reserves[0].Port != inbound.Port {
		t.Fatalf("reserve[0] = %+v", reserves[0])
	}
	if reserves[1].Address != "edge.example.com" || reserves[1].Port != 9443 {
		t.Fatalf("reserve[1] = %+v", reserves[1])
	}
	if reserves[2].Address != "10.0.0.3" || reserves[2].Port != inbound.Port {
		t.Fatalf("reserve[2] = %+v", reserves[2])
	}
}
