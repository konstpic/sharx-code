package mesh

import (
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"math/big"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"testing"
	"time"

	"github.com/konstpic/sharx-code/v2/mesh/agent"
	"github.com/konstpic/sharx-code/v2/mesh/embedded"
	"github.com/konstpic/sharx-code/v2/mesh/protocol"
)

func testController(t *testing.T) *Controller {
	t.Helper()
	key, e := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if e != nil {
		t.Fatal(e)
	}
	tpl := &x509.Certificate{SerialNumber: big.NewInt(1), Subject: pkix.Name{CommonName: "test CA"}, IsCA: true, BasicConstraintsValid: true, NotBefore: time.Now().Add(-time.Hour), NotAfter: time.Now().Add(time.Hour), KeyUsage: x509.KeyUsageCertSign}
	raw, e := x509.CreateCertificate(rand.Reader, tpl, tpl, &key.PublicKey, key)
	if e != nil {
		t.Fatal(e)
	}
	ca, e := x509.ParseCertificate(raw)
	if e != nil {
		t.Fatal(e)
	}
	return &Controller{
		ctx:          context.Background(),
		dir:          t.TempDir(),
		enrolled:     map[string]Enrolled{},
		ca:           ca,
		caKey:        key,
		caPEM:        raw,
		flags:        Flags{Modes: map[string]string{}},
		ports:        map[string]int{},
		relays:       map[string]*RelayState{},
		observations: map[string]protocol.Observation{},
		routes:       map[string]map[string]string{},
		matrix:       map[string]map[string]map[string]agent.PathResult{},
		targets:      map[string]map[string]map[string]agent.PathResult{},
		health:       map[string]*ExitHealth{},
		ipSeen:       map[string]string{},
		ipCount:      map[string]int{},
		ipTS:         map[string]int64{},
	}
}

func addEmbedded(t *testing.T, c *Controller, name string, id int, member bool) {
	t.Helper()
	overlay := fmt.Sprintf("10.203.0.%d", id)
	c.enrolled[name] = Enrolled{Node: fmt.Sprintf("node-%d", id), Transport: "embedded", Overlay: overlay, Host: fmt.Sprintf("192.0.2.%d", id), Role: "exit", Pubkey: base64.StdEncoding.EncodeToString(make([]byte, 32))}
	if member {
		c.members = append(c.members, Member{Name: name, Host: fmt.Sprintf("192.0.2.%d", id), Overlay: overlay, ClientURL: "https://" + overlay + ":2399", PeerURL: "https://" + overlay + ":2391"})
	}
}

func TestSyncEtcdConfigPartiallyUnavailableVoters(t *testing.T) {
	c := testController(t)
	addEmbedded(t, c, "n1", 1, true)
	addEmbedded(t, c, "n2", 2, true)
	addEmbedded(t, c, "n157", 157, true)
	records := []Member{
		{Name: "n157", PeerURL: "https://10.203.0.157:2391"},
		{Name: "n1", PeerURL: "https://10.203.0.1:2391"},
		{Name: "n2", PeerURL: "https://10.203.0.2:2391"},
	}
	want := "n1=https://10.203.0.1:2391,n157=https://10.203.0.157:2391,n2=https://10.203.0.2:2391"
	synced := map[string]bool{}
	fail := map[string]error{"node-157": errors.New("mesh API unavailable")}
	c.bridge = func(_ context.Context, op string, raw json.RawMessage) (any, error) {
		var q struct {
			UUID      string          `json:"uuid"`
			Operation string          `json:"operation"`
			Data      json.RawMessage `json:"data"`
		}
		if e := json.Unmarshal(raw, &q); e != nil {
			return nil, e
		}
		if op != "mesh-agent" || q.Operation != "etcd-sync" {
			return nil, fmt.Errorf("unexpected %s/%s", op, q.Operation)
		}
		var d embedded.EtcdSync
		if e := json.Unmarshal(q.Data, &d); e != nil {
			return nil, e
		}
		if d.Cluster != want {
			t.Errorf("cluster %q", d.Cluster)
		}
		if e := fail[q.UUID]; e != nil {
			return nil, e
		}
		synced[q.UUID] = true
		return map[string]bool{"ok": true}, nil
	}
	if e := c.queueEtcdSync(records); e != nil {
		t.Fatal(e)
	}
	if e := c.flushEtcdSync(c.ctx); e == nil {
		t.Fatal("partial failure not reported")
	}
	if !synced["node-1"] || !synced["node-2"] || synced["node-157"] {
		t.Fatal("best-effort sync skipped reachable voters", synced)
	}
	var st EtcdSyncState
	if e := readJSON(filepath.Join(c.dir, etcdSyncFile), &st); e != nil {
		t.Fatal(e)
	}
	if st.Cluster != want || strings.Join(st.Pending, ",") != "n157" {
		t.Fatalf("pending state %+v", st)
	}
	// The unavailable voter returns: cycle retry finishes and clears the pending file.
	delete(fail, "node-157")
	if e := c.flushEtcdSync(c.ctx); e != nil {
		t.Fatal(e)
	}
	if !synced["node-157"] {
		t.Fatal("pending voter not retried")
	}
	if _, e := os.Stat(filepath.Join(c.dir, etcdSyncFile)); !os.IsNotExist(e) {
		t.Fatal("pending file kept after successful retry")
	}
	// Old participants answer with the sentinel; that is an acknowledgement.
	fail["node-157"] = protocol.ErrUnknownOperation
	if e := c.queueEtcdSync(records); e != nil {
		t.Fatal(e)
	}
	if e := c.flushEtcdSync(c.ctx); e != nil {
		t.Fatal("old participant treated as failure", e)
	}
	if _, e := os.Stat(filepath.Join(c.dir, etcdSyncFile)); !os.IsNotExist(e) {
		t.Fatal("old participant left pending state")
	}
}

