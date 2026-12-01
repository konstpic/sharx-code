package telemt

import (
	"bufio"
	"encoding/json"
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strconv"
	"testing"
	"time"

	"github.com/konstpic/sharx-code/v2/node/nodecache"
)

// A supervised child that reports its PID over the same connection on every ping.
func TestExpirationSidecar(t *testing.T) {
	if os.Getenv("SHARX_TEST_EXPIRATION_CHILD") != "1" {
		return
	}
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer l.Close()
	if err := os.WriteFile("addr", []byte(l.Addr().String()), 0600); err != nil {
		t.Fatal(err)
	}
	c, err := l.Accept()
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	scanner := bufio.NewScanner(c)
	for scanner.Scan() {
		fmt.Fprintln(c, os.Getpid())
	}
}

func TestApplyExpirationKeepsConnection(t *testing.T) {
	dir := t.TempDir()
	bin := filepath.Join(dir, "sidecar")
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	t.Setenv("SHARX_TEST_EXE", exe)
	t.Setenv("SHARX_TEST_EXPIRATION_CHILD", "1")
	if err := os.WriteFile(bin, []byte("#!/bin/sh\nexec \"$SHARX_TEST_EXE\" -test.run='^TestExpirationSidecar$'\n"), 0700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("TELEMT_BIN", bin)
	dates := make(chan string, 10)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != "PATCH" || r.URL.Path != "/v1/users/u42" || r.Header.Get("Authorization") != "test-header" {
			t.Errorf("unexpected request %s %s", r.Method, r.URL.Path)
		}
		var body map[string]json.RawMessage
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil || len(body) != 1 {
			t.Errorf("bad patch: %v", err)
		}
		date := string(body["expiration_rfc3339"])
		dates <- date
		if date == `"2033-01-01T00:00:00Z"` {
			w.WriteHeader(503)
		}
	}))
	defer srv.Close()
	m := NewManager()
	m.SetWorkRoot(dir)
	cachePath := filepath.Join(dir, "replay.json")
	m.SetCachePath(cachePath)
	defer m.Stop()
	base := fmt.Sprintf("[server.api]\nenabled=true\nlisten=%q\nauth_header='test-header'\n[access.users]\nu42='test'\n", srv.Listener.Addr().String())
	config := func(date string) string {
		cfg := base
		if date != "" {
			cfg += "[access.user_expirations]\nu42=" + strconv.Quote(date) + "\n"
		}
		return cfg
	}
	apply := func(date string) error {
		return m.Apply([]Payload{{Tag: "a", Toml: config(date)}})
	}
	if err := apply(""); err != nil {
		t.Fatal(err)
	}
	var addr []byte
	waitFor(t, "child listener", func() bool { addr, _ = os.ReadFile(filepath.Join(dir, "a", "addr")); return len(addr) > 0 })
	conn, err := net.DialTimeout("tcp", string(addr), time.Second)
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	reader := bufio.NewReader(conn)
	pid := func() string {
		t.Helper()
		conn.SetDeadline(time.Now().Add(time.Second))
		if _, err := fmt.Fprintln(conn, "pid"); err != nil {
			t.Fatal(err)
		}
		s, err := reader.ReadString('\n')
		if err != nil {
			t.Fatal(err)
		}
		return s
	}
	first := pid()
	lastApplied := ""
	for _, step := range []struct {
		date, patch string
		fails       bool
	}{
		{"2031-01-01T00:00:00Z", `"2031-01-01T00:00:00Z"`, false},
		{"2032-01-01T00:00:00Z", `"2032-01-01T00:00:00Z"`, false},
		{"2032-01-01T00:00:00Z", "", false},
		{"2033-01-01T00:00:00Z", `"2033-01-01T00:00:00Z"`, true},
		{"2032-01-01T00:00:00Z", `"2032-01-01T00:00:00Z"`, false},
		{"", "null", false}, {"", "", false},
	} {
		err := apply(step.date)
		if (err != nil) != step.fails {
			t.Fatalf("apply %q: %v", step.date, err)
		}
		if got := pid(); got != first {
			t.Fatalf("child changed from %s to %s", first, got)
		}
		var patch string
		select {
		case patch = <-dates:
		default:
		}
		if patch != step.patch {
			t.Fatalf("patch=%q want %q", patch, step.patch)
		}
		if !step.fails {
			lastApplied = step.date
		}
		var cached []Payload
		if found, err := nodecache.Load(cachePath, &cached); err != nil || !found || len(cached) != 1 || cached[0].Toml != config(lastApplied) {
			t.Fatalf("incorrect cache after %q: %v", step.date, err)
		}
		snap, _ := m.ReplaySnapshotForRestart()
		if len(snap) != 1 || snap[0].Toml != config(lastApplied) {
			t.Fatalf("incorrect replay after %q", step.date)
		}
	}
}

func TestExpirationWithOtherChangesUsesReplacement(t *testing.T) {
	const base = "[access.users]\nu42='original'\n"
	const dates = "[access.user_expirations]\nu42='2031-01-01T00:00:00Z'\n"
	state := procState{config: base}
	for _, config := range []string{
		"[access.users]\nu42='rotated'\n" + dates,
		base + dates + "[access.user_data_quota]\nu42=1000\n",
		base + dates + "[[server.listeners]]\nport=443\n",
	} {
		patched, err := state.applyExpirations(config)
		if patched || err != nil {
			t.Fatalf("expected full replacement, patched=%v err=%v", patched, err)
		}
	}
}
