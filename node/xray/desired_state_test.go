package xray

import (
	"path/filepath"
	"sync"
	"testing"

	"github.com/konstpic/sharx-code/v2/node/nodecache"
)

func TestIntentionalStopBlocksRecovery(t *testing.T) {
	path := filepath.Join(t.TempDir(), "xray-state.json")
	m := &Manager{statePath: path}
	if !m.RecoveryAllowed() {
		t.Fatal("fresh manager must allow recovery")
	}
	if err := m.Stop(); err != nil {
		t.Fatal(err)
	}
	if m.RecoveryAllowed() {
		t.Fatal("intentional stop must block recovery")
	}
	// Invalid config would fail parsing if the recovery path attempted an apply.
	if applied, err := m.ApplyRecoveryConfig([]byte("invalid")); applied || err != nil {
		t.Fatalf("blocked pull: applied=%v err=%v", applied, err)
	}
	if err := m.LoadConfigFromFile(); err != nil {
		t.Fatal(err)
	}
	if err := m.ForceReloadIfRunning(); err != nil {
		t.Fatal(err)
	}
	var state desiredState
	if found, err := nodecache.Load(path, &state); !found || err != nil || !state.Stopped {
		t.Fatalf("stop state not persisted: found=%v err=%v state=%+v", found, err, state)
	}
	if err := m.ApplyConfig([]byte("invalid")); err == nil || m.RecoveryAllowed() {
		t.Fatal("invalid explicit apply must not clear stop state")
	}
}

func TestShutdownPreservesDesiredState(t *testing.T) {
	for _, stopped := range []bool{false, true} {
		path := filepath.Join(t.TempDir(), "xray-state.json")
		m := &Manager{statePath: path}
		if err := m.setStoppedLocked(stopped); err != nil {
			t.Fatal(err)
		}
		if err := m.Shutdown(); err != nil {
			t.Fatal(err)
		}
		var state desiredState
		if found, err := nodecache.Load(path, &state); !found || err != nil || state.Stopped != stopped {
			t.Fatalf("shutdown changed intent: found=%v err=%v state=%+v", found, err, state)
		}
	}
}

func TestConcurrentStopAndRecovery(t *testing.T) {
	m := &Manager{}
	var wg sync.WaitGroup
	wg.Add(2)
	go func() {
		defer wg.Done()
		_ = m.Stop()
	}()
	go func() {
		defer wg.Done()
		_, _ = m.ApplyRecoveryConfig([]byte("invalid"))
	}()
	wg.Wait()
	if m.RecoveryAllowed() {
		t.Fatal("recovery must remain blocked")
	}
	if applied, err := m.ApplyRecoveryConfig([]byte("invalid")); applied || err != nil {
		t.Fatalf("blocked pull: applied=%v err=%v", applied, err)
	}
}
