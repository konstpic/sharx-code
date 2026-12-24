package engine

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"testing"

	"github.com/konstpic/sharx-code/v2/balancer/render"
	"github.com/konstpic/sharx-code/v2/balancer/spec"
)

func auditPool(engine, host string) spec.Spec {
	return spec.Spec{Engine: engine, Pools: []spec.Pool{{ID: 1, Proto: "tcp", ListenPort: 8443, Algorithm: "roundrobin", Members: []spec.Member{{Host: host, Port: 443, Weight: 1}}}}}
}

func TestAuditNginxEmpty(t *testing.T) {
	m := &Manager{dir: t.TempDir(), engine: spec.EngineNginx, cmd: &exec.Cmd{}, cur: auditPool(spec.EngineNginx, "127.0.0.1")}
	t.Setenv("NGINX_BIN", "/usr/bin/true")
	empty := spec.Spec{Engine: spec.EngineNginx, Pools: []spec.Pool{}}
	if e := empty.Validate(); e != nil {
		t.Fatal(e)
	}
	if e := m.Apply(context.Background(), empty); e != nil || len(m.cur.Pools) != 0 {
		t.Errorf("last pool removal: err=%v, remaining=%d", e, len(m.cur.Pools))
	}
	if m.cmd != nil || m.want || m.hash != empty.Hash() {
		t.Fatal("disabled nginx still active")
	}
	restarted := &Manager{dir: m.dir}
	if err := restarted.Restore(); err != nil || restarted.hash != empty.Hash() || restarted.cmd != nil {
		t.Fatalf("empty spec not restored: %v", err)
	}
}

func TestAuditNginxHash(t *testing.T) {
	want := auditPool(spec.EngineNginx, "localhost")
	prepared := resolveForNginx(want)
	if len(prepared.Pools) != 1 {
		t.Skip("localhost not resolved")
	}
	text, e := render.Render(prepared)
	if e != nil {
		t.Fatal(e)
	}
	m := &Manager{dir: t.TempDir(), engine: spec.EngineNginx, cmd: &exec.Cmd{}, rendered: text}
	if e := m.Apply(context.Background(), want); e != nil {
		t.Fatal(e)
	}
	if m.hash != want.Hash() {
		t.Error("unchanged desired config still reports drift after successful apply")
	}
}

func TestAuditReloadRollback(t *testing.T) {
	t.Setenv("HAPROXY_BIN", "/usr/bin/true")
	m := &Manager{dir: t.TempDir(), engine: spec.EngineHAProxy, cmd: &exec.Cmd{}, cur: auditPool(spec.EngineHAProxy, "127.0.0.1")}
	// The old engine exited between validation and reload.
	old, e := render.Render(m.cur)
	if e != nil {
		t.Fatal(e)
	}
	m.rendered = old
	live := m.livePath(m.engine)
	if e := os.WriteFile(live, []byte(old), 0600); e != nil {
		t.Fatal(e)
	}
	if e := m.Apply(context.Background(), auditPool(spec.EngineHAProxy, "127.0.0.2")); e == nil {
		t.Fatal("expected reload error")
	}
	got, e := os.ReadFile(live)
	if e != nil {
		t.Fatal(e)
	}
	if string(got) != old {
		t.Error("failed reload replaced the active file but retained the old spec in memory")
	}
}

// Long-running stand-in for both engines. The check command can also make
// the executable unavailable between syntax validation and process start.
func fakeEngine(t *testing.T, env, checkArg, check string) {
	t.Helper()
	path := filepath.Join(t.TempDir(), "engine")
	body := "#!/bin/sh\nif [ \"$1\" = \"" + checkArg + "\" ]; then\n" + check + "\nexit 0\nfi\ntrap '' HUP USR2\nexec sleep 60\n"
	if err := os.WriteFile(path, []byte(body), 0700); err != nil {
		t.Fatal(err)
	}
	t.Setenv(env, path)
}

