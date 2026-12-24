package embedded

import (
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/base64"
	"encoding/json"
	"encoding/pem"
	"math/big"
	"net"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/konstpic/sharx-code/v2/mesh/agent"
	"github.com/konstpic/sharx-code/v2/mesh/protocol"
)

func TestDisabledServiceCreatesNoState(t *testing.T) {
	dir := t.TempDir()
	s := New(dir)
	defer s.Close()
	out, e := s.Call(context.Background(), Request{Operation: "status"})
	if e != nil || out.(map[string]any)["enabled"] != false {
		t.Fatal(out, e)
	}
	if _, e = os.Stat(filepath.Join(dir, "mesh")); !os.IsNotExist(e) {
		t.Fatal("disabled service created state")
	}
}
func TestAPIRejectsCommandsAndUnboundedProxy(t *testing.T) {
	s := New(t.TempDir())
	defer s.Close()
	for _, op := range []string{"exec", "shell", "put", "ssh"} {
		_, e := s.Call(context.Background(), Request{Operation: op, Data: json.RawMessage(`{"command":"touch /tmp/unwanted"}`)})
		if e == nil {
			t.Fatal(op)
		}
	}
	for _, path := range []string{"http://example.test/", "/v3/../auth/disable", "/v3/auth/disable", "/metrics", "/v3/kv/range?x=1"} {
		b, _ := json.Marshal(Proxy{Path: path, Body: json.RawMessage(`{}`)})
		if _, e := s.Call(context.Background(), Request{Operation: "etcd-proxy", Data: b}); e == nil {
			t.Fatal(path)
		}
	}
	for _, tc := range []struct {
		method, body string
		code         int
	}{{"GET", "", 405}, {"POST", `{"operation":"status","command":"x"}`, 400}, {"POST", `{"operation":"shell"}`, 422}} {
		r := httptest.NewRequest(tc.method, "/api/v1/mesh", strings.NewReader(tc.body))
		w := httptest.NewRecorder()
		s.Handler(w, r)
		if w.Code != tc.code {
			t.Fatalf("%v: %d", tc, w.Code)
		}
	}
}
func pki(t *testing.T) (string, string, string) {
	t.Helper()
	k, _ := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	ca := &x509.Certificate{SerialNumber: big.NewInt(1), Subject: pkix.Name{CommonName: "test CA"}, IsCA: true, BasicConstraintsValid: true, NotBefore: time.Now().Add(-time.Hour), NotAfter: time.Now().Add(time.Hour), KeyUsage: x509.KeyUsageCertSign}
	raw, e := x509.CreateCertificate(rand.Reader, ca, ca, &k.PublicKey, k)
	if e != nil {
		t.Fatal(e)
	}
	leafKey, _ := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	leaf := &x509.Certificate{SerialNumber: big.NewInt(2), NotBefore: ca.NotBefore, NotAfter: ca.NotAfter, IPAddresses: []net.IP{net.ParseIP("10.203.0.1"), net.ParseIP("127.0.0.1")}, ExtKeyUsage: []x509.ExtKeyUsage{x509.ExtKeyUsageClientAuth, x509.ExtKeyUsageServerAuth}, KeyUsage: x509.KeyUsageDigitalSignature}
	cert, e := x509.CreateCertificate(rand.Reader, leaf, ca, &leafKey.PublicKey, k)
	if e != nil {
		t.Fatal(e)
	}
	key, _ := x509.MarshalPKCS8PrivateKey(leafKey)
	return string(pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: raw})), string(pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: cert})), string(pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: key}))
}
func TestConfigureAndRetiredEtcdPreserveIdentityAndData(t *testing.T) {
	// Every privileged command is replaced; the service's background context is
	// cancelled so this unit test never opens interfaces or runs etcd on the host.
	bin := t.TempDir()
	pub := base64.StdEncoding.EncodeToString(make([]byte, 32))
	for name, script := range map[string]string{"ip": "#!/bin/sh\nif [ \"$1\" = '-j' ]; then echo '[]'; fi\n", "wg": "#!/bin/sh\nprintf '%s\\n' '" + pub + "'\n"} {
		if e := os.WriteFile(filepath.Join(bin, name), []byte(script), 0700); e != nil {
			t.Fatal(e)
		}
	}
	t.Setenv("PATH", bin+":"+os.Getenv("PATH"))
	t.Setenv("SHARX_MESH_FORCE_USERSPACE", "")
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	s := &Service{dir: filepath.Join(t.TempDir(), "mesh"), ctx: ctx, cancel: cancel}
	defer s.Close()
	ca, cert, key := pki(t)
	setup := Setup{Name: "n1", Overlay: "10.203.0.1", Nodes: map[string]protocol.Node{"n1": {Overlay: "10.203.0.1", Underlay: "192.0.2.1", Pubkey: pub}}, Etcd: []string{"https://10.203.0.1:2399"}, CA: ca, Cert: cert, Key: key}
	if e := s.configure(context.Background(), setup); e != nil {
		t.Fatal(e)
	}
	before, e := os.ReadFile(s.path("wireguard.key"))
	if e != nil {
		t.Fatal(e)
	}
	if e = s.configure(context.Background(), setup); e != nil {
		t.Fatal(e)
	}
	after, _ := os.ReadFile(s.path("wireguard.key"))
	if string(before) != string(after) {
		t.Fatal("reconfigure replaced identity")
	}
	cfg, e := s.config()
	if e != nil {
		t.Fatal(e)
	}
	if _, e = agent.New(s.path("config.json")); e != nil {
		t.Fatal(e)
	}
	for _, p := range []string{cfg.KeyFile, cfg.TLS.Key, s.path("config.json")} {
		st, _ := os.Stat(p)
		if st.Mode().Perm() != 0600 {
			t.Fatal(p, st.Mode())
		}
	}
	bad := setup
	bad.Nodes = map[string]protocol.Node{"n1": {Overlay: "10.203.0.1", Underlay: "192.0.2.1", Pubkey: base64.StdEncoding.EncodeToString(make([]byte, 33))}}
	if e = s.configure(context.Background(), bad); e == nil {
		t.Fatal("bad registry accepted")
	}
	if e = validateTLS(ca, cert, key, "10.203.0.9"); e == nil {
		t.Fatal("wrong server address accepted")
	}
	data := s.path("etcd-data")
	if e = os.MkdirAll(filepath.Join(data, "member"), 0700); e != nil {
		t.Fatal(e)
	}
	_ = os.WriteFile(filepath.Join(data, "member", "sentinel"), []byte("keep"), 0600)
	q := EtcdTLS{CA: ca, Cert: cert, Key: key, AllowExisting: true}
	if e = s.etcdPrepare(q); e == nil {
		t.Fatal("unretired etcd overwritten")
	}
	_ = agent.Atomic(s.path("etcd-managed.json"), map[string]bool{"retired": true})
	if e = s.etcdPrepare(q); e != nil {
		t.Fatal(e)
	}
	backups, _ := filepath.Glob(data + ".retired-*/member/sentinel")
	if len(backups) != 1 {
		t.Fatal("old etcd data not preserved", backups)
	}
	if _, e = s.etcdArgs(EtcdStart{Cluster: "n1=https://10.203.0.1:2391", State: "existing"}); e != nil {
		t.Fatal(e)
	}
	if _, e = s.etcdArgs(EtcdStart{Cluster: "n1=https://evil.test:2391", State: "new", Token: "test"}); e == nil {
		t.Fatal("arbitrary etcd endpoint accepted")
	}
}

