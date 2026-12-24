package service

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
	"time"

	"github.com/konstpic/sharx-code/v2/database/model"
	"github.com/konstpic/sharx-code/v2/database/testdb"
	"github.com/konstpic/sharx-code/v2/xray"
)

func auditCheck(t *testing.T, e error) {
	t.Helper()
	if e != nil {
		t.Fatal(e)
	}
}

func TestAuditHy2Fallback(t *testing.T) {
	db := testdb.New(t)
	ib := seedInbound(t, db, 47831, model.Hysteria2)
	cl := seedClient(t, db, "sample")
	auditCheck(t, db.Create(&model.ClientInboundMapping{ClientId: cl.Id, InboundId: ib.Id}).Error)
	hysteriaInboundCumulativeMu.Lock()
	delete(hysteriaInboundCumulativeMap, ib.Tag)
	hysteriaInboundCumulativeMu.Unlock()
	s := &InboundService{}
	// Reproduce the legacy job's two reads per cycle with no bytes between reads.
	for _, n := range []int64{100, 200} {
		rows := []*xray.Traffic{{Tag: ib.Tag, IsInbound: true, Down: n}}
		auditCheck(t, s.ApplyHysteriaFallbackFromDeltas(rows))
		auditCheck(t, s.ApplyHysteriaFallbackFromCumulative(rows))
	}
	var got model.ClientEntity
	auditCheck(t, db.First(&got, cl.Id).Error)
	if got.AllTime != 300 {
		t.Errorf("credited %d bytes, want 300", got.AllTime)
	}
}

func TestAuditStats(t *testing.T) {
	for _, tc := range []struct {
		name   string
		health NodePublicHealth
		proto  model.Protocol
	}{
		{"awg", NodePublicHealth{AmneziaWgRunning: true, AmneziaWgCount: 1}, model.AmneziaWG},
		{"telemt", NodePublicHealth{TelemtRunning: true, TelemtCount: 1}, model.Telemt},
		{"outbound", NodePublicHealth{XrayRunning: true}, model.VLESS},
	} {
		t.Run(tc.name, func(t *testing.T) {
			db := testdb.New(t)
			auditCheck(t, (&SettingService{}).SetMultiNodeMode(true))
			ib := seedInbound(t, db, 48443, tc.proto)
			var reads atomic.Int32
			const batch = "00000000-0000-4000-8000-000000000001"
			w := httptest.NewServer(http.HandlerFunc(func(rw http.ResponseWriter, r *http.Request) {
				if r.URL.Path == "/health" {
					json.NewEncoder(rw).Encode(tc.health)
					return
				}
				if r.URL.Path != "/api/v1/stats" {
					http.NotFound(rw, r)
					return
				}
				reads.Add(1)
				json.NewEncoder(rw).Encode(NodeStatsResponse{BatchID: batch, Traffic: []*NodeTraffic{{Tag: ib.Tag, IsInbound: true, Up: 45}, {Tag: "out-audit", IsOutbound: true, Up: 15, Down: 9}}})
			}))
			defer w.Close()
			nd := seedNode(t, db, "example", w.URL)
			auditCheck(t, db.Create(&model.InboundNodeMapping{InboundId: ib.Id, NodeId: nd.Id}).Error)
			s := &NodeService{}
			if tc.name == "outbound" {
				auditCheck(t, db.Exec("ALTER TABLE outbound_traffics ADD CONSTRAINT reject_outbound CHECK (up=0)").Error)
				if err := s.CollectNodeStats(); err == nil {
					t.Fatal("outbound failure must abort the checkpoint")
				}
				var before model.Node
				auditCheck(t, db.First(&before, nd.Id).Error)
				if before.Up != 0 || before.StatsBatchID != "" {
					t.Fatal("failed batch advanced node counters")
				}
				auditCheck(t, db.Exec("ALTER TABLE outbound_traffics DROP CONSTRAINT reject_outbound").Error)
				auditCheck(t, db.Create(&model.OutboundTraffics{Tag: "out-audit", Up: 2, Down: 4, Total: 6}).Error)
			}
			auditCheck(t, s.CollectNodeStats())
			var got model.Node
			auditCheck(t, db.First(&got, nd.Id).Error)
			if got.Up != 45 {
				t.Errorf("stats calls %d, node charged %d, want 45", reads.Load(), got.Up)
			}
			if tc.name == "outbound" {
				if got.StatsBatchID != batch {
					t.Fatal("batch not committed")
				}
				obs, e := (&OutboundService{}).GetOutboundsTraffic()
				auditCheck(t, e)
				for _, ob := range obs {
					if ob.Tag == "out-audit" && ob.Total == 30 && ob.Up == 17 && ob.Down == 13 {
						return
					}
				}
				t.Errorf("checkpoint advanced, outbound missing, rows=%d", len(obs))
				return
			}
			snap, e := s.ClientTrafficSnapshot()
			auditCheck(t, e)
			if len(snap.cols) != 1 || snap.cols[0].Fetch != "ok" {
				t.Errorf("active sidecar excluded from matrix: %+v", snap.cols)
			}
		})
	}
}

