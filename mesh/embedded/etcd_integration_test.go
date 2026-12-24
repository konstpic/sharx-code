package embedded

import (
	"bytes"
	"context"
	"crypto/tls"
	"crypto/x509"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/konstpic/sharx-code/v2/mesh/agent"
	"github.com/konstpic/sharx-code/v2/mesh/protocol"
)

// TestEtcdIntegrationStaleConfigAndSync runs a real etcd binary. Enable with
// ETCD_BIN=/usr/local/bin/etcd and an overlay address 10.203.0.1 bound on a
// loopback/interface of the test host (see Docker network 10.203.0.0/24).
func TestEtcdIntegrationStaleConfigAndSync(t *testing.T) {
	bin := os.Getenv("ETCD_BIN")
	if bin == "" {
		t.Skip("ETCD_BIN not set")
	}
	old := etcdBinary
	etcdBinary = bin
	t.Cleanup(func() { etcdBinary = old })

	s := integrationService(t, bin)
	// Bootstrap a real single-member etcd data directory, then stop it. This
	// mirrors a voter whose etcd-data already holds the authoritative membership.
	boot := exec.Command(bin, integrationEtcdArgs(s)...)
	boot.Stdout, boot.Stderr = os.Stdout, os.Stderr
	if e := boot.Start(); e != nil {
		t.Fatal(e)
	}
	waitHTTP(t, s, func() error { _, e := integrationCall(s, "/v3/maintenance/status", `{}`); return e }, 15*time.Second)
	_ = boot.Process.Signal(syscall.SIGTERM)
	_ = boot.Wait()

	// (a) Stale etcd.json names a peer removed from nodes.json (n2) and misses a
	// newly added member (n157); data-dir exists, so the service must start.
	if e := agent.Atomic(s.path("etcd.json"), EtcdStart{Cluster: "n1=https://10.203.0.1:2391,n2=https://10.203.0.2:2391", State: "new", Token: "itest"}); e != nil {
		t.Fatal(e)
	}
	s.startEtcd()
	waitHTTP(t, s, func() error {
		s.mu.Lock()
		up := s.etcdUp
		s.mu.Unlock()
		if !up {
			return io.EOF
		}
		_, e := integrationCall(s, "/v3/maintenance/status", `{}`)
		return e
	}, 20*time.Second)
	members := integrationMembers(t, s)
	if len(members) != 1 || members[0] != "n1" {
		t.Fatalf("unexpected members after stale start: %v", members)
	}
	// (c) etcd-sync rewrites etcd.json without restarting the running etcd.
	if e := agent.Atomic(s.path("etcd.json"), s.readEtcdStart(t)); e != nil {
		t.Fatal(e)
	}
	if _, e := integrationCall(s, "/v3/kv/put", `{"key":"a2V5","value":"dmFsdWU="}`); e != nil {
		t.Fatal("put before sync", e)
	}
	procBefore := integrationEtcdProc(t, s)
	syncB, _ := json.Marshal(EtcdSync{Cluster: "n1=https://10.203.0.1:2391,n157=https://10.203.0.157:2391"})
	if _, e := s.Call(context.Background(), Request{Operation: "etcd-sync", Data: syncB}); e != nil {
		t.Fatal(e)
	}
	got := s.readEtcdStart(t)
	if got.Cluster != "n1=https://10.203.0.1:2391,n157=https://10.203.0.157:2391" || got.State != "new" || got.Token != "itest" {
		t.Fatalf("synced config %+v", got)
	}
	if procAfter := integrationEtcdProc(t, s); procAfter != procBefore {
		t.Fatalf("etcd restarted on sync: %s vs %s", procBefore, procAfter)
	}
	if out, e := integrationCall(s, "/v3/kv/range", `{"key":"a2V5"}`); e != nil || !strings.Contains(out, "dmFsdWU=") {
		t.Fatalf("data lost after sync: %s %v", out, e)
	}
	// Stop the service cleanly.
	s.Close()

	// (b) Fresh join without a data directory with a removed peer must fail.
	fresh := integrationService(t, bin)
	staleB, _ := json.Marshal(EtcdStart{Cluster: "n1=https://10.203.0.1:2391,n2=https://10.203.0.2:2391", State: "existing"})
	if _, e := fresh.Call(context.Background(), Request{Operation: "etcd-start", Data: staleB}); e == nil {
		t.Fatal("fresh join accepted stale peer")
	}
	if _, e := os.Stat(filepath.Join(fresh.path("etcd-data"), "member")); !os.IsNotExist(e) {
		t.Fatal("fresh join started etcd")
	}
}

