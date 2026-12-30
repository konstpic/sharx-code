package sub

import (
	"encoding/json"
	"reflect"
	"strings"
	"testing"

	"github.com/konstpic/sharx-code/v2/database/model"
	"github.com/konstpic/sharx-code/v2/database/testdb"
	"github.com/konstpic/sharx-code/v2/web/service"
	"gorm.io/gorm"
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

func failoverTestClient() model.Client {
	return model.Client{ID: "11111111-2222-3333-4444-555555555555", Email: "u1"}
}

type failoverDecodedConfig struct {
	Remarks          string           `json:"remarks"`
	Outbounds        []map[string]any `json:"outbounds"`
	Routing          map[string]any   `json:"routing"`
	BurstObservatory map[string]any   `json:"burstObservatory"`
}

func decodeFailoverConfig(t *testing.T, raw []byte) failoverDecodedConfig {
	t.Helper()
	var cfg failoverDecodedConfig
	if err := json.Unmarshal(raw, &cfg); err != nil {
		t.Fatalf("invalid json: %v", err)
	}
	return cfg
}

func outboundTags(cfg failoverDecodedConfig) []string {
	tags := make([]string, 0, len(cfg.Outbounds))
	for _, ob := range cfg.Outbounds {
		tag, _ := ob["tag"].(string)
		tags = append(tags, tag)
	}
	return tags
}

func outboundByTag(cfg failoverDecodedConfig, tag string) map[string]any {
	for _, ob := range cfg.Outbounds {
		if ob["tag"] == tag {
			return ob
		}
	}
	return nil
}

func outboundAddressPort(ob map[string]any) (string, float64) {
	settings, _ := ob["settings"].(map[string]any)
	addr, _ := settings["address"].(string)
	port, _ := settings["port"].(float64)
	return addr, port
}

func balancersByTag(cfg failoverDecodedConfig) map[string]map[string]any {
	out := map[string]map[string]any{}
	raw, _ := cfg.Routing["balancers"].([]any)
	for _, b := range raw {
		if m, ok := b.(map[string]any); ok {
			if tag, _ := m["tag"].(string); tag != "" {
				out[tag] = m
			}
		}
	}
	return out
}

func TestBuildFailoverConfig(t *testing.T) {
	inbound := failoverTestInbound()
	svc := NewSubJsonService("", "", "", "", "", &SubService{showInfo: false, remarkModel: "-ieo", address: "example.org"})
	client := failoverTestClient()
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

	cfg := decodeFailoverConfig(t, raw)
	if cfg.Remarks != "DE" {
		t.Fatalf("remarks = %q", cfg.Remarks)
	}

	tags := outboundTags(cfg)
	wantTags := []string{"proxy", "reserve-1-end", "reserve-2-end", "chain-2", "chain-3", "direct", "block"}
	if !reflect.DeepEqual(tags, wantTags) {
		t.Fatalf("outbound tags = %v, want %v", tags, wantTags)
	}

	checkVLESS := func(tag, address string, port float64) {
		t.Helper()
		ob := outboundByTag(cfg, tag)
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
	checkVLESS("reserve-1-end", "10.0.0.1", 8443)
	checkVLESS("reserve-2-end", "edge.example.com", 9443)

	for tag, inboundTag := range map[string]string{"chain-2": "chain-2-in", "chain-3": "chain-3-in"} {
		ob := outboundByTag(cfg, tag)
		if ob["protocol"] != "loopback" {
			t.Fatalf("%s protocol = %v", tag, ob["protocol"])
		}
		if got := ob["settings"].(map[string]any)["inboundTag"]; got != inboundTag {
			t.Fatalf("%s inboundTag = %v, want %s", tag, got, inboundTag)
		}
	}

	if len(cfg.Routing["balancers"].([]any)) != 3 {
		t.Fatalf("balancers = %v", cfg.Routing["balancers"])
	}
	bals := balancersByTag(cfg)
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
	checkBalancer("se-chain-2", "reserve-1-end", "chain-3")
	checkBalancer("se-chain-3", "reserve-2-end", "")

	rules := cfg.Routing["rules"].([]any)
	if len(rules) != 3 {
		t.Fatalf("routing rules = %v", rules)
	}
	rule0 := rules[0].(map[string]any)
	if rule0["inboundTag"].([]any)[0] != "chain-2-in" || rule0["balancerTag"] != "se-chain-2" {
		t.Fatalf("rule[0] = %v", rule0)
	}
	rule1 := rules[1].(map[string]any)
	if rule1["inboundTag"].([]any)[0] != "chain-3-in" || rule1["balancerTag"] != "se-chain-3" {
		t.Fatalf("rule[1] = %v", rule1)
	}
	last := rules[2].(map[string]any)
	if last["balancerTag"] != "se-auto" || last["outboundTag"] != nil || last["network"] != "tcp,udp" {
		t.Fatalf("final rule = %v", last)
	}

	subjects := cfg.BurstObservatory["subjectSelector"].([]any)
	if !reflect.DeepEqual(subjects, []any{"proxy", "reserve-1-end", "reserve-2-end"}) {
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
	cfg := decodeFailoverConfig(t, raw)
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

// TestFailoverReserveTagsAreUnambiguous guards the 10+ member regression: Xray's
// outbound Manager.Select matches tags by prefix (strings.HasPrefix(tag, selector)),
// so a selector "reserve-1" also matched the outbound tagged "reserve-10". Every
// reserve selector must match exactly one outbound tag.
//
// This is the exact match rule of app/proxyman/outbound.Manager.Select.
func selectByPrefix(selectors []string, tags []string) []string {
	var out []string
	for _, tag := range tags {
		for _, selector := range selectors {
			if strings.HasPrefix(tag, selector) {
				out = append(out, tag)
				break
			}
		}
	}
	return out
}

func TestFailoverReserveTagsAreUnambiguous(t *testing.T) {
	inbound := failoverTestInbound()
	svc := NewSubJsonService("", "", "", "", "", &SubService{showInfo: false, remarkModel: "-ieo", address: "example.org"})
	baseStream := svc.streamData(inbound.StreamSettings)
	delete(baseStream, "externalProxy")
	entry := service.BalancerFailoverEntry{Address: "lb.example.com", Port: 443, Name: "LB", PoolId: 7}
	const n = 12
	reserves := make([]AddressPort, 0, n)
	for i := 1; i <= n; i++ {
		reserves = append(reserves, AddressPort{Address: "10.0.0." + string(rune('0'+i/10)) + string(rune('0'+i%10)), Port: 8443})
	}
	raw := svc.buildFailoverConfig(inbound, failoverTestClient(), entry, reserves, baseStream, nil, "DE", nil)
	if len(raw) == 0 {
		t.Fatal("empty failover config")
	}
	cfg := decodeFailoverConfig(t, raw)
	tags := outboundTags(cfg)

	// Tags are reserve-1-end .. reserve-12-end: no tag is a prefix of another.
	for i := 1; i <= n; i++ {
		want := "reserve-" + itoa(i) + "-end"
		if !contains(tags, want) {
			t.Fatalf("missing outbound tag %q in %v", want, tags)
		}
	}
	if strings.HasPrefix("reserve-10-end", "reserve-1-end") {
		t.Fatal(`"reserve-1-end" must not be a prefix of "reserve-10-end"`)
	}
	if !strings.HasPrefix("reserve-1-end", "reserve-1-end") {
		t.Fatal("selector must match its own tag")
	}

	bals := balancersByTag(cfg)
	if len(bals) != n+1 {
		t.Fatalf("balancers = %d, want %d", len(bals), n+1)
	}
	if got := selectByPrefix([]string{"proxy"}, tags); !reflect.DeepEqual(got, []string{"proxy"}) {
		t.Fatalf("selector proxy matched %v", got)
	}
	for i := 1; i <= n; i++ {
		sel := "reserve-" + itoa(i) + "-end"
		got := selectByPrefix([]string{sel}, tags)
		if !reflect.DeepEqual(got, []string{sel}) {
			t.Fatalf("selector %q matched %v, want exactly [%s]", sel, got, sel)
		}
	}
	// Every reserve has its own balancer with the matching selector.
	for i := 1; i <= n; i++ {
		bal := bals["se-chain-"+itoa(i+1)]
		if bal == nil {
			t.Fatalf("missing balancer se-chain-%d", i+1)
		}
		sel := bal["selector"].([]any)
		if len(sel) != 1 || sel[0] != "reserve-"+itoa(i)+"-end" {
			t.Fatalf("se-chain-%d selector = %v", i+1, sel)
		}
	}
	// The observatory selects the same unambiguous tags.
	subjects := cfg.BurstObservatory["subjectSelector"].([]any)
	if len(subjects) != n+1 || subjects[0] != "proxy" || subjects[n] != "reserve-"+itoa(n)+"-end" {
		t.Fatalf("subjectSelector = %v", subjects)
	}
	// First reserve must be selected first: chain-2 is the fallback of se-auto and
	// its balancer selects reserve-1-end only (the regression: 21/40 went to reserve-10).
	if bals["se-auto"]["fallbackTag"] != "chain-2" {
		t.Fatalf("se-auto = %v", bals["se-auto"])
	}
}

func itoa(n int) string {
	if n == 0 {
		return "0"
	}
	var b []byte
	for n > 0 {
		b = append([]byte{byte('0' + n%10)}, b...)
		n /= 10
	}
	return string(b)
}

func contains(list []string, s string) bool {
	for _, v := range list {
		if v == s {
			return true
		}
	}
	return false
}

// failoverFixture creates the DB objects shared by the integration tests: three
// nodes, an inbound with node bindings (n1 and n2 visible, n3 hidden) and a
// failover pool on a balancer.
type failoverFixture struct {
	db      *gorm.DB
	inbound *model.Inbound
	n1      *model.Node
	n2      *model.Node
	n3      *model.Node
	bal     *model.Balancer
	pool    *model.BalancerPool
}

func newFailoverFixture(t *testing.T) *failoverFixture {
	t.Helper()
	db := testdb.New(t)
	if err := (&service.SettingService{}).SetMultiNodeMode(true); err != nil {
		t.Fatal(err)
	}
	f := &failoverFixture{db: db}
	f.n1 = &model.Node{Name: "DE-1", Address: "http://10.0.0.1:8080", Enable: true, Status: "online"}
	f.n2 = &model.Node{Name: "DE-2", Address: "http://10.0.0.2:8080", Enable: true, Status: "online"}
	f.n3 = &model.Node{Name: "DE-3", Address: "http://10.0.0.3:8080", Enable: true, Status: "online"}
	for _, n := range []*model.Node{f.n1, f.n2, f.n3} {
		if err := db.Create(n).Error; err != nil {
			t.Fatal(err)
		}
	}
	// Id must be left to the sequence: a fixed Id (the helper has Id: 1) collides
	// with the next value of inbounds_id_seq on the second insert (SQLSTATE 23505).
	inbound := failoverTestInbound()
	inbound.Id = 0
	if err := db.Create(inbound).Error; err != nil {
		t.Fatal(err)
	}
	f.inbound = inbound
	f.addMapping(t, f.n1.Id, true, "", 0, 0)
	f.addMapping(t, f.n2.Id, true, "edge.example.com", 9443, 10)
	f.addMapping(t, f.n3.Id, false, "", 0, 20)
	f.bal = &model.Balancer{Name: "IHOR", Address: "157.228.187.86", Engine: model.BalancerEngineHAProxy, Enable: true}
	if err := db.Create(f.bal).Error; err != nil {
		t.Fatal(err)
	}
	f.pool = &model.BalancerPool{BalancerId: f.bal.Id, InboundId: inbound.Id, ListenPort: 443, Algorithm: model.BalancerAlgoLeastConn, SubEnabled: true, SubMode: model.BalancerSubFailover, AutoMembers: true, Enable: true}
	if err := db.Create(f.pool).Error; err != nil {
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
	if err := db.Create(&model.BalancerPool{BalancerId: f.bal.Id, InboundId: other.Id, ListenPort: 444, SubEnabled: true, SubMode: model.BalancerSubFailover, AutoMembers: true, Enable: true}).Error; err != nil {
		t.Fatal(err)
	}
	return f
}

// addMapping creates a node binding. IncludeInSubscription=false is persisted with
// an explicit UPDATE: the column has a database DEFAULT true, so GORM omits the
// zero value on Create and the default would win.
func (f *failoverFixture) addMapping(t *testing.T, nodeId int, include bool, publishedAddress string, publishedPort int, sortOrder int) {
	t.Helper()
	m := &model.InboundNodeMapping{
		InboundId: f.inbound.Id, NodeId: nodeId, IncludeInSubscription: true,
		PublishedAddress: publishedAddress, PublishedPort: publishedPort, SortOrder: sortOrder,
	}
	if err := f.db.Create(m).Error; err != nil {
		t.Fatal(err)
	}
	if !include {
		if err := f.db.Model(&model.InboundNodeMapping{}).Where("id = ?", m.Id).Update("include_in_subscription", false).Error; err != nil {
			t.Fatal(err)
		}
	}
}

func (f *failoverFixture) reloadMapping(t *testing.T, nodeId int) model.InboundNodeMapping {
	t.Helper()
	var m model.InboundNodeMapping
	if err := f.db.Where("inbound_id = ? AND node_id = ?", f.inbound.Id, nodeId).First(&m).Error; err != nil {
		t.Fatal(err)
	}
	return m
}

func TestFailoverEntriesIntegration(t *testing.T) {
	f := newFailoverFixture(t)

	// The hidden binding is explicitly persisted as false.
	if m := f.reloadMapping(t, f.n3.Id); m.IncludeInSubscription {
		t.Fatalf("fixture: n3 include_in_subscription must be false, got %+v", m)
	}

	svc := service.BalancerService{}
	// The inbound-wide lookup still lists both pools (backward compatible API) ...
	entries := svc.FailoverEntries(f.inbound.Id, f.inbound.Port)
	if len(entries) != 1 || entries[0].PoolId != f.pool.Id {
		t.Fatalf("failover entries = %+v", entries)
	}
	// ... while the subscription builder resolves pools one by one from the client's plan.
	if _, ok := svc.FailoverEntryForPool(f.pool.Id, f.inbound.Id+1, f.inbound.Port); ok {
		t.Fatal("pool from a different inbound must not be used")
	}
	e, ok := svc.FailoverEntryForPool(f.pool.Id, f.inbound.Id, f.inbound.Port)
	if !ok {
		t.Fatal("FailoverEntryForPool: not found")
	}
	if e.Address != "157.228.187.86" || e.Port != 443 || e.PoolId != f.pool.Id {
		t.Fatalf("entry = %+v", e)
	}
	if len(e.Members) != 3 {
		t.Fatalf("members = %+v", e.Members)
	}

	subSvc := NewPanelSubService("example.org")
	jsonSvc := NewSubJsonService("", "", "", "", "", subSvc)
	reserves := jsonSvc.failoverReserveRows(f.inbound, f.inbound.Port, e)
	// n3 is hidden (include_in_subscription = false): it must not be published as a reserve.
	if len(reserves) != 2 {
		t.Fatalf("reserves = %+v, want only the two visible nodes", reserves)
	}
	if reserves[0].Address != "10.0.0.1" || reserves[0].Port != f.inbound.Port {
		t.Fatalf("reserve[0] = %+v", reserves[0])
	}
	if reserves[1].Address != "edge.example.com" || reserves[1].Port != 9443 {
		t.Fatalf("reserve[1] = %+v", reserves[1])
	}

	// Legacy mode (bundles off): the subscription plan is the failover pool row;
	// its JSON profile carries the balancer plus the visible reserves only.
	configs := jsonSvc.getConfig(f.inbound, failoverTestClient(), "example.org", map[int]struct{}{})
	if len(configs) != 1 {
		t.Fatalf("configs = %d, want 1", len(configs))
	}
	if strings.Contains(string(configs[0]), "10.0.0.3") {
		t.Fatal("hidden node address leaked into the failover JSON")
	}
	cfg := decodeFailoverConfig(t, configs[0])
	if addr, port := outboundAddressPort(outboundByTag(cfg, "proxy")); addr != "157.228.187.86" || port != 443 {
		t.Fatalf("proxy = %s:%v", addr, port)
	}
	if addr, port := outboundAddressPort(outboundByTag(cfg, "reserve-1-end")); addr != "10.0.0.1" || port != float64(f.inbound.Port) {
		t.Fatalf("reserve-1-end = %s:%v", addr, port)
	}
	if addr, port := outboundAddressPort(outboundByTag(cfg, "reserve-2-end")); addr != "edge.example.com" || port != 9443 {
		t.Fatalf("reserve-2-end = %s:%v", addr, port)
	}
	if outboundByTag(cfg, "reserve-3-end") != nil {
		t.Fatal("unexpected third reserve for the hidden node")
	}

	// Making the node visible again (the explicit opt-in) publishes it as a reserve.
	if err := f.db.Model(&model.InboundNodeMapping{}).Where("inbound_id = ? AND node_id = ?", f.inbound.Id, f.n3.Id).Update("include_in_subscription", true).Error; err != nil {
		t.Fatal(err)
	}
	e, _ = svc.FailoverEntryForPool(f.pool.Id, f.inbound.Id, f.inbound.Port)
	if got := jsonSvc.failoverReserveRows(f.inbound, f.inbound.Port, e); len(got) != 3 {
		t.Fatalf("reserves after opt-in = %+v, want 3", got)
	}
}

// TestFailoverBundleUsesClientPlan covers the bundle-scheme scenarios from the
// review: the failover profile must be driven by the client's subscription plan
// (inbound.SubHosts), never by the inbound's pools as a whole.
func TestFailoverBundleUsesClientPlan(t *testing.T) {
	f := newFailoverFixture(t)
	subSvc := NewPanelSubService("example.org")
	jsonSvc := NewSubJsonService("", "", "", "", "", subSvc)

	poolHost := func(addr string, port int) model.Host {
		poolId := f.pool.Id
		return model.Host{
			Id: 900, Name: "IHOR", Address: addr, Port: port, Enable: true,
			Kind: model.HostKindPool, InboundId: &f.inbound.Id, PoolId: &poolId,
		}
	}
	placementHost := func(id, nodeId int, addr string, port int) model.Host {
		n := nodeId
		return model.Host{
			Id: id, Name: "node", Address: addr, Port: port, Enable: true,
			Kind: model.HostKindPlacement, InboundId: &f.inbound.Id, NodeId: &n,
		}
	}
	customHost := model.Host{
		Id: 950, Name: "custom", Address: "custom.example.org", Enable: true,
		Kind: model.HostKindAddress, InboundId: &f.inbound.Id,
	}

	// Scenario 1: a single custom host in the bundle, no pool host -> the JSON
	// keeps the custom host and does not expose a failover pool outside the plan.
	t.Run("custom host only", func(t *testing.T) {
		in := *f.inbound
		in.SubHostsSet = true
		in.SubHosts = []model.Host{customHost}
		configs := jsonSvc.getConfig(&in, failoverTestClient(), "example.org", map[int]struct{}{})
		if len(configs) != 1 {
			t.Fatalf("configs = %d, want 1 (the custom host)", len(configs))
		}
		body := string(configs[0])
		if strings.Contains(body, "157.228.187.86") {
			t.Fatal("failover pool outside the client's bundle leaked into the JSON")
		}
		if strings.Contains(body, "burstObservatory") || strings.Contains(body, "reserve-1-end") {
			t.Fatal("unexpected failover profile for a custom host")
		}
		cfg := decodeFailoverConfig(t, configs[0])
		if addr, _ := outboundAddressPort(outboundByTag(cfg, "proxy")); addr != "custom.example.org" {
			t.Fatalf("proxy address = %q, want the assigned custom host", addr)
		}
	})

	// Scenario 2: the pool host is in the bundle but none of the pool's nodes are
	// (no placement hosts in the plan) -> a pool with no eligible reserves: the
	// failover profile degrades to the balancer alone.
	t.Run("pool with no eligible reserves", func(t *testing.T) {
		in := *f.inbound
		in.SubHostsSet = true
		in.SubHosts = []model.Host{poolHost("157.228.187.86", 443)}
		configs := jsonSvc.getConfig(&in, failoverTestClient(), "example.org", map[int]struct{}{})
		if len(configs) != 1 {
			t.Fatalf("configs = %d, want 1", len(configs))
		}
		cfg := decodeFailoverConfig(t, configs[0])
		tags := outboundTags(cfg)
		if !reflect.DeepEqual(tags, []string{"proxy", "direct", "block"}) {
			t.Fatalf("outbound tags = %v, want the balancer only", tags)
		}
		if addr, port := outboundAddressPort(outboundByTag(cfg, "proxy")); addr != "157.228.187.86" || port != 443 {
			t.Fatalf("proxy = %s:%v", addr, port)
		}
		if _, ok := cfg.Routing["balancers"]; ok {
			t.Fatal("unexpected balancers without eligible reserves")
		}
		if cfg.BurstObservatory != nil {
			t.Fatal("unexpected burstObservatory without eligible reserves")
		}
		for _, tag := range tags {
			if strings.HasPrefix(tag, "reserve-") {
				t.Fatalf("unexpected reserve outbound %q", tag)
			}
		}
	})

	// Scenario 3: pool host + node placement hosts + custom host in one bundle.
	// The pool expands in place into the failover profile, reserves come from the
	// plan's placement hosts, and the custom host keeps its own config and order.
	t.Run("pool host with plan nodes keeps order", func(t *testing.T) {
		in := *f.inbound
		in.SubHostsSet = true
		in.SubHosts = []model.Host{
			poolHost("157.228.187.86", 443),
			placementHost(901, f.n1.Id, "198.51.100.11", 8443),
			placementHost(902, f.n2.Id, "edge.example.org", 9443),
			customHost,
		}
		// Bundle mode is explicit: the pool host expands to the failover profile in
		// place, the plan's other hosts (the two node placement hosts and the
		// custom host) keep their own configs and their relative order.
		configs := jsonSvc.getConfig(&in, failoverTestClient(), "example.org", map[int]struct{}{})
		if len(configs) != 4 {
			t.Fatalf("configs = %d, want 4 (failover pool + 2 planned nodes + custom host)", len(configs))
		}
		cfg := decodeFailoverConfig(t, configs[0])
		if addr, port := outboundAddressPort(outboundByTag(cfg, "proxy")); addr != "157.228.187.86" || port != 443 {
			t.Fatalf("proxy = %s:%v", addr, port)
		}
		if addr, port := outboundAddressPort(outboundByTag(cfg, "reserve-1-end")); addr != "198.51.100.11" || port != 8443 {
			t.Fatalf("reserve-1-end = %s:%v", addr, port)
		}
		if addr, port := outboundAddressPort(outboundByTag(cfg, "reserve-2-end")); addr != "edge.example.org" || port != 9443 {
			t.Fatalf("reserve-2-end = %s:%v", addr, port)
		}
		if outboundByTag(cfg, "reserve-3-end") != nil {
			t.Fatal("unexpected third reserve")
		}
		if _, ok := cfg.Routing["balancers"]; !ok {
			t.Fatal("missing routing balancers")
		}
		// The remaining hosts keep their own configs, in plan order.
		for i, wantAddr := range []string{"198.51.100.11", "edge.example.org", "custom.example.org"} {
			other := decodeFailoverConfig(t, configs[i+1])
			if addr, _ := outboundAddressPort(outboundByTag(other, "proxy")); addr != wantAddr {
				t.Fatalf("config[%d] proxy = %q, want %s", i+1, addr, wantAddr)
			}
			if _, ok := other.Routing["balancers"]; ok {
				t.Fatalf("config[%d] must stay a plain single-outbound profile", i+1)
			}
		}
	})

	// A visible node binding alone is not enough in bundle mode: only nodes the
	// client's plan delivers (placement hosts above) qualify as reserves.
	t.Run("binding visibility does not override the bundle", func(t *testing.T) {
		in := *f.inbound
		in.SubHostsSet = true
		in.SubHosts = []model.Host{
			poolHost("157.228.187.86", 443),
			placementHost(901, f.n2.Id, "edge.example.org", 9443),
		}
		configs := jsonSvc.getConfig(&in, failoverTestClient(), "example.org", map[int]struct{}{})
		if len(configs) != 2 {
			t.Fatalf("configs = %d, want 2 (failover pool + the planned node)", len(configs))
		}
		cfg := decodeFailoverConfig(t, configs[0])
		if outboundByTag(cfg, "reserve-1-end") == nil || outboundByTag(cfg, "reserve-2-end") != nil {
			t.Fatalf("reserve outbounds = %v, want only the planned node", outboundTags(cfg))
		}
		if stringContainsAddress(cfg, "10.0.0.1") || stringContainsAddress(cfg, "10.0.0.3") {
			t.Fatal("node address outside the bundle leaked as a reserve")
		}
	})
}

func stringContainsAddress(cfg failoverDecodedConfig, addr string) bool {
	for _, ob := range cfg.Outbounds {
		if strings.HasPrefix(ob["tag"].(string), "reserve-") {
			if a, _ := outboundAddressPort(ob); a == addr {
				return true
			}
		}
	}
	return false
}

// TestFailoverMixedModeKeepsOtherPools covers the review scenario "bundles off,
// one failover pool plus one append pool": the failover entry expands in place
// and the appended endpoint keeps its own config and its position.
func TestFailoverMixedModeKeepsOtherPools(t *testing.T) {
	f := newFailoverFixture(t)
	bal2 := &model.Balancer{Name: "APPEND", Address: "203.0.113.7", Engine: model.BalancerEngineHAProxy, Enable: true}
	if err := f.db.Create(bal2).Error; err != nil {
		t.Fatal(err)
	}
	appendPool := &model.BalancerPool{BalancerId: bal2.Id, InboundId: f.inbound.Id, ListenPort: 0, Algorithm: model.BalancerAlgoRoundRobin, SubEnabled: true, SubMode: model.BalancerSubAppend, AutoMembers: true, Enable: true}
	if err := f.db.Create(appendPool).Error; err != nil {
		t.Fatal(err)
	}

	subSvc := NewPanelSubService("example.org")
	jsonSvc := NewSubJsonService("", "", "", "", "", subSvc)
	configs := jsonSvc.getConfig(f.inbound, failoverTestClient(), "example.org", map[int]struct{}{})
	if len(configs) != 2 {
		t.Fatalf("configs = %d, want 2 (failover pool + append pool)", len(configs))
	}
	first := decodeFailoverConfig(t, configs[0])
	if _, ok := first.Routing["balancers"]; !ok {
		t.Fatal("first config is not the failover profile")
	}
	if addr, port := outboundAddressPort(outboundByTag(first, "proxy")); addr != "157.228.187.86" || port != 443 {
		t.Fatalf("first proxy = %s:%v", addr, port)
	}
	if outboundByTag(first, "reserve-1-end") == nil {
		t.Fatal("first config has no reserves")
	}
	second := decodeFailoverConfig(t, configs[1])
	if addr, port := outboundAddressPort(outboundByTag(second, "proxy")); addr != "203.0.113.7" || port != float64(f.inbound.Port) {
		t.Fatalf("second proxy = %s:%v", addr, port)
	}
	if _, ok := second.Routing["balancers"]; ok {
		t.Fatal("append pool must keep a plain single-outbound config")
	}
	if len(second.Outbounds) != 3 {
		t.Fatalf("append pool outbounds = %v", outboundTags(second))
	}
}

// TestFailoverProbeDuration guards the observatory overrides: Xray parses the
// probe interval and timeout with time.ParseDuration, so a stored value without
// a unit (e.g. "60") must fall back to the built-in default instead of reaching
// the generated config.
func TestFailoverProbeDuration(t *testing.T) {
	if got := failoverProbeDuration("30s", failoverObservatoryInterval); got != "30s" {
		t.Fatalf("valid duration = %q, want 30s", got)
	}
	if got := failoverProbeDuration("1m30s", failoverObservatoryTimeout); got != "1m30s" {
		t.Fatalf("valid duration = %q, want 1m30s", got)
	}
	for _, bad := range []string{"", "60", "10", "abc", "60 seconds", "-10s", "0", "0s"} {
		if got := failoverProbeDuration(bad, failoverObservatoryInterval); got != failoverObservatoryInterval {
			t.Fatalf("invalid duration %q -> %q, want default %q", bad, got, failoverObservatoryInterval)
		}
	}
}

// TestFailoverProbeOverridesFromSettings covers the configurable probe: the
// subJsonFailoverProbe* settings override destination/interval/timeout, and an
// invalid stored duration falls back to the default.
func TestFailoverProbeOverridesFromSettings(t *testing.T) {
	db := testdb.New(t)
	set := func(key, value string) {
		t.Helper()
		if err := db.Model(&model.Setting{}).Where("key = ?", key).Updates(map[string]any{"value": value}).Error; err != nil {
			t.Fatal(err)
		}
		var n int64
		db.Model(&model.Setting{}).Where("key = ?", key).Count(&n)
		if n == 0 {
			if err := db.Create(&model.Setting{Key: key, Value: value}).Error; err != nil {
				t.Fatal(err)
			}
		}
	}
	set("subJsonFailoverProbeDestination", "https://probe.example.com/204")
	set("subJsonFailoverProbeInterval", "30s")
	set("subJsonFailoverProbeTimeout", "5s")

	inbound := failoverTestInbound()
	svc := NewSubJsonService("", "", "", "", "", NewPanelSubService("example.org"))
	baseStream := svc.streamData(inbound.StreamSettings)
	delete(baseStream, "externalProxy")
	entry := service.BalancerFailoverEntry{Address: "lb.example.com", Port: 443, Name: "LB", PoolId: 7}
	raw := svc.buildFailoverConfig(inbound, failoverTestClient(), entry, []AddressPort{{Address: "10.0.0.1", Port: 8443}}, baseStream, nil, "DE", nil)
	cfg := decodeFailoverConfig(t, raw)
	ping := cfg.BurstObservatory["pingConfig"].(map[string]any)
	if ping["destination"] != "https://probe.example.com/204" || ping["interval"] != "30s" || ping["timeout"] != "5s" {
		t.Fatalf("pingConfig = %v", ping)
	}

	// A stored value without a unit must not break the generated config.
	set("subJsonFailoverProbeInterval", "60")
	set("subJsonFailoverProbeTimeout", "10")
	raw = svc.buildFailoverConfig(inbound, failoverTestClient(), entry, []AddressPort{{Address: "10.0.0.1", Port: 8443}}, baseStream, nil, "DE", nil)
	cfg = decodeFailoverConfig(t, raw)
	ping = cfg.BurstObservatory["pingConfig"].(map[string]any)
	if ping["interval"] != failoverObservatoryInterval || ping["timeout"] != failoverObservatoryTimeout {
		t.Fatalf("invalid stored duration must fall back to defaults, pingConfig = %v", ping)
	}
	if ping["destination"] != "https://probe.example.com/204" {
		t.Fatalf("destination should still be the override, pingConfig = %v", ping)
	}

	// Older panels allowed arbitrary destination strings.
	set("subJsonFailoverProbeDestination", "file:///invalid")
	raw = svc.buildFailoverConfig(inbound, failoverTestClient(), entry, []AddressPort{{Address: "10.0.0.1", Port: 8443}}, baseStream, nil, "DE", nil)
	ping = decodeFailoverConfig(t, raw).BurstObservatory["pingConfig"].(map[string]any)
	if ping["destination"] != failoverProbeDestination {
		t.Fatal("invalid persisted probe destination reached the client")
	}
}

// TestFailoverGetConfigCopiesInbound guards sharing one inbound pointer between
// the clients of a subscription: getConfig must not mutate the caller's inbound
// (Port/Listen), otherwise the next client's failover reserves default to the
// previous client's last endpoint port.
func TestFailoverGetConfigCopiesInbound(t *testing.T) {
	f := newFailoverFixture(t)
	// Append pool on a different listen port (9443) — the ordinary endpoint loop
	// assigns the endpoint port to inbound.Port while rendering it.
	bal2 := &model.Balancer{Name: "APPEND", Address: "203.0.113.7", Engine: model.BalancerEngineHAProxy, Enable: true}
	if err := f.db.Create(bal2).Error; err != nil {
		t.Fatal(err)
	}
	appendPool := &model.BalancerPool{BalancerId: bal2.Id, InboundId: f.inbound.Id, ListenPort: 9443, Algorithm: model.BalancerAlgoRoundRobin, SubEnabled: true, SubMode: model.BalancerSubAppend, AutoMembers: true, Enable: true}
	if err := f.db.Create(appendPool).Error; err != nil {
		t.Fatal(err)
	}
	jsonSvc := NewSubJsonService("", "", "", "", "", NewPanelSubService("example.org"))
	portBefore := f.inbound.Port

	first := jsonSvc.getConfig(f.inbound, failoverTestClient(), "example.org", map[int]struct{}{})
	if f.inbound.Port != portBefore {
		t.Fatalf("getConfig mutated the caller's inbound.Port: %d -> %d", portBefore, f.inbound.Port)
	}
	second := jsonSvc.getConfig(f.inbound, failoverTestClient(), "example.org", map[int]struct{}{})
	for i, cfgs := range [][]byte{first[0], second[0]} {
		cfg := decodeFailoverConfig(t, cfgs)
		if addr, port := outboundAddressPort(outboundByTag(cfg, "reserve-1-end")); addr != "10.0.0.1" || port != float64(portBefore) {
			t.Fatalf("run %d: reserve-1-end = %s:%v, want 10.0.0.1:%d (must not inherit the append endpoint port)", i+1, addr, port, portBefore)
		}
		if addr, port := outboundAddressPort(outboundByTag(cfg, "proxy")); addr != "157.228.187.86" || port != 443 {
			t.Fatalf("run %d: proxy = %s:%v, want 157.228.187.86:443", i+1, addr, port)
		}
	}
}

func TestFailoverExternalProxy(t *testing.T) {
	f := newFailoverFixture(t)
	s := NewPanelSubService("panel.example.org")
	s.remarkModel = "-pr"
	j := NewSubJsonService("", "", "", "", "", s)
	in := *f.inbound
	in.StreamSettings = strings.Replace(in.StreamSettings, "{", `{"externalProxy":[
		{"dest":"cdn.example.org","port":9443,"forceTls":"none","remark":"CDN"},
		{"dest":"cdn2.example.org","port":443,"forceTls":"same","remark":"CDN2"}],`, 1)
	check := func(t *testing.T, wantPool, wantReserve string) {
		t.Helper()
		configs := j.getConfig(&in, failoverTestClient(), "panel.example.org", map[int]struct{}{})
		want := []string{"cdn.example.org", "cdn2.example.org"}
		if wantPool != "" {
			want = append(want, wantPool)
		}
		if len(configs) != len(want) {
			t.Fatalf("got %d profiles, want %v", len(configs), want)
		}
		for i, addr := range want {
			cfg := decodeFailoverConfig(t, configs[i])
			primary := outboundByTag(cfg, "proxy")
			if got, _ := outboundAddressPort(primary); got != addr {
				t.Fatalf("profile %d primary %q, want %q", i, got, addr)
			}
			security := primary["streamSettings"].(map[string]any)["security"]
			if i == 0 && security != "none" || i > 0 && security != "reality" {
				t.Fatalf("unexpected security for %s: %v", addr, security)
			}
			if i < 2 {
				if !strings.HasPrefix(cfg.Remarks, addr+"-") {
					t.Fatalf("CDN remark contains the wrong host: %q", cfg.Remarks)
				}
				if cfg.BurstObservatory != nil {
					t.Fatal("external proxy unexpectedly acquired reserves")
				}
				continue
			}
			if got, _ := outboundAddressPort(outboundByTag(cfg, "reserve-1-end")); got != wantReserve {
				t.Fatalf("first reserve %q, want %q", got, wantReserve)
			}
			if in.SubHostsSet && (outboundByTag(cfg, "reserve-2-end") != nil || cfg.Remarks != "pool.example.org-7443") {
				t.Fatalf("unexpected bundle tags or remark: %v %q", outboundTags(cfg), cfg.Remarks)
			}
		}
	}
	check(t, f.bal.Address, "10.0.0.1")
	in.SubHostsSet = true
	in.SubHosts = []model.Host{{Kind: model.HostKindPlacement, NodeId: &f.n2.Id, Address: "visible.example.org", Enable: true}}
	check(t, "", "")
	in.SubHosts = append(in.SubHosts, model.Host{Kind: model.HostKindPool, PoolId: &f.pool.Id, Address: "pool.example.org", Port: 7443, Enable: true})
	check(t, "pool.example.org", "visible.example.org")
	if err := f.db.Model(f.pool).Update("sub_mode", model.BalancerSubReplace).Error; err != nil {
		t.Fatal(err)
	}
	check(t, "", "")
	in.SubHostsSet = false
	check(t, "", "")
}

func TestFailoverBundleLinksHideOnlyReserveMembers(t *testing.T) {
	f := newFailoverFixture(t)
	s := NewPanelSubService("panel.example.org")
	in := *f.inbound
	in.SubHostsSet = true
	in.SubHosts = []model.Host{
		{Kind: model.HostKindPlacement, NodeId: &f.n1.Id, Address: "reserve.example.org", Enable: true},
		{Kind: model.HostKindPool, PoolId: &f.pool.Id, Address: "pool.example.org", Port: 443, Enable: true},
		{Kind: model.HostKindAddress, Address: "custom.example.org", Enable: true},
		{Kind: model.HostKindPlacement, NodeId: &f.n2.Id, Address: "other.example.org", Enable: true},
	}
	// The second node has its own placement in the bundle, but is not a pool member.
	if err := f.db.Model(f.pool).Update("auto_members", false).Error; err != nil {
		t.Fatal(err)
	}
	if err := f.db.Create(&model.BalancerPoolMember{PoolId: f.pool.Id, NodeId: f.n1.Id, Weight: 1, Enable: true}).Error; err != nil {
		t.Fatal(err)
	}
	client := failoverTestClient()
	check := func(want ...string) {
		t.Helper()
		links := s.genVlessLinkWithClient(&in, &model.ClientEntity{UUID: client.ID, Name: client.Email})
		lines := strings.Split(links, "\n")
		if len(lines) != len(want) {
			t.Fatalf("got %d links, want %v", len(lines), want)
		}
		for i, addr := range want {
			if !strings.Contains(lines[i], "@"+addr+":") {
				t.Fatalf("expected link for %s at position %d", addr, i)
			}
		}
	}
	check("pool.example.org", "custom.example.org", "other.example.org")
	_, first := s.getAddressesForInbound(&in)
	if first == nil || first.Address != "pool.example.org" {
		t.Fatal("link overrides still reference the hidden placement")
	}
	cfgs := NewSubJsonService("", "", "", "", "", s).getConfig(&in, client, "panel.example.org", map[int]struct{}{})
	if len(cfgs) != 4 || outboundByTag(decodeFailoverConfig(t, cfgs[1]), "reserve-1-end") == nil {
		t.Fatal("filtering links must not change the JSON plan")
	}
	// The listener can change later. Suppress the broken failover chain without
	// turning its reserves into standalone links.
	if err := f.db.Model(f.inbound).Update("stream_settings", `{"acceptProxyProtocol":true}`).Error; err != nil {
		t.Fatal(err)
	}
	check("pool.example.org", "custom.example.org", "other.example.org")
	if err := f.db.Model(f.pool).Update("sub_mode", model.BalancerSubAppend).Error; err != nil {
		t.Fatal(err)
	}
	check("reserve.example.org", "pool.example.org", "custom.example.org", "other.example.org")
}

func TestFailoverRequiresDirectListener(t *testing.T) {
	f := newFailoverFixture(t)
	svc := service.BalancerService{}
	j := NewSubJsonService("", "", "", "", "", NewPanelSubService("panel.example.org"))
	// The pool's outgoing header flag alone does not determine whether the
	// inbound listener requires a PROXY header from a direct client.
	if err := f.db.Model(f.pool).Update("proxy_protocol", true).Error; err != nil {
		t.Fatal(err)
	}
	if _, ok := svc.FailoverEntryForPool(f.pool.Id, f.inbound.Id, f.inbound.Port); !ok {
		t.Fatal("listener allows direct connections")
	}
	if err := f.db.Model(f.pool).Update("proxy_protocol", false).Error; err != nil {
		t.Fatal(err)
	}
	for name, settings := range map[string]string{
		"panel":     `{"network":"tcp","acceptProxyProtocol":true}`,
		"legacy":    `{"network":"tcp","tcpSettings":{"acceptProxyProtocol":true}}`,
		"socket":    `{"network":"xhttp","sockopt":{"acceptProxyProtocol":true}}`,
		"raw":       `{"network":"raw","rawSettings":{"acceptProxyProtocol":true}}`,
		"websocket": `{"network":"ws","wsSettings":{"acceptProxyProtocol":true}}`,
		"upgrade":   `{"network":"httpupgrade","httpupgradeSettings":{"acceptProxyProtocol":true}}`,
	} {
		t.Run(name, func(t *testing.T) {
			if err := f.db.Model(f.inbound).Update("stream_settings", settings).Error; err != nil {
				t.Fatal(err)
			}
			if _, ok := svc.FailoverEntryForPool(f.pool.Id, f.inbound.Id, f.inbound.Port); ok {
				t.Fatal("existing pool still offers direct reserves")
			}
			if entries := svc.FailoverEntries(f.inbound.Id, f.inbound.Port); len(entries) != 0 {
				t.Fatal("external proxy path still offers direct reserves")
			}
			configs := j.getConfig(f.inbound, failoverTestClient(), "panel.example.org", map[int]struct{}{})
			if len(configs) != 1 {
				t.Fatalf("want only the balancer, got %d profiles", len(configs))
			}
			cfg := decodeFailoverConfig(t, configs[0])
			addr, _ := outboundAddressPort(outboundByTag(cfg, "proxy"))
			if addr != f.bal.Address || cfg.BurstObservatory != nil || outboundByTag(cfg, "reserve-1-end") != nil {
				t.Fatalf("unexpected profile %q, tags %v", addr, outboundTags(cfg))
			}
			for _, id := range []int{0, f.pool.Id} {
				request := *f.pool
				request.Id = id
				request.ListenPort = 7443
				if _, err := svc.SavePool(&request, nil); err == nil || !strings.Contains(err.Error(), "PROXY protocol") {
					t.Fatalf("pool %d should reject a required PROXY header, got %v", id, err)
				}
			}
		})
	}
}

func TestFailoverRejectsPoolReassignment(t *testing.T) {
	f := newFailoverFixture(t)
	if err := f.db.Model(f.inbound).Update("protocol", "http").Error; err != nil {
		t.Fatal(err)
	}
	if err := f.db.Model(f.pool).Update("sub_mode", model.BalancerSubReplace).Error; err != nil {
		t.Fatal(err)
	}
	var other model.Inbound
	if err := f.db.Where("tag = ?", "inbound-2").First(&other).Error; err != nil {
		t.Fatal(err)
	}
	m := model.BalancerPoolMember{PoolId: f.pool.Id, NodeId: f.n1.Id, Weight: 1, Enable: true}
	if err := f.db.Create(&m).Error; err != nil {
		t.Fatal(err)
	}
	svc := service.BalancerService{}
	request := *f.pool
	request.InboundId = other.Id
	request.SubMode = model.BalancerSubFailover
	request.ListenPort = 7443
	if _, err := svc.SavePool(&request, []model.BalancerPoolMember{}); err == nil || !strings.Contains(err.Error(), "inbound") {
		t.Fatalf("expected inbound mismatch, got %v", err)
	}
	var saved model.BalancerPool
	if err := f.db.First(&saved, f.pool.Id).Error; err != nil {
		t.Fatal(err)
	}
	if saved.SubMode != model.BalancerSubReplace || saved.ListenPort != 443 || saved.InboundId != f.inbound.Id {
		t.Fatal("rejected update modified the pool")
	}
	if err := f.db.First(&model.BalancerPoolMember{}, m.Id).Error; err != nil {
		t.Fatalf("rejected update removed a member: %v", err)
	}
}