func etcdTestService(t *testing.T, etcdJSON *EtcdStart, withData bool) *Service {
	t.Helper()
	dir := filepath.Join(t.TempDir(), "mesh")
	s := &Service{dir: dir}
	nodes := map[string]protocol.Node{
		"n1":   {Overlay: "10.203.0.1"},
		"n2":   {Overlay: "10.203.0.2"},
		"n3":   {Overlay: "10.203.0.3"},
		"n157": {Overlay: "10.203.0.157"},
	}
	if e := agent.Atomic(s.path("nodes.json"), nodes); e != nil {
		t.Fatal(e)
	}
	cfg := agent.Config{Name: "n1", Overlay: "10.203.0.1", NodesFile: s.path("nodes.json")}
	if e := agent.Atomic(s.path("config.json"), cfg); e != nil {
		t.Fatal(e)
	}
	if withData {
		if e := os.MkdirAll(filepath.Join(s.path("etcd-data"), "member"), 0700); e != nil {
			t.Fatal(e)
		}
	}
	if etcdJSON != nil {
		if e := agent.Atomic(s.path("etcd.json"), etcdJSON); e != nil {
			t.Fatal(e)
		}
	}
	return s
}

func clusterArg(t *testing.T, args []string) string {
	t.Helper()
	for _, a := range args {
		if strings.HasPrefix(a, "--initial-cluster=") {
			return strings.TrimPrefix(a, "--initial-cluster=")
		}
	}
	t.Fatal("initial-cluster flag missing", args)
	return ""
}

