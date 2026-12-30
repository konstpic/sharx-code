package service

import (
	"errors"
	"sync"
	"testing"
	"time"

	"github.com/konstpic/sharx-code/v2/database/model"
	"github.com/konstpic/sharx-code/v2/database/testdb"
	"gorm.io/gorm"
)

func TestMonitorTrafficHistory(t *testing.T) {
	db := testdb.New(t)
	a := seedNode(t, db, "A", "http://a")
	b := seedNode(t, db, "B", "http://b")
	now := time.Now().Truncate(time.Minute)
	end := now.UnixMilli()
	rows := trafficBuckets("node", a.Id, -1, end-60000, 120, 240)
	rows = append(rows, trafficBuckets("node", b.Id, -1, end-60000, 60, 120)...)
	rows = append(rows, trafficBuckets("node", b.Id, -1, end-180000, 60, 120)...)
	rows = append(rows, trafficBuckets("client", a.Id, -1, end-60000, 100, 100)...)
	rows = append(rows, trafficBuckets("node", a.Id, -1, end, 500, 500)...)
	rows = append(rows, trafficBuckets("node", a.Id, -1, end-3700000, 500, 500)...)
	if err := saveHistoryRows(db, nil, rows, []model.TrafficHistoryCoverage{
		{Kind: "node", EntityID: a.Id, Bucket: end - 60000},
		{Kind: "node", EntityID: a.Id, Bucket: end - 120000},
	}); err != nil {
		t.Fatal(err)
	}
	var s ServerService
	history := func(hours, id int) *MonitorHistory {
		t.Helper()
		h, err := s.MonitorHistory(t.Context(), hours, id, now.Add(27*time.Second))
		if err != nil {
			t.Fatal(err)
		}
		return h
	}
	h := history(1, 0)
	if h.RangeEnd != end || h.RangeStart != end-3600000 || len(h.Points) != 60 || h.BucketSeconds != 60 || h.Points[59].T != end-60000 {
		t.Fatal("range does not cover last 60 complete minutes")
	}
	if h.Points[0].Upload != nil || h.Points[56].Download != nil || h.Points[56].CPU != nil || h.Points[56].OnlineClients != nil || h.LatencyP95MS != nil || h.NodeTraffic[a.Id][56] != nil {
		t.Fatal("missing samples became measurements")
	}
	if p := h.Points[58]; p.Upload == nil || *p.Upload != 0 || *p.Download != 0 || p.Observed != 1 || p.Expected != 2 {
		t.Fatal("idle partial minute")
	}
	if p := h.Points[59]; *p.Upload != 180 || *p.Download != 360 || p.Observed != 2 || p.Expected != 2 || *h.NodeTraffic[a.Id][59] != 360 || *h.NodeTraffic[b.Id][59] != 180 {
		t.Fatal("wrong traffic aggregation or duplicate coverage")
	}
	if *h.UpRate != 3 || *h.DownRate != 6 || *h.NodeRates[b.Id].UpRate != 1 || *h.NodeRates[a.Id].DownRate != 4 {
		t.Fatal("wrong fleet or node byte rates")
	}
	if history(1, 0) != h {
		t.Fatal("fleet query was not shared")
	}
	for hours, n := range map[int]int{6: 120, 24: 144, 168: 168} {
		all := history(hours, 0)
		if len(all.Points) != n || *all.UpRate != 3 || *all.DownRate != 6 || *all.Points[n-1].Upload != 240 {
			t.Errorf("wrong rollup for %dh", hours)
		}
	}
	h = history(1, b.Id)
	if len(h.NodeTraffic) != 1 || *h.UpRate != 1 || *h.DownRate != 2 || h.Points[58].Upload != nil || h.Points[59].Expected != 1 {
		t.Fatal("single-node filter")
	}
	h, err := s.MonitorHistory(t.Context(), 6, 0, now.Add(-time.Minute))
	if err != nil || *h.UpRate != 0 || *h.DownRate != 0 || h.NodeRates[b.Id].UpRate != nil {
		t.Fatal("idle and missing latest minute confused with older traffic", err)
	}
	if _, err := s.MonitorHistory(t.Context(), 1, b.Id+99, now); !errors.Is(err, gorm.ErrRecordNotFound) {
		t.Fatal(err)
	}
}

