package api

import (
	"encoding/json"
	"net/http/httptest"
	"reflect"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"
	"github.com/konstpic/sharx-code/v2/node/amneziawg"
	"github.com/konstpic/sharx-code/v2/node/telemt"
	"github.com/konstpic/sharx-code/v2/node/telemtweb"
	"github.com/konstpic/sharx-code/v2/node/xray"
)

func TestAuditApplyStatus(t *testing.T) {
	s := &Server{amneziawgManager: amneziawg.NewManager(), telemtManager: telemt.NewManager(), telemtWebManager: telemtweb.NewManager(t.TempDir())}
	for _, tc := range []struct {
		name, body string
		code       int
		partial    bool
		want       map[string]string
	}{
		{"mtu", `{"amneziawg":[{"tag":"example","mtu":1}]}`, 500, false, map[string]string{"amneziawg": "failed"}},
		{"partial", `{"telemt":[],"amneziawg":[{"tag":"example","mtu":1}],"telemtWeb":[]}`, 500, true, map[string]string{"telemt": "applied", "amneziawg": "failed", "telemtWeb": "applied"}},
		{"invalid", `{"telemt":{},"telemtWeb":null}`, 400, false, map[string]string{"telemt": "invalid"}},
		{"web", `{"telemtWeb":[{"domain":"example.test","backend":"127.0.0.1:8000","frontPort":80},{"domain":"example.org","backend":"127.0.0.1:8001","frontPort":443}]}`, 500, false, map[string]string{"telemtWeb": "failed"}},
		{"clear", `{"telemt":null,"amneziawg":[]}`, 200, false, map[string]string{"amneziawg": "applied"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			w := httptest.NewRecorder()
			ctx, _ := gin.CreateTestContext(w)
			ctx.Request = httptest.NewRequest("POST", "/api/v1/apply-sidecars", strings.NewReader(tc.body))
			s.applySidecars(ctx)
			var result struct {
				Components map[string]string
				Partial    bool
				Error      string
			}
			if err := json.Unmarshal(w.Body.Bytes(), &result); err != nil {
				t.Fatal(err)
			}
			if w.Code != tc.code || result.Partial != tc.partial || !reflect.DeepEqual(result.Components, tc.want) || (result.Error == "") != (tc.code == 200) {
				t.Errorf("HTTP %d: %s", w.Code, w.Body.String())
			}
		})
	}
}

func TestCombinedApplyFailure(t *testing.T) {
	for _, tc := range []struct {
		xray, message string
		partial       bool
	}{
		{"applied", "", true},
		{"failed", "invalid config", false},
	} {
		status := new(Server).applySidecarPayloads(nil, json.RawMessage("[]"), nil)
		status.record("xray", tc.xray, tc.message)
		w := httptest.NewRecorder()
		ctx, _ := gin.CreateTestContext(w)
		var result struct {
			Partial    bool
			Components map[string]string
		}
		if !status.writeFailure(ctx) || w.Code != 500 || json.Unmarshal(w.Body.Bytes(), &result) != nil || result.Partial != tc.partial || result.Components["xray"] != tc.xray || result.Components["amneziawg"] != "unavailable" {
			t.Errorf("unexpected response %d: %s", w.Code, w.Body.String())
		}
	}
}

func TestApplyConfigKeepsIndependentSidecarSuccess(t *testing.T) {
	s := &Server{xrayManager: &xray.Manager{}, telemtManager: telemt.NewManager()}
	w := httptest.NewRecorder()
	ctx, _ := gin.CreateTestContext(w)
	ctx.Request = httptest.NewRequest("POST", "/api/v1/apply-config", strings.NewReader(`{"config":false,"telemt":[]}`))
	s.applyConfig(ctx)
	var result struct {
		Partial    bool
		Components map[string]string
	}
	if w.Code != 500 || json.Unmarshal(w.Body.Bytes(), &result) != nil || !result.Partial || result.Components["telemt"] != "applied" || result.Components["xray"] != "failed" {
		t.Fatalf("unexpected combined response %d: %s", w.Code, w.Body.String())
	}
	if _, ok := s.telemtManager.ReplaySnapshotForRestart(); !ok {
		t.Fatal("independent sidecar update was lost")
	}
}
