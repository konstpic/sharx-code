package controller

import (
	"net/http"
	"strconv"
	"sync"
	"time"

	"github.com/gin-gonic/gin"
)

// Only manual requests are throttled. Background checks still run on schedule.
type probeGate struct {
	mu     sync.Mutex
	until  map[string]time.Time
	active int
}

var manualProbes = probeGate{until: make(map[string]time.Time)}

func (g *probeGate) start(key string, now time.Time) bool {
	g.mu.Lock()
	defer g.mu.Unlock()
	if until, ok := g.until[key]; g.active >= 8 || (ok && (until.IsZero() || now.Before(until))) {
		return false
	}
	if len(g.until) >= 1024 {
		for k, expires := range g.until {
			if !expires.IsZero() && !now.Before(expires) {
				delete(g.until, k)
			}
		}
		if len(g.until) >= 1024 {
			return false
		}
	}
	g.until[key] = time.Time{}
	g.active++
	return true
}
func (g *probeGate) end(key string) {
	g.mu.Lock()
	defer g.mu.Unlock()
	g.active--
	g.until[key] = time.Now().Add(10 * time.Second)
}

func diagnosticLimit(scope string) gin.HandlerFunc {
	return func(c *gin.Context) {
		key := scope
		if scope != "nodes-all" {
			id, err := strconv.Atoi(c.Param("id"))
			if err != nil || id <= 0 {
				c.AbortWithStatusJSON(http.StatusBadRequest, gin.H{"success": false, "msg": "Invalid target"})
				return
			}
			key += ":" + strconv.Itoa(id)
		}
		if !manualProbes.start(key, time.Now()) {
			c.Header("Retry-After", "10")
			c.AbortWithStatusJSON(http.StatusTooManyRequests, gin.H{"success": false, "msg": "Diagnostics busy. Retry in 10 seconds."})
			return
		}
		defer manualProbes.end(key)
		c.Next()
	}
}
