package mesh

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"testing"
)

func TestAuditOfflineRemoval(t *testing.T) {
	c := testController(t)
	for i := 1; i <= 4; i++ {
		addEmbedded(t, c, fmt.Sprint("n", i), i, true)
	}
	b := &fakeMeshBridge{t: t, members: embeddedMembers([]string{"n1", "n2", "n3", "n4"})}
	c.bridge = func(ctx context.Context, action string, raw json.RawMessage) (any, error) {
		var q struct {
			UUID      string
			Operation string
		}
		_ = json.Unmarshal(raw, &q)
		if q.UUID == "node-4" {
			return nil, errors.New("node 4 offline")
		}
		return b.call(ctx, action, raw)
	}
	for path, obj := range map[string]any{"settings.json": Settings{}, "enrolled.json": c.enrolled} {
		if err := c.save(path, obj); err != nil {
			t.Fatal(err)
		}
	}
	if err := c.changeMember("n4", false, nil); err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 3; i++ {
		c.cycle()
	}
	if len(b.members) != 3 || len(c.members) != 3 || len(b.synced) != 3 || c.operation != nil {
		t.Fatalf("members=%d cache=%d synced=%v journal=%+v", len(b.members), len(c.members), b.synced, c.operation)
	}
	for _, cluster := range b.syncClusters {
		if cluster != etcdCluster(c.members) {
			t.Fatalf("stale cluster %q", cluster)
		}
	}

	// Restart while offline. The returning node cannot be reused until
	// both remote writes succeed, even if the second fails after the first.
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	c, err := NewController(ctx, c.dir, c.bridge)
	if err != nil {
		t.Fatal(err)
	}
	c.Stop()
	c.ctx = context.Background()
	if c.changeMember("n4", true, nil) == nil || c.remove("n4", nil) == nil {
		t.Fatal("allowed reuse before retirement")
	}
	attempts := 0
	c.bridge = func(ctx context.Context, action string, raw json.RawMessage) (any, error) {
		var req struct{ UUID, Operation string }
		_ = json.Unmarshal(raw, &req)
		if req.Operation == "etcd-stop" {
			if req.UUID != "node-4" {
				t.Fatalf("stopping %s", req.UUID)
			}
			attempts++
			if attempts == 1 {
				return nil, errors.New("stop timed out")
			}
		}
		return b.call(ctx, action, raw)
	}
	c.cycle()
	if attempts != 1 || c.checkRetirement("n4") == nil {
		t.Fatal("failed stop dropped")
	}
	c.cycle()
	c.cycle()
	var pending map[string]retirement
	if err := readJSON(filepath.Join(c.dir, retirementsFile), &pending); err != nil || len(pending) > 0 || attempts != 2 {
		t.Fatalf("retirement pending=%v attempts=%d err=%v", pending, attempts, err)
	}
	if err := c.changeMember("n4", true, nil); err != nil {
		t.Fatal(err)
	}
}

func TestAuditBootstrapOverlap(t *testing.T) {
	c := testController(t)
	names := []string{"n1", "n2", "n3"}
	for i := 1; i <= 4; i++ {
		addEmbedded(t, c, fmt.Sprint("n", i), i, i <= 3)
	}
	b := &fakeMeshBridge{t: t, members: embeddedMembers(names)}
	c.bridge = b.call
	if e := c.save("bootstrap.json", Bootstrap{Names: names, Prepared: names, Token: "fixture"}); e != nil {
		t.Fatal(e)
	}
	if e := c.changeMember("n4", true, nil); e == nil {
		t.Fatal("added voter during unfinished bootstrap")
	}
	if e := c.changeMember("n1", false, nil); e == nil {
		t.Fatal("removed voter during unfinished bootstrap")
	}
	c.operation = &MembershipOperation{Name: "n4", Kind: "add", Stage: "prepared"}
	if err := c.bootstrap(names, nil); err == nil {
		t.Fatal("bootstrap allowed while membership operation active")
	}
	c.operation = nil
	b.members = embeddedMembers([]string{"n1", "n2", "n3", "n4"})
	if e := c.bootstrap(names, nil); e == nil || !c.bootstrapPending() || len(b.configured)+len(b.synced) != 0 {
		t.Fatalf("stale plan published: err=%v, configured=%v, synced=%v", e, b.configured, b.synced)
	}
}

func TestRemovalQueueWriteFailureReplaysSafely(t *testing.T) {
	c := testController(t)
	for i := 1; i <= 4; i++ {
		addEmbedded(t, c, fmt.Sprint("n", i), i, true)
	}
	b := &fakeMeshBridge{t: t, members: embeddedMembers([]string{"n1", "n2", "n3", "n4"})}
	c.bridge = b.call
	path := filepath.Join(c.dir, retirementsFile)
	if err := os.Mkdir(path, 0700); err != nil {
		t.Fatal(err)
	}
	if err := c.changeMember("n4", false, nil); err == nil || c.operation == nil || len(b.members) != 3 {
		t.Fatalf("lost journal: err=%v, operation=%+v", err, c.operation)
	}
	if err := os.Remove(path); err != nil {
		t.Fatal(err)
	}
	c.cycle()
	if c.operation != nil || len(b.synced) != 3 || len(c.retiring) != 0 {
		t.Fatalf("replay failed: journal=%+v, synced=%v, pending=%v", c.operation, b.synced, c.retiring)
	}
}

func TestRetirementNeverStopsReplacedVoter(t *testing.T) {
	c := testController(t)
	for i := 1; i <= 4; i++ {
		addEmbedded(t, c, fmt.Sprint("n", i), i, true)
	}
	task := c.retirementFor("n4", "old-id")
	if err := c.setRetirement("n4", &task); err != nil {
		t.Fatal(err)
	}
	b := &fakeMeshBridge{t: t, members: embeddedMembers([]string{"n1", "n2", "n3", "n4"}), onOp: func(op string) {
		if op == "etcd-marker" || op == "etcd-stop" {
			t.Fatalf("unsafe retirement %s", op)
		}
	}}
	c.bridge = b.call
	c.cycle()
	if c.checkRetirement("n4") == nil {
		t.Fatal("lost guarded retirement")
	}
}
