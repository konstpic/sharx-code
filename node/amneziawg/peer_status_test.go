package amneziawg

import (
	"context"
	"os"
	"path/filepath"
	"runtime"
	"testing"
)

func TestPeerStatusReadsOnlySelectedPublicCounters(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("the sidecar CLI is Unix-only")
	}
	path := filepath.Join(t.TempDir(), "awg")
	const cli = `#!/bin/sh
test "$1" = show && test "$2" = test0 || exit 1
case "$3" in
latest-handshakes) printf 'other 777\nselected 0\n';;
transfer) printf 'other 321 654\nselected 123 456\n';;
*) exit 7;;
esac
`
	if e := os.WriteFile(path, []byte(cli), 0700); e != nil {
		t.Fatal(e)
	}
	ctx := context.Background()
	got, ok := readPeerValues(ctx, path, "test0", "transfer", "selected", 2)
	if !ok || got[0] != 123 || got[1] != 456 {
		t.Fatal(got, ok)
	}
	hs, ok := readPeerValues(ctx, path, "test0", "latest-handshakes", "selected", 1)
	if !ok || hs[0] != 0 {
		t.Fatal(hs, ok)
	}
	if _, ok := readPeerValues(ctx, path, "test0", "transfer", "missing", 2); ok {
		t.Fatal("missing peer")
	}
	if e := os.WriteFile(path, []byte("#!/bin/sh\nprintf 'selected 123 456\\n'\nexit 1\n"), 0700); e != nil {
		t.Fatal(e)
	}
	if _, ok := readPeerValues(ctx, path, "test0", "transfer", "selected", 2); ok {
		t.Fatal("failed CLI must not produce an observation")
	}
	var m *Manager
	if m.PeerStatus(ctx, "tag", "selector").Status != "unavailable" {
		t.Fatal("nil manager")
	}
	if NewManager().PeerStatus(ctx, "tag", "selector").Status != "not_running" {
		t.Fatal("missing interface")
	}
}
