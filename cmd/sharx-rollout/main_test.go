package main

import (
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/konstpic/sharx-code/v2/util/rollout"
)

type fakeEngine struct {
	mu                      sync.Mutex
	fail, oldFail, pullFail bool
	installs                []string
}

func (f *fakeEngine) current() (string, error) { return "old", nil }
func (f *fakeEngine) pull(string) (string, error) {
	if f.pullFail {
		return "", errors.New("pull failed")
	}
	return "new", nil
}
func (f *fakeEngine) replace(ref string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.installs = append(f.installs, ref)
	if ref == "new" && f.fail || ref == "old" && f.oldFail {
		return errors.New("replace failed")
	}
	return nil
}
func (f *fakeEngine) expect(t *testing.T, sequence string) {
	t.Helper()
	f.mu.Lock()
	defer f.mu.Unlock()
	if strings.Join(f.installs, ",") != sequence {
		t.Fatalf("installs %v, want %s", f.installs, sequence)
	}
}

func newTestGuard(t *testing.T, e engine) *guard {
	return &guard{engine: e, journal: filepath.Join(t.TempDir(), "state.json"), token: "test-local-token", window: time.Minute}
}

func command(action string) rollout.Request {
	r := rollout.Request{Action: action, JobID: "123456abcdef", Target: "2.18.1"}
	if action == "start" || action == "confirm" {
		r.Minimum = &rollout.Health{Xray: true}
	}
	return r
}

func (g *guard) wait(t *testing.T, want string) {
	t.Helper()
	for range 500 {
		if state, err := g.process(command("status")); err == nil && state == want {
			return
		}
		time.Sleep(5 * time.Millisecond)
	}
	t.Fatalf("guard did not reach %s", want)
}

func TestGuardAuthenticatedNarrowRPC(t *testing.T) {
	g := newTestGuard(t, &fakeEngine{})
	for _, tc := range []struct {
		auth, body string
		status     int
	}{
		{"", `{}`, 403},
		{"Bearer wrong", `{}`, 403},
		{"Bearer " + g.token, `{"action":"check","jobId":"123456abcdef","target":"2.18.1","image":"arbitrary"}`, 400},
		{"Bearer " + g.token, `{"action":"check","jobId":"123456abcdef","target":"latest"}`, 400},
		{"Bearer " + g.token, `{"action":"check","jobId":"123456abcdef","target":"2.18.1"}`, 200},
	} {
		req := httptest.NewRequest(http.MethodPost, "/rollout", strings.NewReader(tc.body))
		req.Header.Set("Authorization", tc.auth)
		rr := httptest.NewRecorder()
		g.ServeHTTP(rr, req)
		if rr.Code != tc.status || strings.Contains(rr.Body.String(), g.token) {
			t.Fatalf("unexpected RPC response %d", rr.Code)
		}
	}
}

func TestGuardTimeoutAndFailureModes(t *testing.T) {
	for _, tc := range []struct {
		name           string
		engine         *fakeEngine
		want, sequence string
	}{
		{"panel lost", &fakeEngine{}, rollout.Reverted, "new,old"},
		{"apply failed", &fakeEngine{fail: true}, rollout.Reverted, "new,old"},
		{"rollback failed", &fakeEngine{fail: true, oldFail: true}, rollout.RollbackFailed, "new,old"},
		{"pull failed", &fakeEngine{pullFail: true}, rollout.Failed, ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			g := newTestGuard(t, tc.engine)
			g.window = 15 * time.Millisecond
			if _, err := g.process(command("start")); err != nil {
				t.Fatal(err)
			}
			g.wait(t, tc.want)
			if state, err := g.process(command("start")); err != nil || state != tc.want {
				t.Fatal("duplicate start replayed")
			}
			later := command("check")
			later.JobID = "654321abcdef"
			_, err := g.process(later)
			if (err != nil) != (tc.want == rollout.RollbackFailed) {
				t.Fatal("incorrect recovery lock")
			}
			tc.engine.expect(t, tc.sequence)
		})
	}
}

