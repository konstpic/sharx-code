package xray

import (
	"os"
	"path/filepath"
	"runtime"
	"testing"

	core "github.com/konstpic/sharx-code/v2/xray"
)

func TestApplyConfigForceStopsPreviousProcess(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("requires POSIX shell")
	}
	dir := t.TempDir()
	t.Setenv("XUI_BIN_FOLDER", dir)
	t.Setenv("XUI_LOG_FOLDER", dir)
	if err := os.WriteFile(core.GetBinaryPath(), []byte(`#!/bin/sh
if [ "$1" = "-version" ]; then echo "Xray 26.12.22 test"; exit 0; fi
exec sleep 30
`), 0700); err != nil {
		t.Fatal(err)
	}
	m := &Manager{statePath: filepath.Join(dir, "state.json")}
	defer m.Shutdown()
	cfg := []byte(`{"inbounds":[]}`)
	if err := m.ApplyConfig(cfg); err != nil {
		t.Fatal(err)
	}
	old := m.process
	defer old.Stop()
	if err := m.ApplyConfig(cfg); err != nil {
		t.Fatal(err)
	}
	if m.process != old || !old.IsRunning() {
		t.Fatal("ordinary apply restarted an unchanged config")
	}
	if err := m.ApplyConfigForce(cfg); err != nil {
		t.Fatal(err)
	}
	if old.IsRunning() || old.RunningPID() != 0 {
		t.Fatal("forced apply left the previous process running")
	}
	if m.process == old || !m.process.IsRunning() {
		t.Fatal("missing replacement process")
	}
}
