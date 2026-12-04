package service

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/konstpic/sharx-code/v2/database/model"
	"github.com/konstpic/sharx-code/v2/database/testdb"
	"github.com/konstpic/sharx-code/v2/xray"
	"gorm.io/gorm"
)

const idleFixtureConfig = `{
 "outbounds":[{"protocol":"freedom","tag":"direct"}],
 "other":{"connIdle":9,"value":9007199254740993}, "policy" : { "levels":{"1":{"connIdle":123}, "0" : { "statsUserUplink":true, "connIdle" : 2 } } }
}`

func TestAssistantIdlePolicyExactPatch(t *testing.T) {
	raw, e := replaceIdle(idleFixtureConfig, 2, 60)
	if e != nil || raw != strings.Replace(idleFixtureConfig, `"connIdle" : 2`, `"connIdle" : 60`, 1) {
		t.Fatal(raw, e)
	}
	// The production worker restarts a running Xray only when this canonical
	// comparison changes. A numeric policy change must trigger that branch.
	var previous, next xray.Config
	if json.Unmarshal([]byte(idleFixtureConfig), &previous) != nil || json.Unmarshal([]byte(raw), &next) != nil || previous.EqualCanonical(&next) {
		t.Fatal("worker canonical comparison skipped the changed idle policy")
	}
	for _, raw := range []string{`{"policy":{"levels":{"0":{"connIdle":1,"connIdle":2}}}}`, `{"policy":{"levels":{"0":{"connIdle":"2"}}}}`, `{"policy":{"levels":{"0":{"ConnIdle":1,"connIdle":2}}}}`, `{"policy":{"levels":{"0":{"connIdle":2.5}}}}`, `{"policy":{"levels":{"1":{"connIdle":2}}}}`} {
		if _, ok := idleSeconds(raw); ok {
			t.Fatal("ambiguous or invalid input accepted", raw)
		}
	}
	cl := model.ClientEntity{Name: "test", UUID: "assigned"}
	for _, tc := range []struct {
		settings string
		ok       bool
	}{
		{`{"clients":[{"email":"test","id":"assigned"}]}`, true},
		{`{"clients":[{"email":"test","id":"assigned","level":0}]}`, true},
		{`{"clients":[{"email":"test","id":"assigned","level":1}]}`, false},
		{`{"clients":[{"email":"test","id":"someone-else"}]}`, false},
		{`{"clients":[{"email":"test","id":"assigned","level":null}]}`, false},
		{`{"clients":[{"email":"test","id":"assigned"},{"email":"test","id":"assigned"}]}`, false},
	} {
		if got := idleClientLevelZero(json.RawMessage(tc.settings), cl, model.VLESS); got != tc.ok {
			t.Fatal(tc, got)
		}
	}
}

type idlePolicyFixture struct {
	db                    *gorm.DB
	s                     AssistantStep
	p                     model.XrayCoreConfigProfile
	ib                    model.Inbound
	c                     model.ClientEntity
	n                     model.Node
	mu                    sync.Mutex
	pushed                []int
	failNew, failRollback atomic.Bool
	unknownRuntime        atomic.Bool
	staleNew              atomic.Bool
	actual                atomic.Int32
}