func integrationService(t *testing.T, bin string) *Service {
	t.Helper()
	dir := filepath.Join(t.TempDir(), "mesh")
	s := &Service{dir: dir}
	ca, cert, key := pki(t)
	for name, data := range map[string]string{
		"etcd-ca.crt": ca, "etcd-server.crt": cert, "etcd-server.key": key,
		"ca.crt": ca, "client.crt": cert, "client.key": key,
	} {
		if e := agent.Write(s.path(name), []byte(data), 0600); e != nil {
			t.Fatal(e)
		}
	}
	nodes := map[string]protocol.Node{
		"n1":   {Overlay: "10.203.0.1", Underlay: "192.0.2.1"},
		"n157": {Overlay: "10.203.0.157", Underlay: "192.0.2.157"},
	}
	if e := agent.Atomic(s.path("nodes.json"), nodes); e != nil {
		t.Fatal(e)
	}
	cfg := agent.Config{Name: "n1", Overlay: "10.203.0.1", NodesFile: s.path("nodes.json"), TLS: agent.TLSFiles{CA: s.path("ca.crt"), Cert: s.path("client.crt"), Key: s.path("client.key")}}
	if e := agent.Atomic(s.path("config.json"), cfg); e != nil {
		t.Fatal(e)
	}
	ctx, cancel := context.WithCancel(context.Background())
	s.ctx, s.cancel = ctx, cancel
	t.Cleanup(func() { cancel() })
	return s
}

func (s *Service) readEtcdStart(t *testing.T) EtcdStart {
	t.Helper()
	b, e := os.ReadFile(s.path("etcd.json"))
	if e != nil {
		t.Fatal(e)
	}
	var q EtcdStart
	if e = json.Unmarshal(b, &q); e != nil {
		t.Fatal(e)
	}
	return q
}

func integrationEtcdArgs(s *Service) []string {
	client := "https://10.203.0.1:2399"
	peer := "https://10.203.0.1:2391"
	return []string{"--name=n1", "--data-dir=" + s.path("etcd-data"), "--initial-cluster-state=new", "--initial-cluster=n1=" + peer, "--initial-cluster-token=itest", "--listen-client-urls=" + client + ",https://127.0.0.1:2399", "--advertise-client-urls=" + client, "--listen-peer-urls=" + peer, "--initial-advertise-peer-urls=" + peer, "--cert-file=" + s.path("etcd-server.crt"), "--key-file=" + s.path("etcd-server.key"), "--trusted-ca-file=" + s.path("etcd-ca.crt"), "--client-cert-auth=true", "--peer-cert-file=" + s.path("etcd-server.crt"), "--peer-key-file=" + s.path("etcd-server.key"), "--peer-trusted-ca-file=" + s.path("etcd-ca.crt"), "--peer-client-cert-auth=true"}
}

func integrationHTTPClient(t *testing.T, s *Service) *http.Client {
	t.Helper()
	pair, e := tls.LoadX509KeyPair(s.path("client.crt"), s.path("client.key"))
	if e != nil {
		t.Fatal(e)
	}
	ca, e := os.ReadFile(s.path("ca.crt"))
	if e != nil {
		t.Fatal(e)
	}
	roots := x509.NewCertPool()
	if !roots.AppendCertsFromPEM(ca) {
		t.Fatal("bad CA")
	}
	return &http.Client{Timeout: 3 * time.Second, Transport: &http.Transport{TLSClientConfig: &tls.Config{RootCAs: roots, Certificates: []tls.Certificate{pair}, MinVersion: tls.VersionTLS12}}}
}

