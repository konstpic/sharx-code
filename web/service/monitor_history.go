package service

import (
	"context"
	"fmt"
	"math"
	"sort"
	"sync"
	"time"

	"github.com/konstpic/sharx-code/v2/database"
	"github.com/konstpic/sharx-code/v2/database/model"
	"gorm.io/gorm"
)

// The monitor samples the existing worker poller, never the number of open browsers.
// The history is process-local and keeps at most a week, less on large deployments.
const (
	monitorMaxMinutes = 7 * 24 * 60
	monitorMaxSamples = 250_000
)

type MonitorPoint struct {
	T             int64    `json:"t"`
	Upload        *int64   `json:"upload"`
	Download      *int64   `json:"download"`
	CPU           *float64 `json:"cpu"`
	Mem           *float64 `json:"mem"`
	Disk          *float64 `json:"disk"`
	LatencyMS     *float64 `json:"latencyMs"`
	OnlineNodes   *int     `json:"onlineNodes"`
	OnlineClients *int     `json:"onlineClients"`
	// Each minute of coverage for one node counts once, including idle polls.
	Observed int64 `json:"observed"`
	Expected int64 `json:"expected"`
}

// MonitorRates reports average bytes per second in the last complete minute.
// Older chart samples must not make an offline worker appear active.
type MonitorRates struct {
	UpRate   *float64 `json:"upRate"`
	DownRate *float64 `json:"downRate"`
}

type MonitorHistory struct {
	MonitorRates
	NodeRates     map[int]MonitorRates `json:"nodeRates"`
	At            int64                `json:"at"`
	RangeStart    int64                `json:"rangeStart"`
	RangeEnd      int64                `json:"rangeEnd"`
	BucketSeconds int                  `json:"bucketSeconds"`
	Points        []MonitorPoint       `json:"points"`
	LatencyP95MS  *float64             `json:"latencyP95Ms"`
	NodeTraffic   map[int][]*int64     `json:"nodeTraffic"`
}

type monitorSample struct {
	id                      int
	cpu, mem, disk, latency float32
	clients                 int32
	online                  int8
}
type monitorFrame struct {
	minute  int64
	clients int
	nodes   []monitorSample
}
type monitorStore struct {
	mu         sync.Mutex
	frames     []monitorFrame
	samples    int
	lastMinute int64
	cacheMu    sync.Mutex
	cache      map[int]*MonitorHistory
}

// clientCounts counts a client seen on several workers once for the fleet.
// A missing worker is different from a worker which answered with zero clients.
func clientCounts(now time.Time, nodes []*model.Node) (map[int]int, *int) {
	panelOnlineNodesMu.RLock()
	observed, presence, polled := panelOnlineResponded, panelOnlineNodes, panelOnlinePolled
	panelOnlineNodesMu.RUnlock()
	if polled == 0 || now.UnixMilli()-polled > nodeStaleAfterSecs*1000 {
		return nil, nil
	}
	counts := make(map[int]int)
	for _, n := range nodes {
		if n != nil && n.Enable && observed[n.Id] {
			counts[n.Id] = 0
		}
	}
	if len(counts) == 0 {
		return nil, nil
	}
	unique := 0
	for _, ids := range presence {
		found := false
		for _, id := range ids {
			if _, ok := counts[id]; ok {
				counts[id]++
				found = true
			}
		}
		if found {
			unique++
		}
	}
	return counts, &unique
}

// RecordMonitorFrame samples at most once per minute from the background poller.
func (s *ServerService) RecordMonitorFrame(now time.Time, nodes []*model.Node) {
	store := &s.monitor
	minute := now.UnixMilli() / trafficHistoryMinute
	store.mu.Lock()
	if minute <= store.lastMinute {
		store.mu.Unlock()
		return
	}
	store.lastMinute = minute
	store.mu.Unlock()
	enabled := 0
	for _, n := range nodes {
		if n != nil && n.Enable {
			enabled++
		}
	}
	if enabled == 0 || enabled > monitorMaxSamples {
		return
	}
	counts, unique := clientCounts(now, nodes)
	f := monitorFrame{minute: minute, clients: -1, nodes: make([]monitorSample, 0, enabled)}
	if unique != nil {
		f.clients = *unique
	}
	for _, n := range nodes {
		if n == nil || !n.Enable {
			continue
		}
		sample := monitorSample{id: n.Id, cpu: -1, mem: -1, disk: -1, clients: -1, online: -1}
		if count, ok := counts[n.Id]; ok {
			sample.clients = int32(count)
		}
		if n.LastCheck > 0 && n.LastCheck <= now.Unix() && now.Unix()-n.LastCheck <= nodeStaleAfterSecs {
			switch n.Status {
			case "online":
				sample.online = 1
				if n.ResponseTime > 0 && n.LastCheck > now.Unix()-60 {
					sample.latency = float32(n.ResponseTime)
				}
			case "offline", "error":
				sample.online = 0
			}
		}
		if last, _ := s.latestWorkerSample(n.Id); last != nil && last.T > now.Unix()-60 && last.T <= now.Unix() {
			sample.cpu, sample.mem, sample.disk = float32(last.Cpu), float32(last.Mem), float32(last.Disk)
		}
		f.nodes = append(f.nodes, sample)
	}
	store.appendFrame(f)
}

