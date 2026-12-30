package controller

import (
	"net/http"
	"testing"

	"github.com/konstpic/sharx-code/v2/database"
	"github.com/konstpic/sharx-code/v2/database/model"
	"github.com/konstpic/sharx-code/v2/web/rbac"
	"github.com/konstpic/sharx-code/v2/web/service"
)

func (c *client) setDashboardPref(key, value string, success bool) {
	t := c.env.t
	t.Helper()
	code, msg := c.do(http.MethodPost, "/panel/setting/ui/set", map[string]string{"key": key, "value": value})
	if code != http.StatusOK || msg["success"] != success {
		t.Fatalf("user %d set %s=%q: HTTP %d, success=%v", c.id, key, value, code, msg["success"])
	}
}

func (c *client) checkDashboardPref(key, want string) {
	t := c.env.t
	t.Helper()
	code, msg := c.do(http.MethodPost, "/panel/setting/ui/get", map[string]string{"key": key})
	obj, _ := msg["obj"].(map[string]any)
	if code != http.StatusOK || msg["success"] != true || obj["value"] != want {
		t.Fatalf("user %d read %s: HTTP %d, got %v, want %q", c.id, key, code, obj["value"], want)
	}
}

func TestDashboardViewIsPersonalAndPreservesLayouts(t *testing.T) {
	e := newHTTPEnv(t)
	admin := e.as(e.admin.Principal.UserId)
	role := e.role(rbac.DashboardRead)
	alice := e.as(e.user("boards-alice", role.Id))
	bob := e.as(e.user("boards-bob", role.Id))

	// Simulate an existing shared preference. Unlike legacy layouts, the new
	// view must never be inherited, even by the administrator.
	if err := database.GetDB().Create(&model.Setting{Key: "dashboardView", Value: "monitor"}).Error; err != nil {
		t.Fatal(err)
	}
	s := &service.SettingService{}
	if err := s.SetUIPreference("dashboardView", "boards"); err == nil {
		t.Fatal("accepted a global choice of dashboard")
	}
	if _, err := s.GetUIPreference("dashboardView"); err == nil {
		t.Fatal("read dashboard choice without a user")
	}
	const layout = `{"boards":[{"id":"traffic","widgets":["nodes","cpu"]}]}`
	alice.setDashboardPref("dashboardLayout", layout, true)
	admin.checkDashboardPref("dashboardView", "")
	admin.setDashboardPref("dashboardView", "boards", true)
	alice.checkDashboardPref("dashboardView", "")
	alice.setDashboardPref("dashboardView", "monitor", true)
	e.as(alice.id).checkDashboardPref("dashboardView", "monitor")
	alice.checkDashboardPref("dashboardLayout", layout)
	bob.checkDashboardPref("dashboardView", "")
	admin.checkDashboardPref("dashboardView", "boards")
	for _, bad := range []string{"", "Monitor", "monitor ", "dashboard"} {
		alice.setDashboardPref("dashboardView", bad, false)
		alice.checkDashboardPref("dashboardView", "monitor")
	}
	alice.setDashboardPref("dashboardView", "boards", true)
	admin.setDashboardPref("dashboardView", "monitor", true)
	e.as(alice.id).checkDashboardPref("dashboardView", "boards")
	alice.checkDashboardPref("dashboardLayout", layout)
	admin.checkDashboardPref("dashboardView", "monitor")
	bob.checkDashboardPref("dashboardView", "")
}

func TestDashboardWorkspacePreservesNewBoardsAcrossLegacyAutosaves(t *testing.T) {
	e := newHTTPEnv(t)
	role := e.role(rbac.DashboardRead)
	alice := e.as(e.user("workspace-alice", role.Id))
	oldTab := e.as(alice.id)
	bob := e.as(e.user("workspace-bob", role.Id))
	const (
		workspace = "dashboardWorkspace"
		layout    = "dashboardLayout"
		shared    = `{"version":1,"order":["logs"]}`
		mine      = `{"id":"mine","name":"Mine","layout":` + shared + `}`
		copyBoard = `{"id":"copy","name":"Copy","layout":` + shared + `}`
		network   = `{"id":"network","name":"Network","preset":"monitor","layout":{"version":1,"order":[]},"enabled":[]}`
		personal  = `{"version":2,"activeId":"mine","boards":[` + mine + `]}`
		updated   = `{"version":2,"activeId":"copy","boards":[` + mine + `,` + copyBoard + `]}`
		monitor   = `{"version":2,"activeId":"network","boards":[` + mine + `,` + copyBoard + `,` + network + `]}`
	)
	s := &service.SettingService{}
	if err := s.SetUIPreference(workspace, monitor); err == nil {
		t.Fatal("accepted a global workspace")
	}
	if _, err := s.GetUIPreference(workspace); err == nil {
		t.Fatal("read workspace without a user")
	}
	if err := database.GetDB().Create(&model.Setting{Key: workspace, Value: monitor}).Error; err != nil {
		t.Fatal(err)
	}
	alice.checkDashboardPref(workspace, "")
	if err := s.SetUIPreference(layout, shared); err != nil {
		t.Fatal(err)
	}
	bob.checkDashboardPref(workspace, shared)
	oldTab.setDashboardPref(layout, personal, true)
	alice.checkDashboardPref(workspace, personal)
	oldTab.setDashboardPref(layout, updated, true)
	alice.checkDashboardPref(workspace, updated)
	var records int64
	if err := database.GetDB().Model(&model.Setting{}).Where("key LIKE ?", workspace+":user:%").Count(&records).Error; err != nil {
		t.Fatal(err)
	}
	if records != 0 {
		t.Fatal("reading a legacy layout persisted a workspace")
	}

	// Once Alice has saved, her older tab only sees and edits its own format.
	alice.setDashboardPref(workspace, monitor, true)
	oldTab.checkDashboardPref(layout, updated)
	oldTab.setDashboardPref(layout, personal, true)
	oldTab.checkDashboardPref(layout, personal)
	e.as(alice.id).checkDashboardPref(workspace, monitor)
	bob.checkDashboardPref(workspace, shared)
	bob.setDashboardPref(workspace, updated, true)
	bob.checkDashboardPref(workspace, updated)
	alice.checkDashboardPref(workspace, monitor)

	// A stored empty workspace is distinct from a missing preference.
	bob.setDashboardPref(workspace, "", true)
	bob.checkDashboardPref(workspace, "")
	bob.checkDashboardPref(layout, shared)
}