func TestEngineSwitchStartFailureRestoresOldEngine(t *testing.T) {
	fakeEngine(t, "HAPROXY_BIN", "-c", ":")
	fakeEngine(t, "NGINX_BIN", "-t", `chmod 600 "$0"`)
	m := &Manager{dir: t.TempDir()}
	defer m.Stop()
	desired := auditPool(spec.EngineHAProxy, "127.0.0.1")
	if err := m.Apply(context.Background(), desired); err != nil {
		t.Fatal(err)
	}
	if err := m.Apply(context.Background(), auditPool(spec.EngineNginx, "127.0.0.2")); err == nil {
		t.Fatal("expected start failure")
	}
	if m.hash != desired.Hash() || m.engine != spec.EngineHAProxy || m.cmd == nil || !m.want {
		t.Fatal("failed to restore old engine")
	}
	if _, err := os.Stat(m.livePath(spec.EngineNginx)); !os.IsNotExist(err) {
		t.Fatalf("new config persisted on failure: %v", err)
	}
	m.Stop()
	restarted := &Manager{dir: m.dir}
	defer restarted.Stop()
	if err := restarted.Restore(); err != nil || restarted.hash != desired.Hash() || restarted.engine != spec.EngineHAProxy {
		t.Fatalf("old spec not restored after restart: %v", err)
	}
}

func TestRefreshDNSRechecksOriginalHostnames(t *testing.T) {
	fakeEngine(t, "NGINX_BIN", "-t", ":")
	m := &Manager{dir: t.TempDir()}
	defer m.Stop()
	desired := auditPool(spec.EngineNginx, "localhost")
	if err := m.Apply(context.Background(), desired); err != nil {
		t.Fatal(err)
	}
	if m.hash != desired.Hash() || m.cur.Pools[0].Members[0].Host == "localhost" {
		t.Fatal("bad initial state")
	}
	m.refreshDNS(func(s spec.Spec) spec.Spec {
		if s.Hash() != desired.Hash() {
			t.Fatal("lost hostnames")
		}
		return spec.Spec{Engine: s.Engine}
	})
	if m.cmd == nil || !m.want || m.lastErr == "" {
		t.Fatal("all-DNS failure disabled nginx")
	}
	resolve := func(s spec.Spec) spec.Spec { return auditPool(s.Engine, "192.0.2.1") }
	m.refreshDNS(resolve)
	m.refreshDNS(resolve)
	if m.hash != desired.Hash() || m.cur.Pools[0].Members[0].Host != "192.0.2.1" || m.cnt.reloads.Load() != 1 {
		t.Fatal("DNS change not applied exactly once")
	}
	m.Stop()
	if err := m.Restore(); err != nil || m.desired.Hash() != desired.Hash() {
		t.Fatalf("lost original host after restart: %v", err)
	}
	empty := spec.Spec{Engine: spec.EngineNginx}
	m.refreshDNS(func(s spec.Spec) spec.Spec {
		if err := m.Apply(context.Background(), empty); err != nil {
			t.Fatal(err)
		}
		return resolve(s)
	})
	if m.hash != empty.Hash() || m.cmd != nil {
		t.Fatal("stale DNS refresh overwrote empty spec")
	}
}

func TestEarlyEngineExitRollsBackBeforeSupervisorRestart(t *testing.T) {
	path := filepath.Join(t.TempDir(), "engine")
	if err := os.WriteFile(path, []byte("#!/bin/sh\nif [ \"$1\" = -t ]; then exit 0; fi\nexit 1\n"), 0700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("NGINX_BIN", path)
	m := &Manager{dir: t.TempDir()}
	defer m.Stop()
	live := m.livePath(spec.EngineNginx)
	if err := os.WriteFile(live, []byte("last good"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := m.Apply(context.Background(), auditPool(spec.EngineNginx, "127.0.0.1")); err == nil {
		t.Fatal("expected process to fail immediately")
	}
	if got, err := os.ReadFile(live); err != nil || string(got) != "last good" || m.want || m.cmd != nil {
		t.Fatalf("rejected process left active: config=%q err=%v", got, err)
	}
	if _, err := os.Stat(filepath.Join(m.dir, "spec.json")); !os.IsNotExist(err) {
		t.Fatalf("rejected spec published: %v", err)
	}
}
