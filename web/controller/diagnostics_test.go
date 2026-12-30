package controller

import (
	"encoding/pem"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/konstpic/sharx-code/v2/web/rbac"
	"github.com/konstpic/sharx-code/v2/web/service"
)

func TestDiagnosticsPermissionAndRevisionAccess(t *testing.T) {
	e := newHTTPEnv(t)
	user := e.as(e.user("observer", e.role(rbac.NodesRead, rbac.BalancersRead, rbac.XrayRead).Id))
	for _, path := range []string{"node/check-ip/1", "node/check/1", "node/checkAll", "balancer/check-ip/1", "xray/history/1/restore"} {
		if code, _ := user.do("POST", "/panel/"+path, nil); code != 403 {
			t.Fatalf("%s got %d", path, code)
		}
	}
	for _, path := range []string{"xray/history", "xray/history/1", "api/server/certificates", "api/server/core-releases"} {
		if code, _ := user.do("GET", "/panel/"+path, nil); code != 403 {
			t.Fatalf("%s got %d", path, code)
		}
	}
	audit := e.as(e.user("inspector", e.role(rbac.AuditRead, rbac.XrayRead).Id))
	if code, body := audit.do("GET", "/panel/xray/history", nil); code != 200 || body["success"] != true {
		t.Fatalf("history denied %d", code)
	}
	if code, _ := audit.do("POST", "/panel/xray/history/1/restore", nil); code != 403 {
		t.Fatalf("audit reader allowed to restore %d", code)
	}
}
func TestDiagnosticCooldown(t *testing.T) {
	g := probeGate{until: map[string]time.Time{}}
	now := time.Now()
	if !g.start("one", now) || g.start("one", now.Add(time.Minute)) {
		t.Fatal("concurrent admission")
	}
	g.end("one")
	if g.start("one", now) || !g.start("one", now.Add(time.Minute)) {
		t.Fatal("bad cooldown")
	}
	for _, key := range []string{"a", "b", "c", "d", "e", "f", "g"} {
		if !g.start(key, now) {
			t.Fatal("early refusal")
		}
	}
	if g.start("overflow", now) {
		t.Fatal("too many active probes")
	}
}
func TestDiagnosticsCertificate(t *testing.T) {
	s := httptest.NewTLSServer(http.NotFoundHandler())
	defer s.Close()
	path := filepath.Join(t.TempDir(), "leaf.pem")
	if got := certificate("panel", "", nil); got.State != "unconfigured" {
		t.Fatal(got)
	}
	if got := certificate("panel", path, nil); got.State != "unavailable" {
		t.Fatal(got)
	}
	if err := os.WriteFile(path, pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: s.Certificate().Raw}), 0600); err != nil {
		t.Fatal(err)
	}
	if got := certificate("panel", path, nil); got.Expires != s.Certificate().NotAfter.Unix() {
		t.Fatal(got)
	}
}

type coreTransport struct{ n atomic.Int32 }

func (t *coreTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	t.n.Add(1)
	payload := "{\"tag_name\":\"v2.1.0\",\"body\":\"notes\"}"
	if strings.HasSuffix(req.URL.Path, "/tags") {
		payload = `[{"name":"v2.0.0-beta"},{"name":"v1.2.3"}]`
	}
	if strings.Contains(req.URL.Path, "telemt") {
		payload = `{"tag_name":"3.5.9","prerelease":true}`
	}
	return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(payload))}, nil
}
func TestCoreReleaseCacheAndVersions(t *testing.T) {
	cache := releaseCache{}
	tr := &coreTransport{}
	client := &http.Client{Transport: tr}
	rows := cache.list(client)
	cache.list(client)
	if len(rows) != 5 || tr.n.Load() != 5 || rows[0].Notes != "notes" || rows[2].Latest != "" || rows[3].Latest != "v1.2.3" {
		t.Fatal("release filtering or caching failed")
	}
}

func TestConfigRevisionOverHTTP(t *testing.T) {
	e := newHTTPEnv(t)
	user := e.as(e.user("revision-editor", e.role(rbac.XrayRead, rbac.AuditRead, rbac.XrayUpdate).Id))
	if err := service.ResetTemplateAs(e.admin); err != nil {
		t.Fatal(err)
	}
	if err := service.SaveTemplateAs(e.admin, `{"log":{"loglevel":"debug"}}`); err != nil {
		t.Fatal(err)
	}
	code, data := user.do("GET", "/panel/xray/history", nil)
	rows, ok := data["obj"].([]any)
	if code != 200 || !ok || len(rows) == 0 {
		t.Fatal("history list")
	}
	first := rows[0].(map[string]any)
	for _, key := range []string{"previous", "current", "replacement", "currentHash"} {
		if _, ok := first[key]; ok {
			t.Fatal("sensitive content in list", key)
		}
	}
	path := "/panel/xray/history/" + strconv.Itoa(int(first["id"].(float64)))
	code, data = user.do("GET", path, nil)
	if code != 200 {
		t.Fatal("preview", code)
	}
	input := map[string]any{"currentHash": data["obj"].(map[string]any)["currentHash"]}
	code, data = user.do("POST", path+"/restore", input)
	if code != 200 || data["success"] != true {
		t.Fatal("restore", code)
	}
	if code, _ := user.do("POST", path+"/restore", input); code != 409 {
		t.Fatal("stale restore", code)
	}
	rowsAfter, err := service.ListConfigRevisions(1, 0)
	if err != nil || len(rowsAfter) == 0 || rowsAfter[0].Actor != "revision-editor" {
		t.Fatal("incorrect restore actor", err)
	}
}
