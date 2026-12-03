package sub

import (
	"encoding/base64"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"
	"github.com/goccy/go-yaml"
	"github.com/konstpic/sharx-code/v2/database/model"
	"github.com/konstpic/sharx-code/v2/database/testdb"
	"github.com/konstpic/sharx-code/v2/web/service"
)

func TestSubscriptionFormatsWithXdrive(t *testing.T) {
	w := world{db: testdb.New(t), clients: map[string]*model.ClientEntity{}, in: map[string]*model.Inbound{}}
	settingService := service.SettingService{}
	if err := settingService.SetBundlesEnabled(false); err != nil {
		t.Fatal(err)
	}
	w.inbound(t, "tcp", 14001, model.VLESS)
	xd := w.inbound(t, "storage", 14002, model.VLESS)
	xd.StreamSettings = `{"network":"xdrive","xdriveSettings":{"service":"s3","remoteFolder":"scope","s3":{"bucket":"bucket","endpoint":"https://storage.example"},"secrets":["test+id","a,b&c"],"xmux":{"maxConnections":2}}}`
	xd.Settings = `{"clients":[],"encryption":"client-key","decryption":"server-key"}`
	if err := w.db.Save(xd).Error; err != nil {
		t.Fatal(err)
	}
	w.client(t, "format", true, "tcp", "storage")
	router := gin.New()
	NewSUBController(router.Group("/"), "/sub/", "/json/", true, "")
	request := func(path, agent, accept string) *httptest.ResponseRecorder {
		req := httptest.NewRequest(http.MethodGet, path, nil)
		req.Header.Set("User-Agent", agent)
		req.Header.Set("Accept", accept)
		out := httptest.NewRecorder()
		router.ServeHTTP(out, req)
		if out.Code != 200 {
			t.Fatalf("%s: status=%d", path, out.Code)
		}
		return out
	}
	out := request("/sub/sub-format?format=base64", "clash.meta/test", "*/*")
	raw, err := base64.StdEncoding.DecodeString(out.Body.String())
	if err != nil {
		t.Fatal(err)
	}
	var found bool
	for _, line := range strings.Split(string(raw), "\n") {
		u, err := url.Parse(line)
		if err != nil || u.Query().Get("type") != "xdrive" {
			continue
		}
		found = true
		var extra struct {
			Service string
			Secrets []string
		}
		if err := json.Unmarshal([]byte(u.Query().Get("extra")), &extra); err != nil || extra.Service != "s3" || len(extra.Secrets) != 2 || extra.Secrets[1] != "a,b&c" || u.Query().Get("encryption") != "client-key" || strings.Contains(line, "server-key") {
			t.Fatal("incomplete or unsafe XDRIVE URI")
		}
	}
	if !found {
		t.Fatal("missing XDRIVE in the regular subscription")
	}
	for _, agent := range []string{"Mozilla/5.0", "Mihomo"} {
		clash := request("/sub/sub-format?format=clash", agent, "text/html")
		var doc struct{ Proxies []map[string]any }
		if !strings.HasPrefix(clash.Header().Get("Content-Type"), "text/yaml") || yaml.Unmarshal(clash.Body.Bytes(), &doc) != nil || len(doc.Proxies) != 1 || doc.Proxies[0]["network"] != "tcp" {
			t.Fatal("invalid Clash YAML response")
		}
	}
	svc := NewSubJsonService("", "", `{"enabled":false,"concurrency":-1,"xudpProxyUDP443":"skip"}`, "", "", NewPanelSubService("example.org"))
	outbound := svc.genVless(xd, []byte(xd.StreamSettings), model.Client{ID: w.clients["format"].UUID})
	var ob struct {
		Mux            map[string]any
		StreamSettings map[string]any
	}
	if err := json.Unmarshal(outbound, &ob); err != nil || ob.Mux["enabled"] != true || ob.Mux["concurrency"] != nil || ob.Mux["xudpProxyUDP443"] != nil || ob.StreamSettings["xdriveSettings"] == nil {
		t.Fatal("invalid XDRIVE JSON subscription")
	}
}
