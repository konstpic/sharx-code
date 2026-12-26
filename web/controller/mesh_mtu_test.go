package controller

import (
	"encoding/json"
	"net/http"
	"path/filepath"
	"testing"

	"github.com/konstpic/sharx-code/v2/web/service"
)

// The settings response carries what is stored, not what was sent: a request
// that leaves the MTU fields out inherits them, and a client must not read
// the answer as "0".
func TestMeshSettingsResponseCarriesInheritedMTU(t *testing.T) {
	e := newHTTPEnv(t)
	admin := e.as(e.admin.Principal.UserId)
	t.Setenv("XUI_MESH_STATE_DIR", filepath.Join(t.TempDir(), "mesh"))
	mode := service.SettingService{}
	if err := mode.SetMultiNodeMode(true); err != nil {
		t.Fatal(err)
	}
	post := func(body string) map[string]any {
		t.Helper()
		status, result := admin.do("POST", "/panel/mesh/settings", json.RawMessage(body))
		if status != http.StatusOK || result["success"] != true {
			t.Fatalf("%s: %d %v", body, status, result["msg"])
		}
		obj, _ := result["obj"].(map[string]any)
		return obj
	}
	if obj := post(`{"enabled":false,"interval":30,"mtu":1360,"mtu_auto":true}`); obj["mtu"] != 1360.0 || obj["mtu_auto"] != true {
		t.Fatalf("saved settings: %v", obj)
	}
	// A client that predates the MTU settings sends neither field.
	if obj := post(`{"enabled":false,"interval":30}`); obj["mtu"] != 1360.0 || obj["mtu_auto"] != true {
		t.Fatalf("inherited settings: %v", obj)
	}
	if obj := post(`{"enabled":false,"interval":30,"mtu_auto":false}`); obj["mtu"] != 1360.0 || obj["mtu_auto"] != false {
		t.Fatalf("half-inherited settings: %v", obj)
	}
	// An invalid request is still refused and stores nothing.
	status, result := admin.do("POST", "/panel/mesh/settings", json.RawMessage(`{"enabled":false,"interval":30,"mtu":1421}`))
	if status != http.StatusOK || result["success"] == true {
		t.Fatalf("out-of-range mtu accepted: %d %v", status, result)
	}
	if obj := post(`{"enabled":false,"interval":30}`); obj["mtu"] != 1360.0 || obj["mtu_auto"] != false {
		t.Fatalf("settings after a refused request: %v", obj)
	}
}
