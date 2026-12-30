package controller

import (
	"testing"

	"github.com/konstpic/sharx-code/v2/web/rbac"
)

func TestMonitorHistoryPermissionsAndParameters(t *testing.T) {
	e := newHTTPEnv(t)
	const path = "/panel/api/server/monitorHistory"
	for i, p := range []string{rbac.DashboardRead, rbac.NodesRead} {
		c := e.as(e.user([]string{"dashonly", "nodesonly"}[i], e.role(p).Id))
		if code, _ := c.do("GET", path, nil); code != 403 {
			t.Errorf("%s alone got %d", p, code)
		}
	}
	c := e.as(e.user("monitorreader", e.role(rbac.DashboardRead, rbac.NodesRead).Id))
	for q, want := range map[string]int{"?hours=1": 200, "?hours=0": 400, "?hours=2": 400, "?hours=x": 400, "?nodeId=0": 400, "?nodeId=-1": 400, "?nodeId=abc": 400, "?nodeId=9999": 404} {
		code, b := c.do("GET", path+q, nil)
		if code != want || (code == 200 && b["success"] != true) {
			t.Errorf("%s got %d, want %d", q, code, want)
		}
	}
}
func TestMonitorUnknownResources(t *testing.T) {
	if statusHostCpuPercent(nil) != -1 || statusHostCpuPercent(map[string]any{"hostCpu": 0.0}) != 0 {
		t.Fatal("CPU missing versus idle")
	}
	for _, v := range []any{nil, -1.0, 12.0, "0"} {
		if p, _, _ := statusUsage(map[string]any{"hostMem": map[string]any{"current": v, "total": 10.0}}, "hostMem"); p != -1 {
			t.Errorf("accepted invalid reading %v", v)
		}
	}
	if p, u, v := statusUsage(map[string]any{"hostDisk": map[string]any{"current": 0.0, "total": 10.0}}, "hostDisk"); p != 0 || u != 0 || v != 10 {
		t.Fatal("empty disk")
	}
}