func (s *monitorStore) appendFrame(f monitorFrame) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if len(s.frames) > 0 && s.frames[len(s.frames)-1].minute >= f.minute {
		return
	}
	// Count allocated capacity, not just active nodes. Retire entire old frames.
	s.samples += cap(f.nodes)
	s.frames = append(s.frames, f)
	for len(s.frames) > 0 && (s.samples > monitorMaxSamples || f.minute-s.frames[0].minute >= monitorMaxMinutes) {
		s.samples -= cap(s.frames[0].nodes)
		s.frames[0] = monitorFrame{}
		s.frames = s.frames[1:]
	}
}

func monitorBucketSeconds(hours int) int {
	switch hours {
	case 1:
		return 60
	case 6:
		return 180
	case 24:
		return 600
	case 168:
		return 3600
	}
	return 0
}

type monitorMean struct {
	sum   float64
	count int
}

func (m *monitorMean) add(value float32) {
	if value >= 0 {
		m.sum += float64(value)
		m.count++
	}
}
func (m monitorMean) value() *float64 {
	if m.count == 0 {
		return nil
	}
	return fptr(m.sum / float64(m.count))
}
func monitorP95(values []float32) *float64 {
	if len(values) == 0 {
		return nil
	}
	sort.Slice(values, func(i, j int) bool { return values[i] < values[j] })
	return fptr(float64(values[int(math.Ceil(float64(len(values))*.95))-1]))
}

func (s *monitorStore) fillMetrics(h *MonitorHistory, nodeID int, ids map[int]bool) {
	s.mu.Lock()
	frames := append([]monitorFrame(nil), s.frames...)
	s.mu.Unlock()
	// Frames are immutable after publication. Aggregate outside the sampling lock.
	type bucket struct {
		cpu, mem, disk monitorMean
		rtt            []float32
	}
	stats := make([]bucket, len(h.Points))
	var allRTT []float32
	for _, f := range frames {
		t := f.minute * trafficHistoryMinute
		if t < h.RangeStart || t >= h.RangeEnd {
			continue
		}
		i := (t - h.RangeStart) / int64(h.BucketSeconds*1000)
		point, b := &h.Points[i], &stats[i]
		clients, online, known := -1, 0, 0
		if nodeID == 0 {
			clients = f.clients
		}
		for _, n := range f.nodes {
			if !ids[n.id] {
				continue
			}
			if nodeID > 0 {
				clients = int(n.clients)
			}
			if n.online >= 0 {
				known++
				online += int(n.online)
			}
			b.cpu.add(n.cpu)
			b.mem.add(n.mem)
			b.disk.add(n.disk)
			if n.latency > 0 {
				b.rtt = append(b.rtt, n.latency)
				allRTT = append(allRTT, n.latency)
			}
		}
		if clients >= 0 {
			point.OnlineClients = &clients
		}
		if known > 0 {
			point.OnlineNodes = &online
		}
	}
	h.LatencyP95MS = monitorP95(allRTT)
	for i, b := range stats {
		p := &h.Points[i]
		p.CPU, p.Mem, p.Disk, p.LatencyMS = b.cpu.value(), b.mem.value(), b.disk.value(), monitorP95(b.rtt)
	}
}