type fakeMeshBridge struct {
	t            *testing.T
	members      []EtcdMember
	configure    map[string]error // by uuid
	sync         map[string]error // by uuid
	configured   []string
	synced       []string
	syncClusters []string
	onOp         func(operation string)
}

func (b *fakeMeshBridge) call(_ context.Context, action string, raw json.RawMessage) (any, error) {
	if action == "ports" {
		return []int{}, nil
	}
	if action != "mesh-agent" {
		return nil, fmt.Errorf("unexpected action %s", action)
	}
	var q struct {
		UUID      string          `json:"uuid"`
		Operation string          `json:"operation"`
		Data      json.RawMessage `json:"data"`
	}
	if e := json.Unmarshal(raw, &q); e != nil {
		return nil, e
	}
	if b.onOp != nil {
		b.onOp(q.Operation)
	}
	switch q.Operation {
	case "etcd-proxy":
		var p embedded.Proxy
		if e := json.Unmarshal(q.Data, &p); e != nil {
			return nil, e
		}
		switch p.Path {
		case "/v3/cluster/member/list":
			return map[string]any{"members": b.members}, nil
		case "/v3/cluster/member/add":
			var req struct {
				PeerURLs  []string `json:"peerURLs"`
				IsLearner bool     `json:"isLearner"`
			}
			_ = json.Unmarshal(p.Body, &req)
			id := 0
			if len(req.PeerURLs) == 1 {
				raw := strings.TrimSuffix(strings.TrimPrefix(req.PeerURLs[0], "https://10.203.0."), ":2391")
				fmt.Sscanf(raw, "%d", &id)
			}
			m := EtcdMember{ID: fmt.Sprint(id), Name: fmt.Sprintf("n%d", id), PeerURLs: req.PeerURLs, ClientURLs: []string{fmt.Sprintf("https://10.203.0.%d:2399", id)}, Learner: req.IsLearner}
			b.members = append(b.members, m)
			return map[string]any{"member": m, "members": b.members}, nil
		case "/v3/cluster/member/promote":
			var req struct {
				ID string `json:"ID"`
			}
			_ = json.Unmarshal(p.Body, &req)
			for i := range b.members {
				if b.members[i].ID == req.ID {
					b.members[i].Learner = false
				}
			}
			return map[string]any{}, nil
		case "/v3/cluster/member/remove":
			var req struct {
				ID string `json:"ID"`
			}
			_ = json.Unmarshal(p.Body, &req)
			kept := []EtcdMember{}
			for _, m := range b.members {
				if m.ID != req.ID {
					kept = append(kept, m)
				}
			}
			b.members = kept
			return map[string]any{}, nil
		default:
			return map[string]any{}, nil
		}
	case "etcd-sync":
		var d embedded.EtcdSync
		_ = json.Unmarshal(q.Data, &d)
		b.synced = append(b.synced, q.UUID)
		b.syncClusters = append(b.syncClusters, d.Cluster)
		if e := b.sync[q.UUID]; e != nil {
			return nil, e
		}
		return map[string]bool{"ok": true}, nil
	case "configure":
		b.configured = append(b.configured, q.UUID)
		if e := b.configure[q.UUID]; e != nil {
			return nil, e
		}
		return map[string]bool{"ok": true}, nil
	case "etcd-prepare", "etcd-start", "etcd-stop", "etcd-marker":
		return map[string]bool{"ok": true}, nil
	}
	return nil, protocol.ErrUnknownOperation
}

