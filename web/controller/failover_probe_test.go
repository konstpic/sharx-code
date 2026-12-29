package controller

import (
	"testing"

	"github.com/konstpic/sharx-code/v2/database"
	"github.com/konstpic/sharx-code/v2/web/service"
)

// Exercise the read-modify-write procedure in the balancer wiki over the panel API.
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
