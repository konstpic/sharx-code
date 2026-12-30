package controller

import (
	"testing"

	"github.com/konstpic/sharx-code/v2/database"
	"github.com/konstpic/sharx-code/v2/web/service"
)

// Existing full settings clients can still configure the probe.
func TestFailoverProbeSettingsRoundTrip(t *testing.T) {
	t.Setenv("XUI_LOG_FOLDER", t.TempDir())
	e := newHTTPEnv(t)
	// The panel also normalizes the Xray log template on save. No local
	// core should be launched by this HTTP test.
	if err := database.GetDB().Exec(`INSERT INTO settings (key, value) VALUES ('xrayTemplateConfig', '') ON CONFLICT (key) DO UPDATE SET value = EXCLUDED.value`).Error; err != nil {
		t.Fatal(err)
	}
	admin := e.as(e.admin.Principal.UserId)
	const title = "Keep this title"
	if err := database.GetDB().Exec(`INSERT INTO settings (key, value) VALUES ('subTitle', ?) ON CONFLICT (key) DO UPDATE SET value = EXCLUDED.value`, title).Error; err != nil {
		t.Fatal(err)
	}
	read := func() map[string]any {
		t.Helper()
		status, response := admin.do("POST", "/panel/setting/all", nil)
		settings, ok := response["obj"].(map[string]any)
		if status != 200 || response["success"] != true || !ok || settings["subTitle"] != title {
			t.Fatal("expected current settings with original title")
		}
		return settings
	}
	settings := read()
	const destination = "https://probe.example.org/generate_204"
	settings["subJsonFailoverProbeDestination"] = destination
	settings["subJsonFailoverProbeInterval"] = "75s"
	settings["subJsonFailoverProbeTimeout"] = "8s"
	status, response := admin.do("POST", "/panel/setting/update", settings)
	if status != 200 || response["success"] != true {
		t.Fatalf("settings update failed: %d %v", status, response["msg"])
	}
	saved := read()
	for _, key := range []string{"subJsonFailoverProbeDestination", "subJsonFailoverProbeInterval", "subJsonFailoverProbeTimeout"} {
		if saved[key] != settings[key] {
			t.Errorf("%s did not survive update", key)
		}
	}
	d, interval, timeout := (&service.SettingService{}).GetSubJsonFailoverProbe()
	if d != destination || interval != "75s" || timeout != "8s" {
		t.Fatal("subscription builder did not receive the updated probe settings")
	}
}

func TestFailoverProbePartialUpdate(t *testing.T) {
	e := newHTTPEnv(t)
	admin := e.as(e.admin.Principal.UserId)
	reader := e.as(e.user("probeviewer", e.role("settings:read").Id))
	const path = "/panel/setting/failover-probe"
	const dest = "https://probe.example.org/204"
	const title = "Keep this title"
	if err := database.GetDB().Exec(`INSERT INTO settings (key, value) VALUES ('subTitle', ?) ON CONFLICT (key) DO UPDATE SET value = EXCLUDED.value`, title).Error; err != nil {
		t.Fatal(err)
	}
	if code, _ := reader.do("POST", path, map[string]string{"interval": "30s"}); code != 403 {
		t.Fatalf("reader update: got HTTP %d", code)
	}
	for _, tc := range []struct {
		payload map[string]string
		valid   bool
		timeout string
	}{
		{map[string]string{"destination": dest, "interval": " 75s ", "timeout": "15s"}, true, "15s"},
		{map[string]string{"timeout": "8s"}, true, "8s"},
		{map[string]string{"interval": "-1s", "timeout": "7s"}, false, "8s"},
		{map[string]string{"destination": "file:///invalid", "timeout": "6s"}, false, "8s"},
		{map[string]string{"destination": "https://user:pass@probe.example.org"}, false, "8s"},
		{map[string]string{"destination": "https://probe.example.org:99999"}, false, "8s"},
		{map[string]string{"timeout": "0"}, false, "8s"},
		{map[string]string{"subTitle": "Should not be set", "interval": "1m"}, false, "8s"},
		{map[string]string{"timeout": ""}, true, ""},
	} {
		code, response := admin.do("POST", path, tc.payload)
		if code != 200 || response["success"] != tc.valid {
			t.Fatalf("unexpected save result for %v: %d %v", tc.payload, code, response["msg"])
		}
		code, response = reader.do("GET", path, nil)
		obj, ok := response["obj"].(map[string]any)
		if code != 200 || !ok || len(obj) != 3 || obj["destination"] != dest || obj["interval"] != "75s" || obj["timeout"] != tc.timeout {
			t.Fatalf("unexpected read after %v: HTTP %d %#v", tc.payload, code, obj)
		}
	}
	svc := service.SettingService{}
	if got, err := svc.GetSubTitle(); err != nil || got != title {
		t.Fatal("unrelated setting overwritten")
	}
	if d, i, timeout := svc.GetSubJsonFailoverProbe(); d != dest || i != "75s" || timeout != "" {
		t.Fatal("subscription builder did not get saved settings")
	}
}

