package controller

import (
	"net/http"
	"testing"

	"github.com/konstpic/sharx-code/v2/database"
	"github.com/konstpic/sharx-code/v2/database/model"
	"github.com/konstpic/sharx-code/v2/web/rbac"
	"github.com/konstpic/sharx-code/v2/web/service"
)

func TestDashboardViewIsPersonalAndPreservesLayouts(t *testing.T) {
	e := newHTTPEnv(t)
	admin := e.as(e.admin.Principal.UserId)
	role := e.role(rbac.DashboardRead)
	alice := e.as(e.user("boards-alice", role.Id))
	bob := e.as(e.user("boards-bob", role.Id))

	set := func(c *client, key, value string, success bool) {
		t.Helper()
		code, msg := c.do(http.MethodPost, "/panel/setting/ui/set", map[string]string{"key": key, "value": value})
		if code != http.StatusOK || msg["success"] != success {
			t.Fatalf("user %d set %s=%q: HTTP %d, success=%v", c.id, key, value, code, msg["success"])
		}
	}
	check := func(c *client, key, want string) {
		t.Helper()
		code, msg := c.do(http.MethodPost, "/panel/setting/ui/get", map[string]string{"key": key})
		obj, _ := msg["obj"].(map[string]any)
		if code != http.StatusOK || msg["success"] != true || obj["value"] != want {
			t.Fatalf("user %d read %s: HTTP %d, got %v, want %q", c.id, key, code, obj["value"], want)
		}
	}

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
	set(alice, "dashboardLayout", layout, true)
	check(admin, "dashboardView", "")
	set(admin, "dashboardView", "boards", true)
	check(alice, "dashboardView", "")
	set(alice, "dashboardView", "monitor", true)
	check(e.as(alice.id), "dashboardView", "monitor")
	check(alice, "dashboardLayout", layout)
	check(bob, "dashboardView", "")
	check(admin, "dashboardView", "boards")
	for _, bad := range []string{"", "Monitor", "monitor ", "dashboard"} {
		set(alice, "dashboardView", bad, false)
		check(alice, "dashboardView", "monitor")
	}
	set(alice, "dashboardView", "boards", true)
	set(admin, "dashboardView", "monitor", true)
	check(e.as(alice.id), "dashboardView", "boards")
	check(alice, "dashboardLayout", layout)
	check(admin, "dashboardView", "monitor")
	check(bob, "dashboardView", "")
}