func seedIdlePolicy(t *testing.T) *idlePolicyFixture {
	t.Helper()
	f := &idlePolicyFixture{db: testdb.New(t)}
	if e := (&SettingService{}).setBool("multiNodeMode", true); e != nil {
		t.Fatal(e)
	}
	save := func(v any) {
		t.Helper()
		if e := f.db.Create(v).Error; e != nil {
			t.Fatal(e)
		}
	}
	save(&model.PanelPairing{Id: 1, AuthSecret: "fixture-local-worker-pairing"})
	f.actual.Store(2)
	api := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !strings.HasPrefix(r.Header.Get("Authorization"), "Bearer ") {
			t.Error("missing native auth header")
		}
		switch r.URL.Path {
		case "/api/v1/status":
			if f.unknownRuntime.Load() {
				fmt.Fprint(w, `{"running":true}`)
			} else {
				fmt.Fprintf(w, `{"running":true,"xrayLevelZeroConnIdleSeconds":%d}`, f.actual.Load())
			}
		case "/api/v1/apply-config":
			if r.Method != "POST" {
				t.Errorf("method %s", r.Method)
			}
			var env struct {
				Config                                json.RawMessage
				CoreProfileHash, ExpectedConfigSha256 string
				ForceReload                           bool
				Telemt, AmneziaWG, UDPHopNat          json.RawMessage
			}
			if e := json.NewDecoder(r.Body).Decode(&env); e != nil || env.ForceReload || len(env.Telemt)+len(env.AmneziaWG)+len(env.UDPHopNat) > 0 {
				t.Error("invalid native envelope")
				w.WriteHeader(400)
				return
			}
			n, ok := idleSeconds(string(env.Config))
			if !ok || !slices.Contains([]int{2, 60}, n) {
				t.Error("unexpected generated value")
				w.WriteHeader(400)
				return
			}
			f.mu.Lock()
			f.pushed = append(f.pushed, n)
			f.mu.Unlock()
			h := coreConfigContentHash(string(env.Config))
			bad := n == 60 && f.failNew.Load() || n == 2 && f.failRollback.Load()
			if !bad && !(n == 60 && f.staleNew.Load()) {
				f.actual.Store(int32(n))
			}
			_ = json.NewEncoder(w).Encode(map[string]any{"coreProfileHash": env.CoreProfileHash, "configSha256": h, "configSha256Match": h == env.ExpectedConfigSha256 && !bad, "xrayRunning": true})
		default:
			t.Error("unexpected worker route", r.URL.Path)
			w.WriteHeader(404)
		}
	}))
	t.Cleanup(api.Close)
	f.n = model.Node{Address: api.URL, Name: "test worker", Enable: true}
	save(&f.n)
	f.p = model.XrayCoreConfigProfile{UserId: 7, Name: "Dedicated", ConfigJson: idleFixtureConfig}
	save(&f.p)
	save(&model.ProfileNodeMapping{ProfileId: f.p.Id, NodeId: f.n.Id})
	f.ib = model.Inbound{UserId: 7, Remark: "test", Protocol: model.VLESS, Tag: "idle-policy", Port: 44901, Enable: true, Settings: `{"encryption":"none"}`, StreamSettings: `{"network":"tcp","security":"none"}`}
	save(&f.ib)
	f.c = model.ClientEntity{UserId: 7, Name: "test", Enable: true, UUID: "eb47f0d7-1320-4c13-8652-1749caed8bf4"}
	save(&f.c)
	save(&model.InboundNodeMapping{InboundId: f.ib.Id, NodeId: f.n.Id})
	save(&model.ClientInboundMapping{ClientId: f.c.Id, InboundId: f.ib.Id})
	f.s = AssistantStep{NodeID: f.n.Id, ClientID: f.c.Id, InboundID: f.ib.Id}
	return f
}

func (f *idlePolicyFixture) read(t *testing.T) string {
	t.Helper()
	var p model.XrayCoreConfigProfile
	if e := f.db.First(&p, f.p.Id).Error; e != nil {
		t.Fatal(e)
	}
	return p.ConfigJson
}
func (f *idlePolicyFixture) candidate(t *testing.T) *assistantIdlePolicyCandidate {
	t.Helper()
	c, e := discoverIdlePolicy(context.Background(), 7, f.s)
	if e != nil || c == nil || c.Before != 2 || c.After != 60 || c.ProfileID != f.p.Id {
		t.Fatal(c, e)
	}
	return c
}

func TestAssistantIdlePolicyDiscoveryScope(t *testing.T) {
	f := seedIdlePolicy(t)
	_ = f.candidate(t)
	checkNil := func(owner int) {
		t.Helper()
		c, e := discoverIdlePolicy(context.Background(), owner, f.s)
		if e != nil || c != nil {
			t.Fatalf("out-of-scope %v %v", c, e)
		}
	}
	checkNil(8)
	for _, change := range []struct {
		obj     any
		key     string
		on, off any
	}{
		{&f.p, "is_default", true, false}, {&f.n, "enable", false, true}, {&f.c, "enable", false, true}, {&f.ib, "enable", false, true},
		{&f.c, "expiry_time", time.Now().Add(-time.Hour).UnixMilli(), int64(0)},
		{&f.ib, "stream_settings", `{"network":"ws","security":"none"}`, f.ib.StreamSettings},
		{&f.p, "config_json", strings.Replace(idleFixtureConfig, `"connIdle" : 2`, `"connIdle" : 17`, 1), idleFixtureConfig},
	} {
		if e := f.db.Model(change.obj).Update(change.key, change.on).Error; e != nil {
			t.Fatal(e)
		}
		checkNil(7)
		if e := f.db.Model(change.obj).Update(change.key, change.off).Error; e != nil {
			t.Fatal(e)
		}
	}
	n := model.Node{Name: "other", Address: "http://127.0.0.1:2", Enable: true}
	if e := f.db.Create(&n).Error; e != nil {
		t.Fatal(e)
	}
	m := model.ProfileNodeMapping{ProfileId: f.p.Id, NodeId: n.Id}
	if e := f.db.Create(&m).Error; e != nil {
		t.Fatal(e)
	}
	checkNil(7)
	if e := f.db.Delete(&m).Error; e != nil {
		t.Fatal(e)
	}
	other := model.XrayCoreConfigProfile{UserId: 7, Name: "ambiguous", ConfigJson: idleFixtureConfig}
	if e := f.db.Create(&other).Error; e != nil {
		t.Fatal(e)
	}
	m = model.ProfileNodeMapping{ProfileId: other.Id, NodeId: f.n.Id}
	if e := f.db.Create(&m).Error; e != nil {
		t.Fatal(e)
	}
	checkNil(7)
	if e := f.db.Delete(&m).Error; e != nil {
		t.Fatal(e)
	}
	ib := model.Inbound{UserId: 8, Tag: "foreign", Port: 44903, Enable: true, Protocol: model.VLESS}
	if e := f.db.Create(&ib).Error; e != nil {
		t.Fatal(e)
	}
	if e := f.db.Create(&model.InboundNodeMapping{InboundId: ib.Id, NodeId: f.n.Id}).Error; e != nil {
		t.Fatal(e)
	}
	checkNil(7)
	if len(f.pushed) != 0 {
		t.Fatal("read-only discovery pushed a config")
	}
}