// MonitorHistory returns a fixed number of complete time buckets. Keep gaps null
// when no node reported, even on a freshly upgraded host with cumulative totals.
func (s *ServerService) MonitorHistory(ctx context.Context, hours, nodeID int, now time.Time) (*MonitorHistory, error) {
	step := monitorBucketSeconds(hours)
	if step == 0 || nodeID < 0 {
		return nil, fmt.Errorf("invalid history range")
	}
	end := now.UnixMilli() / trafficHistoryMinute * trafficHistoryMinute
	// The fleet query is shared by viewers for a minute. Per-node requests use
	// the indexed id range directly and cannot grow the shared cache.
	if nodeID == 0 {
		s.monitor.cacheMu.Lock()
		defer s.monitor.cacheMu.Unlock()
		if h := s.monitor.cache[hours]; h != nil && h.RangeEnd == end {
			return h, nil
		}
	}
	h := &MonitorHistory{
		At: now.UnixMilli(), RangeStart: end - int64(hours)*3600_000,
		RangeEnd: end, BucketSeconds: step,
		Points:      make([]MonitorPoint, hours*3600/step),
		NodeTraffic: make(map[int][]*int64),
		NodeRates:   make(map[int]MonitorRates),
	}
	db := database.GetDB().WithContext(ctx)
	q := db.Model(&model.Node{})
	if nodeID > 0 {
		q = q.Where("id = ?", nodeID)
	}
	var ids []int
	if err := q.Pluck("id", &ids).Error; err != nil {
		return nil, err
	}
	if nodeID > 0 && len(ids) == 0 {
		return nil, gorm.ErrRecordNotFound
	}
	present := make(map[int]bool, len(ids))
	for _, id := range ids {
		present[id] = true
		h.NodeRates[id] = MonitorRates{}
	}
	for i := range h.Points {
		h.Points[i].T = h.RangeStart + int64(i*step)*1000
		h.Points[i].Expected = int64(len(ids)) * int64(step/60)
	}
	if len(ids) > 0 {
		if err := h.fillTraffic(db, nodeID, present); err != nil {
			return nil, err
		}
		s.monitor.fillMetrics(h, nodeID, present)
	}
	if nodeID == 0 && len(ids)*len(h.Points) <= monitorMaxSamples {
		if s.monitor.cache == nil {
			s.monitor.cache = make(map[int]*MonitorHistory)
		}
		s.monitor.cache[hours] = h
	}
	return h, nil
}

func (h *MonitorHistory) fillTraffic(db *gorm.DB, nodeID int, ids map[int]bool) error {
	// Roll up node inbound counters, not per-client charges or the daily copies.
	// An observed minute without traffic has coverage but no counter row.
	filter := ""
	latest := h.RangeEnd - trafficHistoryMinute
	args := []any{h.RangeStart, int64(h.BucketSeconds) * 1000, latest, latest, h.RangeStart, h.RangeEnd}
	if nodeID > 0 {
		filter = " AND entity_id = ?"
		args = append(args, nodeID)
	}
	args = append(args, h.RangeStart, h.RangeEnd)
	if nodeID > 0 {
		args = append(args, nodeID)
	}
	rows, err := db.Raw(`
 SELECT entity_id, (bucket - ?::bigint) / ?::bigint AS idx,
        SUM(samples.up), SUM(samples.down), COUNT(DISTINCT bucket),
        SUM(samples.up) FILTER (WHERE bucket = ?), SUM(samples.down) FILTER (WHERE bucket = ?)
 FROM (
    SELECT entity_id,bucket,up,down FROM traffic_history_buckets
      WHERE kind='node' AND node_id=-1 AND resolution=60 AND bucket>=? AND bucket<?`+filter+`
    UNION ALL
    SELECT entity_id,bucket,0,0 FROM traffic_history_coverage
      WHERE kind='node' AND resolution=60 AND bucket>=? AND bucket<?`+filter+`
 ) AS samples JOIN nodes ON nodes.id=samples.entity_id
 GROUP BY entity_id,idx ORDER BY entity_id,idx`, args...).Rows()
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		var id, i int
		var up, down, observed int64
		var lastUp, lastDown *int64
		if err := rows.Scan(&id, &i, &up, &down, &observed, &lastUp, &lastDown); err != nil {
			return err
		}
		if !ids[id] || i < 0 || i >= len(h.Points) {
			continue
		}
		if lastUp != nil && lastDown != nil {
			if h.UpRate == nil {
				h.UpRate, h.DownRate = new(float64), new(float64)
			}
			upRate, downRate := float64(*lastUp)/60, float64(*lastDown)/60
			h.NodeRates[id] = MonitorRates{UpRate: &upRate, DownRate: &downRate}
			*h.UpRate += upRate
			*h.DownRate += downRate
		}
		p := &h.Points[i]
		p.Observed += observed
		if p.Upload == nil {
			p.Upload = new(int64)
			p.Download = new(int64)
		}
		*p.Upload += up
		*p.Download += down
		if h.NodeTraffic[id] == nil {
			if (len(h.NodeTraffic)+1)*len(h.Points) > monitorMaxSamples {
				continue
			}
			h.NodeTraffic[id] = make([]*int64, len(h.Points))
		}
		total := up + down
		h.NodeTraffic[id][i] = &total
	}
	return rows.Err()
}