func TestAuditLongPoll(t *testing.T) {
	if clampNodePollSec(60) != 60 {
		t.Fatal("expected 60s interval")
	}
	var c placementCounters
	c.publish(map[int]model.PlacementTraffic{1: {Up: 100}}, 60)
	sample := c.totals[1]
	sample.seen = time.Now().Add(-60 * time.Second)
	c.totals[1] = sample
	if x := c.read(1); x == nil || x.IntervalSec != 60 || x.SampledAt == 0 {
		t.Fatal("valid sample expired before next poll")
	}
	c.publish(map[int]model.PlacementTraffic{1: {Up: 100}}, 60)
	if x := c.read(1); x == nil || x.Up != 200 {
		t.Errorf("after two polls, counter = %v, want 200", x)
	}
}

func TestAuditLimitRounding(t *testing.T) {
	db := testdb.New(t)
	c := seedClient(t, db, "limited")
	const limit = 1 << 30
	auditCheck(t, db.Model(c).Updates(map[string]any{"up": limit - 1, "total_gb": 1, "all_time": limit - 1}).Error)
	for range 2 {
		_, _, e := (&ClientService{}).AddClientTraffic(db, []*xray.ClientTraffic{{Email: c.Name, Up: 10, Down: 10}}, &InboundService{})
		auditCheck(t, e)
	}
	var got model.ClientEntity
	auditCheck(t, db.First(&got, c.Id).Error)
	if got.Up+got.Down != limit || got.Status != "expired_traffic" || got.AllTime != limit {
		t.Errorf("limit=%d, used=%d, all_time=%d, status=%s", limit, got.Up+got.Down, got.AllTime, got.Status)
	}
}

func TestAuditMatrixDirection(t *testing.T) {
	db := testdb.New(t)
	c := seedClient(t, db, "asymmetric")
	ib := seedInbound(t, db, 48443, model.VLESS)
	n := seedNode(t, db, "sample", "http://example.test")
	auditCheck(t, db.Create(&model.InboundNodeMapping{InboundId: ib.Id, NodeId: n.Id}).Error)
	auditCheck(t, db.Create(&model.ClientInboundMapping{InboundId: ib.Id, ClientId: c.Id}).Error)
	auditCheck(t, applyClientNodeTrafficDeltas(db, []perNodeClientDelta{{Email: c.Name, NodeId: n.Id, Up: 7, Down: 13}}, nil))
	_, _, e := (&ClientService{}).AddClientTraffic(db, []*xray.ClientTraffic{{Email: c.Name, Up: 7, Down: 13}}, &InboundService{})
	auditCheck(t, e)
	local, e := (&ClientTrafficSnapshot{}).ForUser(1)
	auditCheck(t, e)
	multi, e := (&ClientTrafficSnapshot{multi: true, cols: []ClientTrafficPerNodeColumn{{Id: n.Id, Fetch: "ok"}}, aggs: map[int]*nodeAgg{n.Id: {fetch: "ok"}}}).ForUser(1)
	auditCheck(t, e)
	a, b := local.Rows[0].Values[0], multi.Rows[0].Values[0]
	if a.Up != b.Up || a.Down != b.Down {
		t.Errorf("same sample: local up/down=%d/%d, multi=%d/%d", a.Up, a.Down, b.Up, b.Down)
	}
}