func embeddedMembers(names []string) []EtcdMember {
	out := []EtcdMember{}
	for _, n := range names {
		var id int
		fmt.Sscanf(n, "n%d", &id)
		out = append(out, EtcdMember{ID: fmt.Sprint(id), Name: n, PeerURLs: []string{fmt.Sprintf("https://10.203.0.%d:2391", id)}, ClientURLs: []string{fmt.Sprintf("https://10.203.0.%d:2399", id)}})
	}
	return out
}

func TestChangeMemberSyncsVotersAndNeverWedgesOnDeadNode(t *testing.T) {
	c := testController(t)
	addEmbedded(t, c, "n1", 1, true)
	addEmbedded(t, c, "n2", 2, true)
	addEmbedded(t, c, "n157", 157, true)
	addEmbedded(t, c, "n9", 9, false) // enrolled non-etcd node that is down
	b := &fakeMeshBridge{
		t:         t,
		members:   embeddedMembers([]string{"n1", "n2", "n157"}),
		configure: map[string]error{"node-9": errors.New("mesh API unavailable")},
		sync:      map[string]error{"node-157": errors.New("mesh API unavailable")},
	}
	c.bridge = b.call
	// Idempotent add of an existing voter: membership is journaled done before
	// the best-effort sync, and a dead voter does not fail or wedge the call.
	if e := c.changeMember("n157", true, nil); e != nil {
		t.Fatal(e)
	}
	if c.operation != nil {
		t.Fatal("operation left journaled")
	}
	if len(b.synced) != 3 {
		t.Fatal("voters not contacted", b.synced)
	}
	var st EtcdSyncState
	if e := readJSON(filepath.Join(c.dir, etcdSyncFile), &st); e != nil || strings.Join(st.Pending, ",") != "n157" {
		t.Fatal("pending not recorded", st, e)
	}
	// Replay after an interrupted promotion with a dead non-etcd participant:
	// every agent is still attempted, the operation clears, sync stays pending.
	c.operation = &MembershipOperation{Name: "n157", Kind: "add", Stage: "joining", ID: "157"}
	b.configured = nil
	b.synced = nil
	if e := c.changeMember("n157", true, nil); e != nil {
		t.Fatal(e)
	}
	if c.operation != nil {
		t.Fatal("replay left operation journaled")
	}
	if len(b.configured) != 4 {
		t.Fatal("seedAgentsAll stopped at dead node", b.configured)
	}
	if len(b.synced) != 3 {
		t.Fatal("sync not attempted on all voters", b.synced)
	}
	// The dead non-etcd node must not appear in pending sync state.
	if e := readJSON(filepath.Join(c.dir, etcdSyncFile), &st); e != nil || strings.Join(st.Pending, ",") != "n157" {
		t.Fatal("unexpected pending", st, e)
	}
}

func TestBootstrapSyncsEtcdConfig(t *testing.T) {
	c := testController(t)
	addEmbedded(t, c, "n1", 1, false)
	addEmbedded(t, c, "n2", 2, false)
	addEmbedded(t, c, "n3", 3, false)
	b := &fakeMeshBridge{t: t, configure: map[string]error{}, sync: map[string]error{}}
	c.bridge = b.call
	// bootstrap queries members only after launch; feed the list once requested.
	b.members = embeddedMembers([]string{"n1", "n2", "n3"})
	path := filepath.Join(c.dir, etcdSyncFile)
	if err := os.Mkdir(path, 0700); err != nil {
		t.Fatal(err)
	}
	if err := c.bootstrap([]string{"n3", "n1", "n2"}, nil); err == nil || !c.bootstrapPending() || len(b.synced) != 0 {
		t.Fatalf("bootstrap did not preserve journal on queue failure: %v, synced %v", err, b.synced)
	}
	if err := os.Remove(path); err != nil {
		t.Fatal(err)
	}
	if e := c.bootstrap([]string{"n3", "n1", "n2"}, nil); e != nil {
		t.Fatal(e)
	}
	if len(b.synced) != 3 {
		t.Fatal("bootstrap did not sync voters", b.synced)
	}
	if _, e := os.Stat(filepath.Join(c.dir, "bootstrap.json")); !os.IsNotExist(e) {
		t.Fatal("bootstrap still pending")
	}
	if _, e := os.Stat(filepath.Join(c.dir, etcdSyncFile)); !os.IsNotExist(e) {
		t.Fatal("bootstrap left pending sync")
	}
}