func integrationCall(s *Service, path, body string) (string, error) {
	pair, e := tls.LoadX509KeyPair(s.path("client.crt"), s.path("client.key"))
	if e != nil {
		return "", e
	}
	ca, e := os.ReadFile(s.path("ca.crt"))
	if e != nil {
		return "", e
	}
	roots := x509.NewCertPool()
	roots.AppendCertsFromPEM(ca)
	cl := &http.Client{Timeout: 3 * time.Second, Transport: &http.Transport{TLSClientConfig: &tls.Config{RootCAs: roots, Certificates: []tls.Certificate{pair}, MinVersion: tls.VersionTLS12}}}
	defer cl.CloseIdleConnections()
	resp, e := cl.Post("https://127.0.0.1:2399"+path, "application/json", bytes.NewReader([]byte(body)))
	if e != nil {
		return "", e
	}
	defer resp.Body.Close()
	data, _ := io.ReadAll(resp.Body)
	if resp.StatusCode != 200 {
		return string(data), errors.New("HTTP " + resp.Status + ": " + string(bytes.TrimSpace(data)))
	}
	return string(data), nil
}

func waitHTTP(t *testing.T, s *Service, check func() error, timeout time.Duration) {
	t.Helper()
	deadline := time.Now().Add(timeout)
	var last error
	for time.Now().Before(deadline) {
		if last = check(); last == nil {
			return
		}
		time.Sleep(100 * time.Millisecond)
	}
	t.Fatalf("etcd not ready: %v", last)
}

func integrationMembers(t *testing.T, s *Service) []string {
	t.Helper()
	out, e := integrationCall(s, "/v3/cluster/member/list", `{}`)
	if e != nil {
		t.Fatal(e)
	}
	var r struct {
		Members []struct {
			Name string `json:"name"`
		} `json:"members"`
	}
	if e = json.Unmarshal([]byte(out), &r); e != nil {
		t.Fatal(e)
	}
	names := []string{}
	for _, m := range r.Members {
		names = append(names, m.Name)
	}
	return names
}

// integrationEtcdProc identifies the running etcd process by PID and kernel
// start time, so a restart caused by etcd-sync is actually detected.
func integrationEtcdProc(t *testing.T, s *Service) string {
	t.Helper()
	entries, e := os.ReadDir("/proc")
	if e != nil {
		t.Fatal(e)
	}
	needle := s.path("etcd-data")
	for _, entry := range entries {
		if _, e := strconv.Atoi(entry.Name()); e != nil {
			continue
		}
		cmdline, e := os.ReadFile(filepath.Join("/proc", entry.Name(), "cmdline"))
		if e != nil || !strings.Contains(strings.ReplaceAll(string(cmdline), "\x00", " "), needle) {
			continue
		}
		stat, e := os.ReadFile(filepath.Join("/proc", entry.Name(), "stat"))
		if e != nil {
			t.Fatal(e)
		}
		fields := strings.Fields(string(stat))
		if len(fields) > 21 {
			return entry.Name() + ":" + fields[21]
		}
		return entry.Name()
	}
	t.Fatal("etcd process not found")
	return ""
}

// TestEtcdAgentHarness exposes a real embedded mesh service over HTTP for the
// multi-container etcd scenario. It is started directly by the harness script:
//
//	ETCD_AGENT_DIR=/data ETCD_AGENT_LISTEN=:18080 go test -run TestEtcdAgentHarness ./mesh/embedded
func TestEtcdAgentHarness(t *testing.T) {
	dir := os.Getenv("ETCD_AGENT_DIR")
	if dir == "" {
		t.Skip("ETCD_AGENT_DIR not set")
	}
	listen := os.Getenv("ETCD_AGENT_LISTEN")
	if listen == "" {
		listen = ":18080"
	}
	s := &Service{dir: filepath.Join(dir, "mesh")}
	ctx, cancel := context.WithCancel(context.Background())
	s.ctx, s.cancel = ctx, cancel
	s.startEtcd()
	mux := http.NewServeMux()
	mux.HandleFunc("/api/v1/mesh", s.Handler)
	mux.HandleFunc("/etcd.json", func(w http.ResponseWriter, r *http.Request) {
		b, e := os.ReadFile(s.path("etcd.json"))
		if e != nil {
			http.Error(w, "missing", 404)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write(b)
	})
	mux.HandleFunc("/running", func(w http.ResponseWriter, r *http.Request) {
		s.mu.Lock()
		up := s.etcdUp
		s.mu.Unlock()
		_, _ = w.Write([]byte(fmt.Sprint(up)))
	})
	if e := http.ListenAndServe(listen, mux); e != nil {
		t.Fatal(e)
	}
}