func TestFailoverProbeEditsByTwoAdministrators(t *testing.T) {
	e := newHTTPEnv(t)
	admin := e.as(e.admin.Principal.UserId)
	editor := e.as(e.user("probeeditor", e.role("settings:read", "settings:update").Id))
	const path = "/panel/setting/failover-probe"
	const dest = "https://probe.example.org/204"
	// Both editors open the same form before the first change. The second
	// form must send only its modified fields, preserving newer values.
	for _, c := range []*client{admin, editor} {
		if code, r := c.do("GET", path, nil); code != 200 || r["success"] != true {
			t.Fatal("cannot read initial probe settings")
		}
	}
	if code, r := admin.do("POST", path, map[string]string{"destination": dest, "interval": "75s"}); code != 200 || r["success"] != true {
		t.Fatal("first save failed")
	}
	if code, r := editor.do("POST", path, map[string]string{"timeout": "8s"}); code != 200 || r["success"] != true {
		t.Fatalf("second save failed: %v", r["msg"])
	}
	d, i, timeout := (&service.SettingService{}).GetSubJsonFailoverProbe()
	if d != dest || i != "75s" || timeout != "8s" {
		t.Fatal("second save clobbered an unrelated edit")
	}
}

func TestFailoverProbeLegacyFullSettingsSave(t *testing.T) {
	t.Setenv("XUI_LOG_FOLDER", t.TempDir())
	e := newHTTPEnv(t)
	admin := e.as(e.admin.Principal.UserId)
	db := database.GetDB()
	if err := db.Exec(`INSERT INTO settings (key, value) VALUES
		('xrayTemplateConfig',''),('subJsonFailoverProbeDestination','file:///invalid'),
		('subJsonFailoverProbeInterval','0s'),('subJsonFailoverProbeTimeout','-5s')
		ON CONFLICT (key) DO UPDATE SET value = EXCLUDED.value`).Error; err != nil {
		t.Fatal(err)
	}
	read := func() map[string]any {
		t.Helper()
		code, res := admin.do("POST", "/panel/setting/all", nil)
		obj, ok := res["obj"].(map[string]any)
		if code != 200 || !ok || res["success"] != true {
			t.Fatal("read settings failed")
		}
		return obj
	}
	form := read()
	if form["subJsonFailoverProbeDestination"] != "file:///invalid" || form["subJsonFailoverProbeInterval"] != "0s" {
		t.Fatal("legacy values missing from initial form")
	}
	form["subTitle"] = "Changed title"
	if code, res := admin.do("POST", "/panel/setting/update", form); code != 200 || res["success"] != true {
		t.Fatalf("unrelated change blocked by legacy values: %v", res["msg"])
	}
	saved := read()
	if saved["subTitle"] != "Changed title" {
		t.Fatal("unrelated setting was not saved")
	}
	saved["subJsonFailoverProbeInterval"] = "-30s"
	saved["subTitle"] = "Must not be saved"
	if code, res := admin.do("POST", "/panel/setting/update", saved); code != 200 || res["success"] != false {
		t.Fatal("changed invalid interval accepted")
	}
	if read()["subTitle"] != "Changed title" {
		t.Fatal("invalid update caused a partial save")
	}
}
