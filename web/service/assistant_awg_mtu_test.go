package service

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/konstpic/sharx-code/v2/database/model"
	"github.com/konstpic/sharx-code/v2/database/testdb"
	"github.com/konstpic/sharx-code/v2/node/amneziawg"
)

func TestAWGMTUOwnershipRuntimeAndRollback(t *testing.T) {
	db := testdb.New(t)
	ctx := context.Background()
	save := func(v any) {
		t.Helper()
		if e := db.Create(v).Error; e != nil {
			t.Fatal(e)
		}
	}
	if e := (&SettingService{}).setBool("multiNodeMode", true); e != nil {
		t.Fatal(e)
	}
	save(&model.PanelPairing{Id: 1, AuthSecret: "local-test-signing-key"})
	const key = "test peer public key"
	var mtu, writes atomic.Int32
	mtu.Store(1400)
	rev := strings.Repeat("1", 64)
	var peerChanged atomic.Bool
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !strings.HasPrefix(r.Header.Get("Authorization"), "Bearer ") {
			t.Error("missing pairing")
			w.WriteHeader(403)
			return
		}
		switch r.URL.Path {
		case "/api/v1/amneziawg-peer-status":
			if r.URL.Query().Get("tag") != "ours" || r.URL.Query().Get("peer") != amneziawg.ClientSelector("qa") {
				t.Error("wrong peer")
				w.WriteHeader(400)
				return
			}
			pk := key
			if peerChanged.Load() {
				pk = "another peer"
			}
			_ = json.NewEncoder(w).Encode(amneziawg.PeerStatus{Status: "observed", InterfaceMTU: int(mtu.Load()), InterfaceRevision: rev, PeerFingerprint: amneziawg.PeerFingerprint(pk)})
		case "/api/v1/amneziawg-mtu":
			var q amneziawg.MTUChange
			if r.Method != "POST" || json.NewDecoder(r.Body).Decode(&q) != nil || q.Revision != rev || q.Tag != "ours" || q.Peer != amneziawg.ClientSelector("qa") || !mtu.CompareAndSwap(int32(q.From), int32(q.To)) {
				t.Error("unguarded or stale write")
				w.WriteHeader(409)
				return
			}
			writes.Add(1)
			fmt.Fprintf(w, `{"mtu":%d}`, q.To)
		default:
			t.Error("unexpected worker path")
			w.WriteHeader(404)
		}
	}))
	defer srv.Close()
	n := model.Node{Name: "worker", Enable: true, Address: "http://127.0.0.1:1", AddressIPv6: srv.URL, IPVersion: model.IPVersionIPv6, AuthMode: "pairing"}
	save(&n)
	const raw = `{"mtu": 1400, "peers":[{"name":"qa","publicKey":"test peer public key","allowedIPs":["10.20.0.2/32"]}],"unrelated":9007199254740993}`
	ib := model.Inbound{UserId: 7, Tag: "ours", Protocol: model.AmneziaWG, Enable: true, Port: 49001, Settings: raw}
	save(&ib)
	cl := model.ClientEntity{UserId: 7, Name: "qa", Enable: true}
	save(&cl)
	save(&model.InboundNodeMapping{InboundId: ib.Id, NodeId: n.Id})
	save(&model.ClientInboundMapping{InboundId: ib.Id, ClientId: cl.Id})
	step := AssistantStep{NodeID: n.Id, InboundID: ib.Id, ClientID: cl.Id}
	lookup := func(owner int) *assistantAWGMTUCandidate {
		t.Helper()
		c, e := discoverAWGMTU(ctx, owner, step, 1280)
		if e != nil {
			t.Fatal(e)
		}
		return c
	}
	read := func() string {
		t.Helper()
		var i model.Inbound
		if db.First(&i, ib.Id).Error != nil {
			t.Fatal("read")
		}
		return i.Settings
	}
	if lookup(8) != nil {
		t.Fatal("other owner")
	}
	mtu.Store(1420)
	if lookup(7) != nil {
		t.Fatal("drift accepted")
	}
	mtu.Store(1400)
	peerChanged.Store(true)
	if lookup(7) != nil {
		t.Fatal("other live peer")
	}
	peerChanged.Store(false)
	neighbor := model.Node{Name: "extra", Enable: true, Address: "http://localhost:1"}
	save(&neighbor)
	extra := model.InboundNodeMapping{InboundId: ib.Id, NodeId: neighbor.Id}
	save(&extra)
	if lookup(7) != nil {
		t.Fatal("multi-placement accepted")
	}
	if e := db.Delete(&extra).Error; e != nil {
		t.Fatal(e)
	}
	c := lookup(7)
	if c == nil {
		t.Fatal("valid candidate missing")
	}
	if e := applyAWGMTU(ctx, 7, c, func(context.Context) error { return errors.New("same peer did not improve") }); e == nil || !strings.Contains(e.Error(), "awg_mtu_rolled_back") || writes.Load() != 2 || mtu.Load() != 1400 || read() != raw {
		t.Fatalf("unverified rollback: %v, %d", e, writes.Load())
	}
	if e := applyAWGMTU(ctx, 7, c, func(context.Context) error {
		if mtu.Load() != 1280 {
			t.Fatal("verification before live apply")
		}
		return nil
	}); e != nil {
		t.Fatal(e)
	}
	changed := strings.Replace(raw, " 1400", " 1280", 1)
	if read() != changed || mtu.Load() != 1280 {
		t.Fatal("successful change touched other settings")
	}
	if e := applyAWGMTU(ctx, 7, c, func(context.Context) error { return nil }); e == nil || writes.Load() != 3 {
		t.Fatal("replayed proposal")
	}
	if e := db.Model(&ib).UpdateColumn("settings", raw).Error; e != nil {
		t.Fatal(e)
	}
	mtu.Store(1400)
	c = lookup(7)
	e := applyAWGMTU(ctx, 7, c, func(context.Context) error {
		manual := strings.Replace(changed, "9007199254740993", strconv.Itoa(44), 1)
		if err := db.Model(&ib).UpdateColumn("settings", manual).Error; err != nil {
			t.Fatal(err)
		}
		return errors.New("concurrent edit")
	})
	if e == nil || !strings.Contains(e.Error(), "awg_mtu_rollback_conflict") || !strings.Contains(read(), `"unrelated":44`) || writes.Load() != 4 {
		t.Fatal("concurrent operator change overwritten", e)
	}
}