func TestCycleRetriesPendingEtcdSync(t *testing.T) {
	c := testController(t)
	addEmbedded(t, c, "n1", 1, true)
	b := &fakeMeshBridge{t: t, members: embeddedMembers([]string{"n1"}), configure: map[string]error{}, sync: map[string]error{}}
	c.bridge = b.call
	cluster := "n1=https://10.203.0.1:2391"
	if e := c.saveEtcdSyncState(cluster, []string{"n1"}); e != nil {
		t.Fatal(e)
	}
	// Zero-value settings/nil maps keep the rest of cycle() inert; the
	// pending etcd-sync must be retried through the real cycle path.
	c.cycle()
	if len(b.synced) != 1 || len(b.syncClusters) != 1 || b.syncClusters[0] != cluster {
		t.Fatal("cycle did not retry pending etcd-sync", b.synced, b.syncClusters)
	}
	if _, e := os.Stat(filepath.Join(c.dir, etcdSyncFile)); !os.IsNotExist(e) {
		t.Fatal("pending file kept after cycle retry")
	}
	// While bootstrap is pending, cycle must not touch etcd-sync.
	if e := c.saveEtcdSyncState(cluster, []string{"n1"}); e != nil {
		t.Fatal(e)
	}
	if e := c.save("bootstrap.json", Bootstrap{Names: []string{"n1"}}); e != nil {
		t.Fatal(e)
	}
	b.synced = nil
	c.cycle()
	if len(b.synced) != 0 {
		t.Fatal("cycle synced during pending bootstrap", b.synced)
	}
	if _, e := os.Stat(filepath.Join(c.dir, etcdSyncFile)); e != nil {
		t.Fatal("pending file lost during bootstrap", e)
	}
	_ = os.Remove(filepath.Join(c.dir, "bootstrap.json"))
	// Active membership operation: flush is skipped and cycle still returns.
	c.operation = &MembershipOperation{Name: "n9", Kind: "add", Stage: "prepared"}
	b.synced = nil
	c.cycle()
	if len(b.synced) != 0 {
		t.Fatal("cycle synced during active operation", b.synced)
	}
	if c.operation == nil {
		t.Fatal("test setup: operation should stay pending for unknown node")
	}
}

func TestChangeMemberFinalizesBeforeSeedAndSync(t *testing.T) {
	c := testController(t)
	addEmbedded(t, c, "n1", 1, true)
	addEmbedded(t, c, "n2", 2, true)
	addEmbedded(t, c, "n3", 3, true)
	addEmbedded(t, c, "n4", 4, false)
	b := &fakeMeshBridge{t: t, members: embeddedMembers([]string{"n1", "n2", "n3"}), configure: map[string]error{}, sync: map[string]error{}}
	checkJournaled := func(op string) {
		if op != "configure" && op != "etcd-sync" {
			return
		}
		if c.operation != nil {
			t.Errorf("%s ran with active operation journal", op)
		}
		raw, e := os.ReadFile(filepath.Join(c.dir, "membership.json"))
		if e != nil || strings.TrimSpace(string(raw)) != "null" {
			t.Errorf("%s ran before journalMember(nil): %q %v", op, raw, e)
		}
	}
	b.onOp = checkJournaled
	c.bridge = b.call
	// Full add path (prepare -> learner -> promote -> seed -> sync).
	if e := c.changeMember("n4", true, nil); e != nil {
		t.Fatal("add n4:", e)
	}
	if len(b.configured) != 4 || len(b.synced) != 4 {
		t.Fatalf("add seed/sync counts: configured=%d synced=%d", len(b.configured), len(b.synced))
	}
	want4 := "n1=https://10.203.0.1:2391,n2=https://10.203.0.2:2391,n3=https://10.203.0.3:2391,n4=https://10.203.0.4:2391"
	for _, got := range b.syncClusters {
		if got != want4 {
			t.Fatalf("add sync cluster %q", got)
		}
	}
	// Full remove path (health -> remove -> marker/stop -> seed all -> sync voters).
	b.configured, b.synced, b.syncClusters = nil, nil, nil
	if e := c.changeMember("n3", false, nil); e != nil {
		t.Fatal("remove n3:", e)
	}
	if len(b.configured) != 4 {
		t.Fatalf("seedAgentsAll skipped enrolled nodes after remove: %v", b.configured)
	}
	if len(b.synced) != 3 {
		t.Fatalf("remove sync targets: %v", b.synced)
	}
	want3 := "n1=https://10.203.0.1:2391,n2=https://10.203.0.2:2391,n4=https://10.203.0.4:2391"
	for _, got := range b.syncClusters {
		if got != want3 {
			t.Fatalf("remove sync cluster %q", got)
		}
	}
	sort.Strings(b.synced)
	if strings.Join(b.synced, ",") != "node-1,node-2,node-4" {
		t.Fatalf("unexpected remove sync targets %v", b.synced)
	}
}

