package mesh

import (
	"reflect"
	"testing"
	"time"
)

func TestRouteHistoryTransitionsAndReload(t *testing.T) {
	c := Controller{dir: t.TempDir(), enrolled: map[string]Enrolled{"a": {}, "b": {}, "c": {}, "d": {}}}
	report := func(hops map[string]string, t int64) {
		prev := c.routes
		c.routes = map[string]map[string]string{"a": hops}
		c.recordRouteChanges(prev, time.UnixMilli(t))
	}
	report(map[string]string{}, 1)
	report(map[string]string{"b": "c"}, 2)
	report(map[string]string{"b": "d"}, 3)
	report(map[string]string{"b": "d"}, 4)
	report(map[string]string{}, 5)
	report(nil, 6)
	report(map[string]string{"b": "c"}, 7)
	report(nil, 8)
	report(map[string]string{}, 9)
	report(map[string]string{"b": "a", "d": "unknown", "c": "c", "unknown": "d"}, 10)
	expected := []RouteChange{
		{At: 5, From: "a", To: "b", Before: "d"},
		{At: 3, From: "a", To: "b", Before: "c", After: "d"},
		{At: 2, From: "a", To: "b", After: "c"},
	}
	if !reflect.DeepEqual(expected, c.routeChanges) {
		t.Fatalf("unexpected transitions: %+v", c.routeChanges)
	}
	restart := Controller{dir: c.dir}
	restart.loadRouteChanges()
	if !reflect.DeepEqual(expected, restart.routeChanges) {
		t.Fatalf("unexpected persisted transitions: %+v", restart.routeChanges)
	}
}

func TestRouteHistoryBound(t *testing.T) {
	c := Controller{dir: t.TempDir(), enrolled: map[string]Enrolled{"a": {}, "b": {}, "c": {}}, routes: map[string]map[string]string{"a": {"b": "c"}}, routeChanges: make([]RouteChange, maxRouteChanges)}
	c.recordRouteChanges(map[string]map[string]string{"a": {}}, time.UnixMilli(123))
	if len(c.routeChanges) != maxRouteChanges || c.routeChanges[0].At != 123 {
		t.Fatalf("newest transition lost or history unbounded")
	}
}
