package controller

import (
	"bytes"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/gin-gonic/gin"
	"github.com/konstpic/sharx-code/v2/database"
	"github.com/konstpic/sharx-code/v2/database/model"
	"github.com/konstpic/sharx-code/v2/util/pairing_outbound"
	"github.com/konstpic/sharx-code/v2/web/service"
)

func TestMultiNodeModeGuardsManagementAndKeepsLocalStatistics(t *testing.T) {
	e := newHTTPEnv(t)
	admin := e.as(e.admin.Principal.UserId)

	n := model.Node{Name: "saved worker", Address: "127.0.0.1:19090", ApiKey: "test"}
	if err := database.GetDB().Create(&n).Error; err != nil {
		t.Fatal(err)
	}
	for _, request := range []struct{ method, path string }{
		{"GET", "/panel/node/list"}, {"GET", "/panel/node/geography"}, {"GET", "/panel/node/secret"},
		{"POST", "/panel/node/add"}, {"POST", "/panel/node/ssh-provision"}, {"POST", "/panel/node/check-connection"},
		{"POST", fmt.Sprintf("/panel/node/del/%d", n.Id)},
		{"GET", "/panel/balancer/list"}, {"POST", "/panel/balancer/ssh-install/1"},
		{"GET", "/panel/mesh/status"}, {"POST", "/panel/xray-core-config-profile/assign-nodes/1"},
		{"POST", "/panel/api/server/installXrayOnNodes/test"}, {"POST", "/panel/api/server/installTelemtOnNodes/test"},
	} {
		status, result := admin.do(request.method, request.path, nil)
		if status != http.StatusConflict || result["code"] != "multi_node_disabled" {
			t.Fatalf("%s %s: %d, %v", request.method, request.path, status, result["code"])
		}
	}
	status, result := admin.do("GET", "/panel/node/client-traffic-per-node", nil)
	obj, ok := result["obj"].(map[string]any)
	if status != http.StatusOK || result["success"] != true || !ok || obj["multiNode"] != false {
		t.Fatal("local traffic matrix unavailable")
	}

	mode := service.SettingService{}
	if err := mode.SetMultiNodeMode(true); err != nil {
		t.Fatal(err)
	}
	status, result = admin.do("GET", "/panel/node/list", nil)
	rows, ok := result["obj"].([]any)
	if status != http.StatusOK || !ok || len(rows) != 1 || rows[0].(map[string]any)["name"] != n.Name {
		t.Fatal("registered node was not retained across the mode change")
	}
	if err := mode.SetMultiNodeMode(false); err != nil {
		t.Fatal(err)
	}
	status, result = admin.do("GET", "/panel/node/list", nil)
	if status != http.StatusConflict || result["code"] != "multi_node_disabled" {
		t.Fatal("existing session can still use the node API after disabling multi-node mode")
	}
}

func TestStandaloneNodeDeepLinks(t *testing.T) {
	e := newHTTPEnv(t)
	for _, tc := range []struct {
		route    string
		redirect bool
	}{
		{"nodes", true}, {"nodes/", true}, {"nodes/geography/", true}, {"nodes/mesh/", true}, {"nodes/balancers/", true},
		{"nodes/index.txt", false}, {"inbounds/", false}, {"nodes-other/", false},
	} {
		rec := httptest.NewRecorder()
		c, _ := gin.CreateTestContext(rec)
		c.Set("base_path", "/private/")
		c.Set(ctxPrincipalKey, e.admin.Principal)
		c.Request = httptest.NewRequest("GET", "/private/panel/"+tc.route, nil)
		if got := redirectStandaloneNodesPage(c); got != tc.redirect {
			t.Errorf("%s redirected: %v", tc.route, got)
		}
		if tc.redirect && (rec.Code != http.StatusFound || rec.Header().Get("Location") != "/private/panel/settings/general/#multi-node-mode") {
			t.Errorf("%s: wrong redirect", tc.route)
		}
	}
	if err := (&service.SettingService{}).SetMultiNodeMode(true); err != nil {
		t.Fatal(err)
	}
	c, _ := gin.CreateTestContext(httptest.NewRecorder())
	c.Request = httptest.NewRequest("GET", "/panel/nodes/", nil)
	if redirectStandaloneNodesPage(c) {
		t.Fatal("enabled page redirected")
	}
}

func TestStandaloneRejectsAuthenticatedWorkerTraffic(t *testing.T) {
	e := newHTTPEnv(t)
	pairing := service.PanelPairingService{}
	pairing.Reset()
	t.Cleanup(pairing.Reset)
	key, err := pairing.GetOutboundHMACKey()
	if err != nil {
		t.Fatal(err)
	}
	n := model.Node{Name: "worker", Address: "127.0.0.1:19090", ApiKey: "test", Enable: true}
	if err := database.GetDB().Create(&n).Error; err != nil {
		t.Fatal(err)
	}
	for _, endpoint := range []string{"push-geo", "push-logs", "pull-xray-config"} {
		body, _ := json.Marshal(map[string]any{"nodeId": n.Id, "lat": 1, "lng": 2, "entries": []any{map[string]string{"msg": "probe"}}})
		req, err := http.NewRequest("POST", e.srv.URL+"/panel/api/node/"+endpoint, bytes.NewReader(body))
		if err != nil {
			t.Fatal(err)
		}
		req.Header.Set("X-Sharx-Signature", "v1="+pairing_outbound.SignBody(key, body))
		res, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		res.Body.Close()
		if res.StatusCode != http.StatusConflict {
			t.Errorf("%s: HTTP %d", endpoint, res.StatusCode)
		}
	}
}