func TestMonitorHealthAndUniqueClients(t *testing.T) {
	db := testdb.New(t)
	a := seedNode(t, db, "A", "http://a")
	b := seedNode(t, db, "B", "http://b")
	c := seedNode(t, db, "C", "http://c")
	now := time.Now()
	nodes := []*model.Node{a, b, c}
	a.LastCheck, b.LastCheck = now.Unix(), now.Unix()
	a.ResponseTime, b.ResponseTime = 12, 31
	c.LastCheck, c.Status = now.Unix(), "error"
	a.IfaceIPv4, a.IfaceIPv6 = `["192.0.2.1"]`, `["2001:db8::1"]`
	if err := db.Save(a).Error; err != nil {
		t.Fatal(err)
	}
	setObservedPanelClients(map[string][]int{"client": {a.Id, b.Id}, "other": {a.Id}}, map[int]bool{a.Id: true, b.Id: true, c.Id: true})
	t.Cleanup(func() { setPanelClientLastConnectedNodes(nil) })
	var s ServerService
	s.AppendWorkerResourceSample(a.Id, a.Name, now, 0, 50, 80, WorkerCapacity{MemUsed: 1, MemTotal: 2, DiskUsed: 4, DiskTotal: 5})
	s.AppendWorkerResourceSample(a.Id, a.Name, now.Add(-time.Second), 100, 1, 1)
	s.AppendWorkerResourceSample(b.Id, b.Name, now, 60, -1, -1)
	var wg sync.WaitGroup
	for range 4 {
		wg.Go(func() { s.RecordMonitorFrame(now, nodes) })
	}
	wg.Wait()
	if len(s.monitor.frames) != 1 {
		t.Fatal("multiple samples per minute")
	}
	h, err := s.MonitorHistory(t.Context(), 1, 0, now.Add(time.Minute))
	if err != nil {
		t.Fatal(err)
	}
	p := h.Points[59]
	if *p.CPU != 30 || *p.Mem != 50 || *p.Disk != 80 || *p.LatencyMS != 31 || *h.LatencyP95MS != 31 || *p.OnlineClients != 2 || *p.OnlineNodes != 2 {
		t.Fatal("wrong fleet resource, health or client counts")
	}
	h, err = s.MonitorHistory(t.Context(), 1, b.Id, now.Add(time.Minute))
	if err != nil {
		t.Fatal(err)
	}
	p = h.Points[59]
	if *p.CPU != 60 || p.Mem != nil || p.Disk != nil || *p.OnlineClients != 1 || *p.OnlineNodes != 1 {
		t.Fatal("per-node metrics")
	}
	h, err = s.MonitorHistory(t.Context(), 1, c.Id, now.Add(time.Minute))
	if err != nil {
		t.Fatal(err)
	}
	if p := h.Points[59]; p.OnlineNodes == nil || *p.OnlineNodes != 0 || p.LatencyMS != nil {
		t.Fatal("failed health check should count as offline without latency")
	}
	snap := s.buildDashboardMetrics(now)
	if *snap.NodesAgg.UniqueOnlineClients != 2 {
		t.Fatal("client seen twice")
	}
	for _, m := range snap.Nodes {
		if m.ID == a.Id && (m.IfaceIPv4 != a.IfaceIPv4 || m.IfaceIPv6 != a.IfaceIPv6 || *m.MemUsed != 1 || *m.MemTotal != 2 || *m.DiskUsed != 4 || *m.DiskTotal != 5 || *m.ObservedOnlineClients != 2) {
			t.Fatal("current node capacities")
		}
		if m.ID == c.Id && *m.ObservedOnlineClients != 0 {
			t.Fatal("observed idle node")
		}
	}
	if _, n := clientCounts(now.Add(time.Hour), nodes); n != nil {
		t.Fatal("stale presence")
	}
}

func TestMonitorRetentionAndP95(t *testing.T) {
	var m monitorStore
	m.appendFrame(monitorFrame{minute: 1, nodes: make([]monitorSample, 1, monitorMaxSamples)})
	m.appendFrame(monitorFrame{minute: 2, nodes: make([]monitorSample, 1)})
	m.appendFrame(monitorFrame{minute: 2, nodes: make([]monitorSample, 1)})
	if len(m.frames) != 1 || m.samples != 1 || m.frames[0].minute != 2 {
		t.Fatal("allocated capacity limit or duplicate minute")
	}
	m.appendFrame(monitorFrame{minute: 2 + monitorMaxMinutes, nodes: make([]monitorSample, 1)})
	if len(m.frames) != 1 || m.samples != 1 {
		t.Fatal("age limit")
	}
	rtt := make([]float32, 20)
	for i := range rtt {
		rtt[i] = float32(20 - i)
	}
	if *monitorP95(rtt) != 19 || monitorP95(nil) != nil {
		t.Fatal("nearest-rank p95")
	}
}
