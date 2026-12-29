package api

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"
	"github.com/konstpic/sharx-code/v2/util/rollout"
)

func TestDockerRolloutRequiresWorkerAuthentication(t *testing.T) {
	s := Server{}
	r := gin.New()
	r.Use(s.authMiddleware())
	r.POST("/api/v1/docker-updater/rollout", s.dockerRollout)
	w := httptest.NewRecorder()
	r.ServeHTTP(w, httptest.NewRequest(http.MethodPost, "/api/v1/docker-updater/rollout", nil))
	if w.Code != http.StatusUnauthorized {
		t.Fatal("route did not require panel credentials")
	}
}

func TestDockerRolloutChecksHealthImmediatelyBeforeCommit(t *testing.T) {
	for _, tc := range []struct {
		name   string
		change func(*rollout.Result)
		want   int
	}{
		{"healthy", func(*rollout.Result) {}, 200},
		{"mesh", func(r *rollout.Result) { r.Mesh = false }, 409},
		{"etcd", func(r *rollout.Result) { r.Etcd = false }, 409},
		{"version", func(r *rollout.Result) { r.Version = "2.18.0" }, 409},
		{"Xray", func(r *rollout.Result) { r.Xray = false }, 409},
		{"telemt", func(r *rollout.Result) { r.Telemt-- }, 409},
		{"awg", func(r *rollout.Result) { r.AWG-- }, 409},
		{"web", func(r *rollout.Result) { r.Web-- }, 409},
	} {
		t.Run(tc.name, func(t *testing.T) {
			body := `{"jobId":"aabbccddeeff","action":"confirm","target":"2.18.1","minimum":{"mesh":true,"etcd":true,"xray":true,"telemt":3,"awg":2,"web":1}}`
			result := rollout.Result{Mesh: true, Etcd: true, Version: "2.18.1", Xray: true, Telemt: 3, AWG: 2, Web: 1}
			tc.change(&result)
			called := false
			guard := func(_ context.Context, r rollout.Request) (rollout.Result, error) {
				called = true
				return rollout.Result{JobID: r.JobID, State: rollout.Confirmed}, nil
			}
			r := gin.New()
			r.POST("/rollout", func(c *gin.Context) {
				serveRollout(c, func() rollout.Result { return result }, guard)
			})
			w := httptest.NewRecorder()
			r.ServeHTTP(w, httptest.NewRequest(http.MethodPost, "/rollout", strings.NewReader(body)))
			if w.Code != tc.want || called != (tc.want == 200) {
				t.Fatalf("status %d, guard invoked %t", w.Code, called)
			}
			var actual rollout.Result
			if called && (json.Unmarshal(w.Body.Bytes(), &actual) != nil || actual.State != rollout.Confirmed || actual.Version != result.Version || !actual.Xray) {
				t.Fatal("missing confirmation or health evidence")
			}
		})
	}
}
