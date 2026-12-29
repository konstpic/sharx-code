package service

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/konstpic/sharx-code/v2/balancer/spec"
	"github.com/konstpic/sharx-code/v2/database/model"
	"github.com/konstpic/sharx-code/v2/database/testdb"
)

func TestBalancerPoolDualStackCompatibility(t *testing.T) {
	db := testdb.New(t)
	var supported atomic.Bool
	type apply struct {
		path   string
		config spec.Spec
	}
	requests := make(chan apply, 4)
	agent := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/api/v1/status" {
			if supported.Load() {
				_, _ = w.Write([]byte(`{"status":{"dualStackSupported":true}}`))
			} else {
				_, _ = w.Write([]byte(`{"status":{}}`))
			}
			return
		}
		var payload spec.Spec
		if err := json.NewDecoder(r.Body).Decode(&payload); err != nil {
			t.Error(err)
		}
		requests <- apply{r.URL.Path, payload}
		_, _ = w.Write([]byte(`{}`))
	}))
	defer agent.Close()
	n := &model.Node{Name: "N1", Address: "http://192.0.2.10:8080", AddressIPv6: "http://[2001:db8::1]:8080", Enable: true, Status: "online"}
	in := &model.Inbound{UserId: 1, Enable: true, Port: 443, Protocol: model.VLESS, Remark: "in", Settings: "{}", StreamSettings: "{}", Sniffing: "{}"}
	bal := &model.Balancer{Name: "LB", Address: "lb.example.com", Engine: model.BalancerEngineHAProxy, Enable: true, ApiAddress: agent.URL}
	for _, row := range []any{n, in, bal} {
		if err := db.Create(row).Error; err != nil {
			t.Fatal(err)
		}
	}
	defer func() {
		balancerAppliedEndpoints.Delete(bal.Id)
		balancerLiveMu.Lock()
		delete(balancerLive, bal.Id)
		balancerLiveMu.Unlock()
	}()
	if err := db.Create(&model.InboundNodeMapping{InboundId: in.Id, NodeId: n.Id, IncludeInSubscription: true}).Error; err != nil {
		t.Fatal(err)
	}
	pool := model.BalancerPool{BalancerId: bal.Id, InboundId: in.Id, ListenPort: 443, Algorithm: model.BalancerAlgoRoundRobin, AutoMembers: true, Enable: true, BackendIPVersion: model.IPVersionIPv6}
	svc := &BalancerService{}
	save := func(frontend string, wantDual bool, wantHost string) {
		t.Helper()
		pool.FrontendIPVersion = frontend
		out, err := svc.SavePool(&pool, nil)
		if err != nil {
			t.Fatal(err)
		}
		var got apply
		select {
		case got = <-requests:
			mu := balancerApplyLock(bal.Id)
			mu.Lock()
			mu.Unlock()
		case <-time.After(5 * time.Second):
			t.Fatal("no agent apply request")
		}
		path, family := "/api/v1/apply", "ipv4"
		if wantDual {
			path, family = "/api/v1/apply-dual-stack", "dual"
		}
		if got.path != path || out.FrontendIPVersion != family || len(got.config.Pools) != 1 {
			t.Fatalf("unexpected apply: %s family %s, pools %#v", got.path, out.FrontendIPVersion, got.config.Pools)
		}
		p := got.config.Pools[0]
		if p.DualStack != wantDual || len(p.Members) != 1 || p.Members[0].Host != wantHost {
			t.Fatalf("unexpected pool: %#v", p)
		}
	}
	save("", false, "2001:db8::1")
	pool.BackendIPVersion = ""
	pool.FrontendIPVersion = "dual"
	if _, err := svc.SavePool(&pool, nil); err == nil || !strings.Contains(err.Error(), "update the balancer agent") {
		t.Fatalf("expected legacy agent rejection, got %v", err)
	}
	save("", false, "2001:db8::1")
	supported.Store(true)
	pool.BackendIPVersion = ""
	save("dual", true, "2001:db8::1")
	pool.BackendIPVersion = ""
	save("", true, "2001:db8::1")
	pool.BackendIPVersion = "auto"
	save("ipv4", false, "192.0.2.10")
}