// Simulate process loss at the very first post-commit RPC. No in-memory
// operation, member list or pending work is carried into the new controller.
func TestEtcdSyncSurvivesRestartBeforeDelivery(t *testing.T) {
	for _, tc := range []struct {
		name        string
		add, replay bool
		want        string
	}{
		{"promote", true, false, "node-1,node-2,node-3,node-4"},
		{"replay", true, true, "node-1,node-2,node-3,node-4"},
		{"remove", false, false, "node-1,node-2,node-3"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			c := testController(t)
			for i := 1; i <= 4; i++ {
				addEmbedded(t, c, fmt.Sprint("n", i), i, i != 4 || !tc.add || tc.replay)
			}
			for file, v := range map[string]any{"settings.json": Settings{}, "enrolled.json": c.enrolled} {
				if e := c.save(file, v); e != nil {
					t.Fatal(e)
				}
			}
			if e := c.saveEtcdSyncState("obsolete", []string{"n4"}); e != nil {
				t.Fatal(e)
			}
			if tc.replay {
				if e := c.journalMember(&MembershipOperation{Name: "n4", Kind: "add", Stage: "joining", ID: "4"}); e != nil {
					t.Fatal(e)
				}
			}
			b := &fakeMeshBridge{t: t, members: embeddedMembers([]string{"n1", "n2", "n3", "n4"}[:len(c.members)])}
			crash := errors.New("stop before delivery")
			b.onOp = func(op string) {
				if op == "configure" || op == "etcd-sync" {
					panic(crash)
				}
			}
			c.bridge = b.call
			func() {
				defer func() {
					if r := recover(); r != crash {
						t.Fatalf("expected interruption, got %v", r)
					}
				}()
				if err := c.changeMember("n4", tc.add, nil); err != nil {
					t.Fatal(err)
				}
			}()
			raw, e := os.ReadFile(filepath.Join(c.dir, "membership.json"))
			if e != nil || strings.TrimSpace(string(raw)) != "null" {
				t.Fatalf("journal not clear: %s %v", raw, e)
			}
			// Start with the background loop stopped to run exactly one cycle.
			b.onOp = nil
			ctx, cancel := context.WithCancel(context.Background())
			cancel()
			restarted, e := NewController(ctx, c.dir, b.call)
			if e != nil {
				t.Fatal(e)
			}
			restarted.Stop()
			restarted.ctx = context.Background()
			restarted.cycle()
			sort.Strings(b.synced)
			if got := strings.Join(b.synced, ","); got != tc.want {
				t.Fatalf("after restart synced %q, want %q", got, tc.want)
			}
			for _, cluster := range b.syncClusters {
				if cluster != etcdCluster(restarted.members) {
					t.Fatalf("stale cluster sent after restart: %q", cluster)
				}
			}
			if _, e := os.Stat(filepath.Join(c.dir, etcdSyncFile)); !os.IsNotExist(e) {
				t.Fatalf("sync state not cleared: %v", e)
			}
		})
	}
}

func TestEtcdSyncWriteFailureKeepsJournal(t *testing.T) {
	c := testController(t)
	for i := 1; i <= 4; i++ {
		addEmbedded(t, c, fmt.Sprint("n", i), i, i != 4)
	}
	b := &fakeMeshBridge{t: t, members: embeddedMembers([]string{"n1", "n2", "n3"})}
	c.bridge = b.call
	path := filepath.Join(c.dir, etcdSyncFile)
	if err := os.Mkdir(path, 0700); err != nil {
		t.Fatal(err)
	}
	if err := c.changeMember("n4", true, nil); err == nil {
		t.Fatal("failed pending write was ignored")
	}
	var op *MembershipOperation
	if err := readJSON(filepath.Join(c.dir, "membership.json"), &op); err != nil || op == nil || op.Name != "n4" || c.operation == nil {
		t.Fatalf("journal lost: %+v %v", op, err)
	}
	if len(b.synced)+len(b.configured) != 0 {
		t.Fatal("delivery before persistence")
	}
	if err := os.Remove(path); err != nil {
		t.Fatal(err)
	}
	c.cycle()
	if c.operation != nil || len(b.synced) != 4 {
		t.Fatalf("recovery failed: %+v %v", c.operation, b.synced)
	}
}
