package service

import (
	"sync"
	"time"

	"github.com/konstpic/sharx-code/v2/database/model"
)

// Each worker reports deltas by inbound before they are rolled up into the
// persistent node and inbound totals. Keep just the current mapping counters
// for the map. Losing this process-local sample never affects billing.
type placementCounters struct {
	sync.RWMutex
	totals map[int]placementSample
}

type placementSample struct {
	model.PlacementTraffic
	seen time.Time
}

func placementTTL(intervalSec int) time.Duration {
	return max(30*time.Second, time.Duration(2*intervalSec+5)*time.Second)
}

var placementTraffic placementCounters

func (c *placementCounters) publish(deltas map[int]model.PlacementTraffic, intervalSec int) {
	c.Lock()
	defer c.Unlock()
	now := time.Now()
	if c.totals == nil {
		c.totals = make(map[int]placementSample)
	}
	// Failed workers and duplicate checkpoint batches provide no new delta.
	// Keep baselines across poll interval changes, even when hidden from the UI.
	for id, old := range c.totals {
		if now.Sub(old.seen) > placementTTL(nodePollSecMax) {
			delete(c.totals, id)
		}
	}
	for id, delta := range deltas {
		delta.IntervalSec = intervalSec
		delta.SampledAt = now.UnixMilli()
		old := c.totals[id]
		delta.Up += old.Up
		delta.Down += old.Down
		c.totals[id] = placementSample{delta, now}
	}
}

func (c *placementCounters) read(mappingID int) *model.PlacementTraffic {
	c.RLock()
	defer c.RUnlock()
	if value, ok := c.totals[mappingID]; ok && time.Since(value.seen) <= placementTTL(value.IntervalSec) {
		return &value.PlacementTraffic
	}
	return nil
}