func TestGuardConfirmationAndJobIsolation(t *testing.T) {
	e := &fakeEngine{}
	g := newTestGuard(t, e)
	id := command("start").JobID
	if _, err := g.process(command("start")); err != nil {
		t.Fatal(err)
	}
	g.wait(t, rollout.Awaiting)
	wrong := command("confirm")
	wrong.JobID = "987654abcdef"
	if _, err := g.process(wrong); err == nil {
		t.Fatal("wrong job confirmed")
	}
	changed := command("confirm")
	changed.Minimum.Xray = false
	if _, err := g.process(changed); err == nil {
		t.Fatal("baseline was weakened")
	}
	wrong.Action = "start"
	if _, err := g.process(wrong); err == nil {
		t.Fatal("overlapping transaction")
	}
	if state, err := g.process(command("confirm")); err != nil || state != rollout.Confirmed {
		t.Fatal("confirmation failed")
	}
	g.revert(id) // A timer racing with confirmation must not undo the decision.
	restarted := &guard{engine: e, journal: g.journal}
	if err := restarted.recover(); err != nil {
		t.Fatal(err)
	}
	restarted.wait(t, rollout.Confirmed)
	e.expect(t, "new")
}

func TestGuardRestartRecoversFromJournal(t *testing.T) {
	for _, state := range []string{rollout.Pulling, rollout.Applying, rollout.Awaiting, rollout.Reverting} {
		t.Run(state, func(t *testing.T) {
			e := &fakeEngine{}
			g := newTestGuard(t, e)
			tx := transaction{State: state, JobID: command("start").JobID, Target: "2.18.1", Previous: "old"}
			if err := g.save(tx); err != nil {
				t.Fatal(err)
			}
			restarted := &guard{engine: e, journal: g.journal}
			if err := restarted.recover(); err != nil {
				t.Fatal(err)
			}
			if state == rollout.Pulling {
				restarted.wait(t, rollout.Failed)
				e.expect(t, "")
			} else {
				restarted.wait(t, rollout.Reverted)
				e.expect(t, "old")
			}
		})
	}
}

func TestGuardRefusesWithoutDurableJournal(t *testing.T) {
	e := &fakeEngine{}
	g := newTestGuard(t, e)
	g.journal = filepath.Join(g.journal, "missing")
	if _, err := g.process(command("start")); err == nil {
		t.Fatal("accepted update without durable journal")
	}
	e.expect(t, "")
}

func TestGuardDockerHostSelection(t *testing.T) {
	// A fake Docker CLI exercises the exact Compose/inspect commands without a daemon.
	dir := t.TempDir()
	digest := "konstpic/sharxnode@sha256:" + strings.Repeat("a", 64)
	script := `#!/bin/sh
case "$*" in
 "compose -f /trusted/compose.yml ps -q node") printf '%s\n' "$TEST_ID";;
 "inspect --format "*) printf '%s true %s\n' "$TEST_IMAGE" "$TEST_WATCH";;
 "image inspect --format "*) printf '["%s"]\n' "$TEST_DIGEST";;
 *) exit 1;;
esac`
	if err := os.WriteFile(filepath.Join(dir, "docker"), []byte(script), 0700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", dir)
	t.Setenv("TEST_ID", "112233aabbcc")
	t.Setenv("TEST_IMAGE", "sha256:"+strings.Repeat("b", 64))
	t.Setenv("TEST_WATCH", "false")
	t.Setenv("TEST_DIGEST", digest)
	d := docker{compose: "/trusted/compose.yml"}
	if ref, err := d.current(); err != nil || ref != digest {
		t.Fatal("single pinned worker should be eligible")
	}
	for _, tc := range []struct{ name, value string }{
		{"TEST_ID", "112233aabbcc\n112233aabbdd"},
		{"TEST_IMAGE", "--help"},
		{"TEST_DIGEST", "registry.example/" + digest},
		{"TEST_DIGEST", "konstpic/sharxnode:latest"},
		{"TEST_WATCH", "true"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Setenv(tc.name, tc.value)
			if _, err := d.current(); err == nil {
				t.Fatal("unsafe host allowed")
			}
		})
	}
}
