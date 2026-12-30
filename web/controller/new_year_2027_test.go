package controller

import (
	"net/http/httptest"
	"testing"

	"github.com/gin-gonic/gin"
	"github.com/konstpic/sharx-code/v2/database/model"
	"github.com/konstpic/sharx-code/v2/web/rbac"
	"github.com/konstpic/sharx-code/v2/web/service"
	"github.com/konstpic/sharx-code/v2/web/session"
)

func TestNewYearSessionOnly(t *testing.T) {
	e := newHTTPEnv(t)
	const path = "/panel/setting/newYear2027"
	if code, _ := e.anonymous().do("POST", path, nil); code == 200 {
		t.Fatal("anonymous greeting")
	}
	reader := e.as(e.user("greeting-reader", e.role(rbac.DashboardRead).Id))
	_, me := reader.do("GET", "/panel/rbac/me", nil)
	obj, _ := me["obj"].(map[string]any)
	available, ok := obj["newYear2027"].(bool)
	if !ok {
		t.Fatal("missing availability in /me")
	}
	if code, _ := reader.do("GET", path, nil); code == 200 {
		t.Fatal("GET must not consume a greeting")
	}
	for _, expected := range []bool{available, false} {
		code, msg := reader.do("POST", path, map[string]any{"userId": e.admin.Principal.UserId})
		obj, _ := msg["obj"].(map[string]any)
		if code != 200 || msg["success"] != true || obj["show"] != expected {
			t.Fatalf("expected show=%v, got %d %v", expected, code, obj["show"])
		}
	}
	c, _ := gin.CreateTestContext(httptest.NewRecorder())
	c.Set(ctxPrincipalKey, &service.Principal{UserId: reader.id, Enabled: true})
	session.SetRequestLoginUser(c, &model.User{Id: reader.id})
	if newYearSessionUser(c) != 0 {
		t.Fatal("API token consumed a browser notification")
	}
}
