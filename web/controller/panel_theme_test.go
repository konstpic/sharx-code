package controller

import (
	"testing"

	"github.com/konstpic/sharx-code/v2/web/rbac"
	"github.com/konstpic/sharx-code/v2/web/service"
)

func TestPanelMandarinThemePersistence(t *testing.T) {
	e := newHTTPEnv(t)
	admin := e.as(e.admin.Principal.UserId)
	reader := e.as(e.user("theme-viewer", e.role(rbac.DashboardRead).Id))
	for _, name := range []string{"mandarin", "ember", "web"} {
		code, msg := admin.do("POST", "/panel/setting/ui/set", map[string]string{"key": "panelTheme", "value": name})
		if code != 200 || msg["success"] != true {
			t.Fatalf("theme save failed for %s with HTTP %d", name, code)
		}
		code, msg = reader.do("POST", "/panel/setting/ui/get", map[string]string{"key": "panelTheme"})
		theme, _ := msg["obj"].(map[string]any)
		if code != 200 || msg["success"] != true || theme["value"] != name {
			t.Fatalf("panel-wide preference not visible to another session for %s", name)
		}
		// The login page uses the shared setting without an authenticated user.
		if saved, err := (&service.SettingService{}).GetUIPreference("panelTheme"); err != nil || saved != name {
			t.Fatalf("login preference missing for %s: %v", name, err)
		}
	}
}

func TestPanelThemeWriteRequiresGlobalSettingsAccess(t *testing.T) {
	e := newHTTPEnv(t)
	role := e.role(rbac.SettingsUpdate)
	editor := e.as(e.user("theme-editor", role.Id))
	reader := e.as(e.user("theme-reader", e.role(rbac.DashboardRead, rbac.SettingsRead).Id))
	org, err := e.svc.SaveOrg(e.admin, 0, "Scoped", "")
	if err != nil {
		t.Fatal(err)
	}
	blocked := func(name string, patch service.UserPatch) *client {
		t.Helper()
		id := e.user(name, role.Id)
		if _, err := e.svc.UpdateUser(e.admin, id, patch); err != nil {
			t.Fatal(err)
		}
		return e.as(id)
	}
	require := true
	scoped := blocked("theme-scoped", service.UserPatch{OrgId: &org.Id})
	gated := blocked("theme-mfa", service.UserPatch{RequireMFA: &require})
	change := func(c *client, key, value string, want int) {
		t.Helper()
		code, msg := c.do("POST", "/panel/setting/ui/set", map[string]string{"key": key, "value": value})
		if code != want || msg["success"] != (want == 200) {
			t.Fatalf("user %d changed %s: got HTTP %d, want %d", c.id, key, code, want)
		}
	}
	change(editor, "panelTheme", "mandarin", 200)
	for _, c := range []*client{reader, scoped, gated} {
		change(c, "panelTheme", "web", 403)
		if v, err := (&service.SettingService{}).GetUIPreference("panelTheme"); err != nil || v != "mandarin" {
			t.Fatalf("shared theme changed: %q, %v", v, err)
		}
		change(c, "dashboardView", "monitor", 200)
	}
}
