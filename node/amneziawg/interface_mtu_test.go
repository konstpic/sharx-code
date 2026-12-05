package amneziawg

import (
	"context"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/konstpic/sharx-code/v2/node/nodecache"
)

func TestScopedMTUUpdatesOnlyCurrentInterfaceAndCache(t *testing.T) {
	m := NewManager()
	st := &procState{iface: "awg4", configured: true, hash: "test-config", cmd: &exec.Cmd{Process: &os.Process{Pid: 25}}, peerEmails: map[string]string{"fixture-key": "test client"}, done: make(chan struct{})}
	other := &procState{iface: "awg7", configured: true}
	m.running["a"], m.running["neighbor"] = st, other
	m.SetCachePath(filepath.Join(t.TempDir(), "cache.json"))
	m.commitReplaySnapshot([]Payload{{InboundId: 4, Tag: "a", MTU: 1400}, {InboundId: 7, Tag: "neighbor", MTU: 1500}})
	mtu, changes := 1400, 0
	read := func(name string) (*net.Interface, error) {
		if name != "awg4" {
			t.Fatal("neighbor read")
		}
		return &net.Interface{Name: name, Index: 55, MTU: mtu}, nil
	}
	write := func(_ context.Context, name string, n int) error {
		if name != "awg4" {
			t.Fatal("neighbor changed")
		}
		mtu = n
		changes++
		return nil
	}
	c := MTUChange{InboundID: 4, Tag: "a", Peer: ClientSelector("Test Client"), Revision: interfaceRevision(st, 55, "fixture-key"), From: 1400, To: 1280}
	for _, mutate := range []func(*MTUChange){
		func(r *MTUChange) { r.InboundID = 7 }, func(r *MTUChange) { r.Tag = "neighbor" }, func(r *MTUChange) { r.Peer = ClientSelector("other") }, func(r *MTUChange) { r.Revision = strings.Repeat("0", 64) }, func(r *MTUChange) { r.From = 1500 }, func(r *MTUChange) { r.To = 1200 },
	} {
		bad := c
		mutate(&bad)
		if m.changeMTU(context.Background(), bad, read, write) == nil || changes != 0 {
			t.Fatal("unexpected mutation")
		}
	}
	check := func(want int) {
		t.Helper()
		var p []Payload
		ok, e := nodecache.Load(m.getCachePath(), &p)
		if e != nil || !ok || len(p) != 2 || p[0].MTU != want || p[1].MTU != 1500 || m.running["a"] != st || m.running["neighbor"] != other || mtu != want {
			t.Fatal("different link, process, cache or MTU")
		}
	}
	if e := m.changeMTU(context.Background(), c, read, write); e != nil {
		t.Fatal(e)
	}
	check(1280)
	if e := m.changeMTU(context.Background(), c, read, write); e == nil {
		t.Fatal("stale value accepted")
	}
	c.From, c.To = c.To, c.From
	if e := m.changeMTU(context.Background(), c, read, write); e != nil {
		t.Fatal(e)
	}
	check(1400)
	close(st.done)
	if e := m.changeMTU(context.Background(), c, read, write); e == nil {
		t.Fatal("stopped process accepted")
	}
}