func TestEtcdArgsDropsStalePeersOnlyWithData(t *testing.T) {
	freshCluster := "n1=https://10.203.0.1:2391,n2=https://10.203.0.2:2391,n3=https://10.203.0.3:2391"
	stale := freshCluster + ",n160=https://10.203.0.160:2391"
	fresh := etcdTestService(t, nil, false)
	// Fresh bootstrap must not silently drop an unknown peer, omit the token,
	// or accept a single-node cluster.
	if _, e := fresh.etcdArgs(EtcdStart{Cluster: stale, State: "new", Token: "test"}); e == nil {
		t.Fatal("fresh bootstrap accepted unknown peer")
	}
	if _, e := fresh.etcdArgs(EtcdStart{Cluster: freshCluster, State: "new"}); e == nil {
		t.Fatal("fresh bootstrap accepted empty token")
	}
	if _, e := fresh.etcdArgs(EtcdStart{Cluster: "n1=https://10.203.0.1:2391", State: "new", Token: "test"}); e == nil {
		t.Fatal("fresh bootstrap accepted single-node cluster")
	}
	args, e := fresh.etcdArgs(EtcdStart{Cluster: freshCluster, State: "new", Token: "test"})
	if e != nil || clusterArg(t, args) != freshCluster {
		t.Fatal(args, e)
	}
	// A fresh learner join without data-dir also uses initial-cluster and must
	// not silently drop an unknown peer.
	if _, e = fresh.etcdArgs(EtcdStart{Cluster: stale, State: "existing"}); e == nil {
		t.Fatal("fresh join accepted unknown peer")
	}
	args, e = fresh.etcdArgs(EtcdStart{Cluster: freshCluster + ",n157=https://10.203.0.157:2391", State: "existing"})
	if e != nil || clusterArg(t, args) != freshCluster+",n157=https://10.203.0.157:2391" {
		t.Fatal(args, e)
	}
	// With an existing data directory etcd ignores --initial-cluster entirely,
	// so stale peers from a previous membership are dropped instead of blocking.
	withData := etcdTestService(t, nil, true)
	args, e = withData.etcdArgs(EtcdStart{Cluster: stale, State: "new", Token: "test"})
	if e != nil || clusterArg(t, args) != freshCluster {
		t.Fatal(args, e)
	}
	args, e = withData.etcdArgs(EtcdStart{Cluster: stale, State: "existing"})
	if e != nil || clusterArg(t, args) != freshCluster {
		t.Fatal(args, e)
	}
	// A stale etcd.json naming only the local node plus a removed peer starts.
	args, e = withData.etcdArgs(EtcdStart{Cluster: "n1=https://10.203.0.1:2391,n160=https://10.203.0.160:2391", State: "existing"})
	if e != nil || clusterArg(t, args) != "n1=https://10.203.0.1:2391" {
		t.Fatal(args, e)
	}
	// The local node must always be present and known endpoints must match.
	if _, e = withData.etcdArgs(EtcdStart{Cluster: "n2=https://10.203.0.2:2391,n160=https://10.203.0.160:2391", State: "existing"}); e == nil {
		t.Fatal("cluster without local node accepted")
	}
	for _, bad := range []string{
		"n1=https://10.203.0.1:2391,n2=https://10.203.0.9:2391",
		"n1=https://10.203.0.1:2391,n1=https://10.203.0.1:2391",
		"n1=https://10.203.0.1:2391,",
		"n1",
	} {
		if _, e = withData.etcdArgs(EtcdStart{Cluster: bad, State: "existing"}); e == nil {
			t.Fatalf("malformed cluster accepted: %q", bad)
		}
	}
}

