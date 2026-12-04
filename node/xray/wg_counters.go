package xray

import (
	"context"
	"strings"
	"time"

	core "github.com/konstpic/sharx-code/v2/xray"
	stats "github.com/xtls/xray-core/app/stats/command"
)

type WGCounterSample struct {
	Up   int64 `json:"up"`
	Down int64 `json:"down"`
}
type WGCounterSeries struct {
	Samples    []WGCounterSample `json:"samples,omitempty"`
	IntervalMS int64             `json:"intervalMs,omitempty"`
}

// WGCounters reads just the non-resetting counters named for this inbound. The
// accounting poller may reset them between reads; return the original samples.
func (m *Manager) WGCounters(ctx context.Context, tag string) WGCounterSeries {
	var empty WGCounterSeries
	m.lock.Lock()
	proc := m.process
	if proc == nil || !proc.IsRunning() || proc.GetConfig() == nil {
		m.lock.Unlock()
		return empty
	}
	pid, port := proc.RunningPID(), proc.GetAPIPort()
	cfg := proc.GetConfig()
	valid := false
	for _, ib := range cfg.InboundConfigs {
		if ib.Tag == tag && ib.Protocol == "wireguard" {
			valid = true
			break
		}
	}
	m.lock.Unlock()
	if !valid || strings.Contains(tag, ">>>") {
		return empty
	}
	var api core.XrayAPI
	if api.Init(port) != nil {
		return empty
	}
	defer api.Close()
	ctx, cancel := context.WithTimeout(ctx, 2*time.Second)
	defer cancel()
	start := time.Now()
	var result WGCounterSeries
	for i := 0; i < 2; i++ {
		if i > 0 {
			select {
			case <-ctx.Done():
				return empty
			case <-time.After(500 * time.Millisecond):
			}
		}
		var sample WGCounterSample
		for _, dir := range []string{"uplink", "downlink"} {
			name := "inbound>>>" + tag + ">>>traffic>>>" + dir
			r, err := (*api.StatsServiceClient).GetStats(ctx, &stats.GetStatsRequest{Name: name, Reset_: false})
			if err != nil || r.GetStat() == nil || r.GetStat().Name != name || r.GetStat().Value < 0 {
				return empty
			}
			if dir == "uplink" {
				sample.Up = r.GetStat().Value
			} else {
				sample.Down = r.GetStat().Value
			}
		}
		if i == 0 {
			start = time.Now()
		}
		result.Samples = append(result.Samples, sample)
	}
	m.lock.Lock()
	defer m.lock.Unlock()
	if m.process != proc || proc.RunningPID() != pid || proc.GetConfig() != cfg {
		return empty
	}
	result.IntervalMS = time.Since(start).Milliseconds()
	return result
}
