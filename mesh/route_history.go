package mesh

import (
	"path/filepath"
	"sort"
	"time"
)

const routeHistoryFile = "route-history.json"
const maxRouteChanges = 100

// RouteChange records a transition observed by the controller. An empty
// transit means the agent installed its direct route, not that it was healthy.
type RouteChange struct {
	At     int64  `json:"at"`
	From   string `json:"from"`
	To     string `json:"to"`
	Before string `json:"before"`
	After  string `json:"after"`
}

func (c *Controller) loadRouteChanges() {
	var changes []RouteChange
	if loadOptional(filepath.Join(c.dir, routeHistoryFile), &changes) == nil {
		c.routeChanges = changes[:min(len(changes), maxRouteChanges)]
	}
}

func (c *Controller) recordRouteChanges(previous map[string]map[string]string, now time.Time) {
	// An empty map is a valid direct-only report. A missing or expired
	// report is a gap and cannot establish either side of a transition.
	var changes []RouteChange
	for from, routes := range c.routes {
		before := previous[from]
		if before == nil || routes == nil {
			continue
		}
		record := func(to, old, next string) {
			if _, known := c.enrolled[to]; !known || to == from || old == next {
				return
			}
			for _, hop := range []string{old, next} {
				if _, ok := c.enrolled[hop]; hop != "" && (!ok || hop == from || hop == to) {
					return
				}
			}
			changes = append(changes, RouteChange{At: now.UnixMilli(), From: from, To: to, Before: old, After: next})
		}
		for to, hop := range before {
			record(to, hop, routes[to])
		}
		for to, hop := range routes {
			if _, ok := before[to]; !ok {
				record(to, "", hop)
			}
		}
	}
	if len(changes) > 0 {
		sort.Slice(changes, func(i, j int) bool {
			if changes[i].From != changes[j].From {
				return changes[i].From < changes[j].From
			}
			return changes[i].To < changes[j].To
		})
		changes = append(changes, c.routeChanges...)
		c.routeChanges = changes[:min(len(changes), maxRouteChanges)]
	} else if !c.routePending {
		return
	}
	// Retry the latest snapshot on subsequent polls, even when the network
	// stays stable. Warn once per outage instead of flooding the event log.
	err := c.save(routeHistoryFile, c.routeChanges)
	if err != nil && !c.routePending {
		c.eventLevel("Не удалось сохранить историю маршрутов Mesh", "warning")
	}
	c.routePending = err != nil
}