func TestEtcdSyncUpdatesConfigWithoutRestart(t *testing.T) {
	s := etcdTestService(t, &EtcdStart{Cluster: "n1=https://10.203.0.1:2391,n2=https://10.203.0.2:2391", State: "new", Token: "tok"}, true)
	next := "n1=https://10.203.0.1:2391,n2=https://10.203.0.2:2391,n157=https://10.203.0.157:2391"
	b, _ := json.Marshal(EtcdSync{Cluster: next})
	if _, e := s.Call(context.Background(), Request{Operation: "etcd-sync", Data: b}); e != nil {
		t.Fatal(e)
	}
	raw, e := os.ReadFile(s.path("etcd.json"))
	if e != nil {
		t.Fatal(e)
	}
	var got EtcdStart
	if e = json.Unmarshal(raw, &got); e != nil {
		t.Fatal(e)
	}
	if got.Cluster != next || got.State != "new" || got.Token != "tok" {
		t.Fatalf("unexpected synced config: %+v", got)
	}
	s.mu.Lock()
	up := s.etcdUp
	s.mu.Unlock()
	if up {
		t.Fatal("etcd-sync started etcd")
	}
	// Idempotent repeat and preserved state for an existing bootstrap.
	if _, e = s.Call(context.Background(), Request{Operation: "etcd-sync", Data: b}); e != nil {
		t.Fatal(e)
	}
	existing := etcdTestService(t, &EtcdStart{Cluster: "n1=https://10.203.0.1:2391", State: "existing"}, true)
	b, _ = json.Marshal(EtcdSync{Cluster: next})
	if _, e = existing.Call(context.Background(), Request{Operation: "etcd-sync", Data: b}); e != nil {
		t.Fatal(e)
	}
	raw, _ = os.ReadFile(existing.path("etcd.json"))
	got = EtcdStart{}
	_ = json.Unmarshal(raw, &got)
	if got.Cluster != next || got.State != "existing" || got.Token != "" {
		t.Fatalf("unexpected synced config: %+v", got)
	}
	// A lagging registry must not turn a partial update into an acknowledgement.
	staleB, _ := json.Marshal(EtcdSync{Cluster: stale})
	if _, e = existing.Call(context.Background(), Request{Operation: "etcd-sync", Data: staleB}); e == nil {
		t.Fatal("sync acknowledged unknown voter")
	}
	// Invalid clusters are rejected (even when unchanged) and the file stays untouched.
	badB, _ := json.Marshal(EtcdSync{Cluster: "n1=https://10.203.0.9:2391"})
	if _, e = existing.Call(context.Background(), Request{Operation: "etcd-sync", Data: badB}); e == nil {
		t.Fatal("invalid cluster accepted")
	}
	emptyB, _ := json.Marshal(EtcdSync{})
	if _, e = existing.Call(context.Background(), Request{Operation: "etcd-sync", Data: emptyB}); e == nil {
		t.Fatal("empty cluster accepted")
	}
	raw2, _ := os.ReadFile(existing.path("etcd.json"))
	if string(raw2) != string(raw) {
		t.Fatal("failed sync changed etcd.json")
	}
	// An unchanged invalid stored config is still validated.
	broken := etcdTestService(t, &EtcdStart{Cluster: "n1=https://10.203.0.9:2391", State: "existing"}, true)
	brokenB, _ := json.Marshal(EtcdSync{Cluster: "n1=https://10.203.0.9:2391"})
	if _, e = broken.Call(context.Background(), Request{Operation: "etcd-sync", Data: brokenB}); e == nil {
		t.Fatal("unchanged invalid cluster accepted")
	}
	// A participant without etcd.json is not a member.
	none := etcdTestService(t, nil, true)
	if _, e = none.Call(context.Background(), Request{Operation: "etcd-sync", Data: b}); e == nil {
		t.Fatal("sync accepted without etcd.json")
	}
}

const stale = "n1=https://10.203.0.1:2391,n2=https://10.203.0.2:2391,n3=https://10.203.0.3:2391,n160=https://10.203.0.160:2391"

