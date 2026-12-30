package api

import (
	"context"
	"encoding/json"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/konstpic/sharx-code/v2/node/amneziawg"
	"github.com/konstpic/sharx-code/v2/node/telemt"
	"github.com/konstpic/sharx-code/v2/util/dockerupdater"
	"github.com/konstpic/sharx-code/v2/util/rollout"
)

func TestDockerUpdaterTriggerManagedWorker(t *testing.T) {
	t.Setenv("XUI_DOCKER_UPDATER_URL", "")
	t.Setenv("XUI_DOCKER_UPDATER_TOKEN", "")
	t.Chdir(t.TempDir()) // keep socket paths within the Unix length limit
	r := gin.New()
	r.GET("/status", func(c *gin.Context) { serveDockerUpdaterStatus(c, "guard.sock", "token") })
	r.POST("/trigger", func(c *gin.Context) { serveDockerUpdaterTrigger(c, "guard.sock", "token") })
	assertResult := func(want int, code string) {
		t.Helper()
		status := httptest.NewRecorder()
		r.ServeHTTP(status, httptest.NewRequest(http.MethodGet, "/status", nil))
		var info struct{ Enabled, RolloutManaged bool }
		if status.Code != http.StatusOK || json.Unmarshal(status.Body.Bytes(), &info) != nil ||
			info.Enabled != (want == http.StatusOK) || info.RolloutManaged != (code == dockerupdater.RolloutManagedCode) {
			t.Fatalf("incorrect sidecar status %+v", info)
		}
		w := httptest.NewRecorder()
		r.ServeHTTP(w, httptest.NewRequest(http.MethodPost, "/trigger", nil))
		var reply struct{ Code string }
		if w.Code != want || json.Unmarshal(w.Body.Bytes(), &reply) != nil || reply.Code != code {
			t.Fatalf("got status %d, code %q, want %d/%q", w.Code, reply.Code, want, code)
		}
	}
	assertResult(http.StatusBadRequest, "")
	socket, err := net.Listen("unix", "guard.sock")
	if err != nil {
		t.Fatal(err)
	}
	defer socket.Close()
	assertResult(http.StatusBadRequest, "")
	if err := os.WriteFile("token", make([]byte, 64), 0600); err != nil {
		t.Fatal(err)
	}
	assertResult(http.StatusConflict, dockerupdater.RolloutManagedCode)
	sidecar := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusOK)
	}))
	defer sidecar.Close()
	t.Setenv("XUI_DOCKER_UPDATER_URL", sidecar.URL)
	assertResult(http.StatusBadRequest, "") // incomplete configuration
	t.Setenv("XUI_DOCKER_UPDATER_TOKEN", "test")
	assertResult(http.StatusOK, "")
}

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

// Exercise the actual rollout sampler, including a failed replacement whose
// supervisor still exists. The fixture uses disposable children and mock tools.
func TestDockerRolloutSamplerRejectsExitedChild(t *testing.T) {
	for _, kind := range []string{"telemt", "awg"} {
		t.Run(kind, func(t *testing.T) {
			s, _ := sidecarStatsFixture(t, kind)
			before := s.rolloutHealth()
			if before.Telemt+before.AWG != 1 {
				t.Fatalf("expected one live child, got %+v", before)
			}
			minimum := rollout.Health{Telemt: before.Telemt, AWG: before.AWG}
			failed := filepath.Join(t.TempDir(), "failed-child")
			if err := os.WriteFile(failed, []byte("#!/bin/sh\nexit 1\n"), 0700); err != nil {
				t.Fatal(err)
			}
			var err error
			if kind == "telemt" {
				t.Setenv("TELEMT_BIN", failed)
				err = s.telemtManager.Apply([]telemt.Payload{{Tag: "sample", Toml: "# new config"}})
			} else {
				t.Setenv("AMNEZIAWG_BIN", failed)
				err = s.amneziawgManager.Apply([]amneziawg.Payload{{Tag: "sample", Iface: "fixture", Conf: "# new config"}})
			}
			if err != nil {
				t.Fatal(err)
			}
			deadline := time.Now().Add(time.Second)
			for minimum.SatisfiedBy(s.rolloutHealth()) {
				if time.Now().After(deadline) {
					t.Fatal("dead child satisfied the rollout baseline")
				}
				time.Sleep(time.Millisecond)
			}
		})
	}
}
