package amneziawg

import (
	"crypto/sha256"
	"fmt"
	"path/filepath"
	"testing"

	"github.com/konstpic/sharx-code/v2/node/nodecache"
)

// commitReplaySnapshot writes to the cache path (if set) as a side effect of a successful
// Apply(); it's exercised directly here (same package) since a full Apply() round-trip needs
// a real amneziawg-go binary that isn't available in this sandbox.
func TestCommitReplaySnapshot_WritesCacheFile(t *testing.T) {
	m := NewManager()
	cachePath := filepath.Join(t.TempDir(), "amneziawg.json")
	m.SetCachePath(cachePath)

	payloads := []Payload{{InboundId: 1, Tag: "awg-a", Iface: "awg0", Conf: "# a"}}
	m.commitReplaySnapshot(payloads)

	var onDisk []Payload
	found, err := nodecache.Load(cachePath, &onDisk)
	if err != nil {
		t.Fatalf("read cache: %v", err)
	}
	if !found || len(onDisk) != 1 || onDisk[0].Tag != "awg-a" {
		t.Fatalf("expected cache to contain the applied payload, got found=%v %+v", found, onDisk)
	}
}

func TestLoadAndApplyCache_NoCacheFileIsNoOp(t *testing.T) {
	m := NewManager()
	m.SetCachePath(filepath.Join(t.TempDir(), "does-not-exist.json"))
	if err := m.LoadAndApplyCache(); err != nil {
		t.Fatalf("expected no error when no cache file exists yet, got %v", err)
	}
	if m.RunningCount() != 0 {
		t.Fatalf("expected no sidecars started, got %d", m.RunningCount())
	}
}

func TestLoadAndApplyCache_BlankPathIsNoOp(t *testing.T) {
	m := NewManager() // cachePath left unset
	if err := m.LoadAndApplyCache(); err != nil {
		t.Fatalf("expected no error with no cache path configured, got %v", err)
	}
}

func TestFailedConfigurationRetryDoesNotCommitReplaySnapshot(t *testing.T) {
	m := NewManager()
	d := t.TempDir()
	t.Setenv("AMNEZIAWG_BIN", filepath.Join(d, "unused"))
	p := Payload{Tag: "fixture", Iface: "fixture", Conf: "# fixture"}
	m.running[p.Tag] = &procState{
		hash:     fmt.Sprintf("%x", sha256.Sum256([]byte(p.Conf))),
		iface:    p.Iface,
		confPath: filepath.Join(d, "missing", "fixture.conf"),
	}
	if err := m.Apply([]Payload{p}); err == nil {
		t.Fatal("configuration retry unexpectedly succeeded")
	}
	if _, ok := m.ReplaySnapshotForRestart(); ok {
		t.Fatal("cached an unapplied configuration")
	}
}