func TestAssistantIdlePolicyConfirmedApplyAndRollback(t *testing.T) {
	for _, tc := range []string{"success", "repeat failed", "push failed", "stale runtime after ACK", "old worker", "initial runtime differs", "rollback unacknowledged", "operator edit before confirm", "operator edit during verify"} {
		t.Run(tc, func(t *testing.T) {
			f := seedIdlePolicy(t)
			ctx := context.Background()
			c := f.candidate(t)
			altered := strings.Replace(idleFixtureConfig, `"other":`, `"operator":`, 1)
			if tc == "operator edit before confirm" {
				if e := f.db.Model(&f.p).Update("config_json", altered).Error; e != nil {
					t.Fatal(e)
				}
			}
			f.staleNew.Store(tc == "stale runtime after ACK")
			f.unknownRuntime.Store(tc == "old worker")
			if tc == "initial runtime differs" {
				f.actual.Store(90)
			}
			f.failNew.Store(tc == "push failed")
			f.failRollback.Store(tc == "rollback unacknowledged")
			called := false
			verify := func(context.Context) error {
				called = true
				if n, ok := idleSeconds(f.read(t)); !ok || n != 60 {
					t.Error("recheck before committed native apply")
				}
				if tc == "operator edit during verify" {
					return f.db.Model(&f.p).Update("config_json", altered).Error
				}
				if tc == "repeat failed" || tc == "rollback unacknowledged" {
					return errors.New("private-result-that-must-not-leak")
				}
				return nil
			}
			err := applyIdlePolicy(ctx, 7, c, verify)
			if err != nil && strings.Contains(err.Error(), "private-result") {
				t.Fatal("raw callback error leaked")
			}
			f.mu.Lock()
			calls := slices.Clone(f.pushed)
			f.mu.Unlock()
			switch tc {
			case "success":
				if err != nil || !called || !slices.Equal(calls, []int{60}) || f.read(t) != strings.Replace(idleFixtureConfig, `"connIdle" : 2`, `"connIdle" : 60`, 1) {
					t.Fatal(err, called, calls)
				}
			case "old worker", "initial runtime differs":
				expect := "idle_policy_worker_update_required"
				if tc == "initial runtime differs" {
					expect = "idle_policy_runtime_mismatch"
				}
				if err == nil || !strings.Contains(err.Error(), expect) || called || len(calls) != 0 || f.read(t) != idleFixtureConfig {
					t.Fatal(err, called, calls)
				}
			case "operator edit before confirm":
				if !errors.Is(err, errIdleChanged) || called || len(calls) != 0 || f.read(t) != altered {
					t.Fatal(err, called, calls)
				}
			case "operator edit during verify":
				if err == nil || !strings.Contains(err.Error(), "rollback_conflict") || !called || !slices.Equal(calls, []int{60}) || f.read(t) != altered {
					t.Fatal(err, called, calls)
				}
			default:
				want := "idle_policy_rolled_back"
				if tc == "rollback unacknowledged" {
					want = "idle_policy_rollback_unverified"
				}
				if err == nil || !strings.Contains(err.Error(), want) || called != (tc != "push failed" && tc != "stale runtime after ACK") || !slices.Equal(calls, []int{60, 2}) || f.read(t) != idleFixtureConfig {
					t.Fatal(err, called, calls)
				}
			}
		})
	}
}

func TestAssistantIdlePolicyNativeRequestStaysOnWorker(t *testing.T) {
	f := seedIdlePolicy(t)
	var calls atomic.Int32
	other := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { calls.Add(1) }))
	defer other.Close()
	redirect := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, other.URL, http.StatusTemporaryRedirect)
	}))
	defer redirect.Close()
	f.n.Address = redirect.URL
	if _, err := idleWorkerRequest(context.Background(), &f.n, []byte(`{"config":{}}`)); err == nil || calls.Load() != 0 {
		t.Fatal(err, calls.Load())
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := idleWorkerRequest(ctx, &f.n, nil); err == nil {
		t.Fatal("canceled control request succeeded")
	}
}
