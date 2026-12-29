package controller

import (
	"strconv"
	"testing"

	"github.com/konstpic/sharx-code/v2/web/rbac"
	"github.com/konstpic/sharx-code/v2/web/service"
)

func TestPanelSettingHistoryPermissions(t *testing.T) {
	t.Setenv("XUI_LOG_FOLDER", t.TempDir())
	e := newHTTPEnv(t)
	s := (&service.SettingService{}).WithActor(e.admin)
	if err := s.SetPort(41119); err != nil {
		t.Fatal(err)
	}
	rows, err := s.SettingHistory()
	if err != nil || len(rows) == 0 {
		t.Fatal(err)
	}
	path := "/panel/setting/history/" + strconv.FormatInt(rows[0].ID, 10)
	reader := e.as(e.user("form-viewer", e.role(rbac.SettingsRead).Id))
	if code, _ := reader.do("GET", path, nil); code != 403 {
		t.Fatalf("history access %d", code)
	}
	editor := e.as(e.user("form-editor", e.role(rbac.SettingsRead, rbac.SettingsUpdate, rbac.AuditRead).Id))
	code, data := editor.do("GET", path, nil)
	if code != 200 || data["success"] != true {
		t.Fatal("preview", code)
	}
	body := map[string]any{"fields": []string{"webPort"}, "currentHash": data["obj"].(map[string]any)["currentHash"]}
	if code, _ := editor.do("POST", path+"/restore", body); code != 403 {
		t.Fatalf("restore without security access %d", code)
	}
	admin := e.as(e.admin.Principal.UserId)
	if code, r := admin.do("POST", path+"/restore", body); code != 200 || r["success"] != true {
		t.Fatal("restore", code)
	}
	if code, _ := admin.do("POST", path+"/restore", body); code != 409 {
		t.Fatal("optimistic conflict", code)
	}
}

func TestPanelSettingHistoryRejectsStaleForm(t *testing.T) {
	e := newHTTPEnv(t)
	user := e.as(e.admin.Principal.UserId)
	code, data := user.do("POST", "/panel/setting/all?withRevision=1", nil)
	if code != 200 || data["success"] != true {
		t.Fatal("load form", code)
	}
	form := data["obj"].(map[string]any)
	version := int(form["settingsRevision"].(float64))
	s := service.SettingService{}
	if err := s.SetPort(43210); err != nil {
		t.Fatal(err)
	}
	code, data = user.do("POST", "/panel/setting/update?expectedRevision="+strconv.Itoa(version), form)
	if code != 200 || data["success"] != false {
		t.Fatal("accepted stale form", code)
	}
	if port, err := s.GetPort(); err != nil || port != 43210 {
		t.Fatal("concurrent change lost", err)
	}
}