func waitEtcdState(t *testing.T, s *Service, wantUp bool, wantErr string) {
	t.Helper()
	deadline := time.Now().Add(8 * time.Second)
	for time.Now().Before(deadline) {
		s.mu.Lock()
		up, last := s.etcdUp, s.lastError
		s.mu.Unlock()
		if up == wantUp && (wantErr == "" || last == wantErr) {
			return
		}
		time.Sleep(50 * time.Millisecond)
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	t.Fatalf("etcd state not reached: up=%v err=%q", s.etcdUp, s.lastError)
}

func TestEtcdStartReReadsConfigAndClearsError(t *testing.T) {
	bin := t.TempDir()
	stub := filepath.Join(bin, "etcd")
	if e := os.WriteFile(stub, []byte("#!/bin/sh\nexec sleep 60\n"), 0700); e != nil {
		t.Fatal(e)
	}
	old := etcdBinary
	etcdBinary = stub
	t.Cleanup(func() { etcdBinary = old })
	ctx, cancel := context.WithCancel(context.Background())
	s := etcdTestService(t, &EtcdStart{Cluster: "n1=https://10.203.0.9:2391", State: "existing"}, true)
	s.ctx, s.cancel = ctx, cancel
	defer s.Close()
	s.startEtcd()
	waitEtcdState(t, s, false, "invalid etcd cluster")
	// Fixing etcd.json is picked up without restarting the service.
	if e := agent.Atomic(s.path("etcd.json"), EtcdStart{Cluster: stale, State: "existing"}); e != nil {
		t.Fatal(e)
	}
	waitEtcdState(t, s, true, "")
	s.mu.Lock()
	if s.lastError != "" {
		t.Fatalf("lastError not cleared: %q", s.lastError)
	}
	s.mu.Unlock()
	cancel()
	select {
	case <-s.etcdDone:
	case <-time.After(8 * time.Second):
		t.Fatal("etcd goroutine did not stop")
	}
}

func TestEtcdStartHonoursCancelledContext(t *testing.T) {
	bin := t.TempDir()
	marker := filepath.Join(bin, "started")
	stub := filepath.Join(bin, "etcd")
	if e := os.WriteFile(stub, []byte("#!/bin/sh\ntouch '"+marker+"'\nexec sleep 60\n"), 0700); e != nil {
		t.Fatal(e)
	}
	old := etcdBinary
	etcdBinary = stub
	t.Cleanup(func() { etcdBinary = old })
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	s := etcdTestService(t, &EtcdStart{Cluster: stale, State: "existing"}, true)
	s.ctx, s.cancel = ctx, cancel
	defer s.Close()
	s.startEtcd()
	select {
	case <-s.etcdDone:
	case <-time.After(2 * time.Second):
		t.Fatal("cancelled startEtcd did not exit")
	}
	if _, e := os.Stat(marker); !os.IsNotExist(e) {
		t.Fatal("etcd was started after cancellation")
	}
}

func TestEtcdRestartBackoffGrowsOnCrashLoop(t *testing.T) {
	bin := t.TempDir()
	starts := filepath.Join(bin, "starts")
	stub := filepath.Join(bin, "etcd")
	if e := os.WriteFile(stub, []byte("#!/bin/sh\necho x >> '"+starts+"'\nexit 1\n"), 0700); e != nil {
		t.Fatal(e)
	}
	oldBin, oldBase, oldMax, oldStable := etcdBinary, etcdRestartBackoff, etcdMaxBackoff, etcdStableRun
	etcdBinary, etcdRestartBackoff, etcdMaxBackoff, etcdStableRun = stub, 10*time.Millisecond, 40*time.Millisecond, time.Minute
	// Observe the requested timers directly. Process startup latency under
	// load is unrelated to backoff and can exceed an entire retry window.
	oldAfter := etcdRetryAfter
	var delays []time.Duration
	want := []time.Duration{10 * time.Millisecond, 20 * time.Millisecond, 40 * time.Millisecond, 40 * time.Millisecond}
	done := make(chan struct{})
	etcdRetryAfter = func(d time.Duration) <-chan time.Time {
		delays = append(delays, d)
		if len(delays) == len(want) {
			close(done)
			return nil // wait for cancellation
		}
		return time.After(0)
	}
	t.Cleanup(func() {
		etcdRetryAfter = oldAfter
		etcdBinary, etcdRestartBackoff, etcdMaxBackoff, etcdStableRun = oldBin, oldBase, oldMax, oldStable
	})
	ctx, cancel := context.WithCancel(context.Background())
	s := etcdTestService(t, &EtcdStart{Cluster: stale, State: "existing"}, true)
	s.ctx, s.cancel = ctx, cancel
	defer s.Close()
	s.startEtcd()
	select {
	case <-done:
	case <-time.After(10 * time.Second):
		t.Fatal("restart loop did not reach the maximum backoff")
	}
	if !slices.Equal(delays, want) {
		t.Fatalf("restart delays %v, want %v", delays, want)
	}
	b, e := os.ReadFile(starts)
	if e != nil {
		t.Fatal(e)
	}
	n := strings.Count(string(b), "x")
	if n != len(want) {
		t.Fatalf("starts=%d, want %d", n, len(want))
	}
}
