// Package engine runs HAProxy or nginx for the agent: it validates and renders a spec, swaps the live config
// atomically, reloads gracefully, restarts the process if it dies, and reports backend health.
package engine

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/konstpic/sharx-code/v2/balancer/render"
	"github.com/konstpic/sharx-code/v2/balancer/spec"
	"github.com/konstpic/sharx-code/v2/logger"
)

// Manager owns the engine process and the on-disk state (spec.json, live config).
type Manager struct {
	dir string

	mu        sync.Mutex
	cur       spec.Spec // resolved addresses used by the running engine
	desired   spec.Spec // original panel spec, including temporarily unresolved members
	hash      string
	rendered  string
	engine    string
	cmd       *exec.Cmd
	exited    <-chan error
	want      bool // the process should be running
	lastErr   string
	appliedAt time.Time
	version   map[string]string
	metrics   metricsStore
	socks     *sockTracker
	cnt       counters
}

// New creates a manager storing its state under dir.
func New(dir string) *Manager {
	m := &Manager{dir: dir, version: map[string]string{}, socks: newSockTracker()}
	go m.collectLoop()
	go m.watchHealth()
	go m.watchDNS()
	go m.watchSystem()
	go m.watchLogLevel()
	logger.SetSource("balancer")
	logger.SetMinEmitLevel(m.LogLevel())
	return m
}

func haproxyBin() string { return envOr("HAPROXY_BIN", "haproxy") }
func nginxBin() string   { return envOr("NGINX_BIN", "nginx") }

func envOr(k, d string) string {
	if v := os.Getenv(k); v != "" {
		return v
	}
	return d
}

func (m *Manager) livePath(engine string) string {
	if engine == spec.EngineNginx {
		return filepath.Join(m.dir, "nginx.conf")
	}
	return filepath.Join(m.dir, "haproxy.cfg")
}

// Restore starts the engine from the last applied spec (after an agent restart) so traffic flows without the panel.
func (m *Manager) Restore() error {
	b, err := os.ReadFile(filepath.Join(m.dir, "spec.json"))
	if err != nil {
		return nil
	}
	var s spec.Spec
	if err := json.Unmarshal(b, &s); err != nil {
		return fmt.Errorf("stored spec is corrupt: %w", err)
	}
	return m.Apply(context.Background(), s)
}

// Apply validates the spec, renders and checks the config with the engine itself, then swaps and reloads it.
// On any failure the running configuration is left untouched.
func (m *Manager) Apply(ctx context.Context, s spec.Spec) error {
	m.cnt.applies.Add(1)
	if err := s.Validate(); err != nil {
		return m.fail(err)
	}
	resolved := s
	if s.Engine == spec.EngineNginx && len(s.Pools) > 0 {
		resolved = resolveForNginx(s)
	}
	return m.applyResolved(ctx, s, resolved, false)
}

func (m *Manager) applyResolved(ctx context.Context, desired, s spec.Spec, refresh bool) error {
	panelHash := desired.Hash()
	m.mu.Lock()
	defer m.mu.Unlock()
	// DNS work runs outside the lock. A newer Apply or Stop wins.
	if refresh && (!m.want || panelHash != m.hash) {
		return nil
	}
	if err := ctx.Err(); err != nil {
		return m.failLocked(err)
	}
	if len(desired.Pools) > 0 && len(s.Pools) == 0 {
		return m.failLocked(errors.New("no pool has a resolvable backend"))
	}
	var text string
	if len(s.Pools) > 0 {
		var err error
		text, err = render.Render(s)
		if err != nil {
			return m.failLocked(err)
		}
	}
	unchanged := m.rendered == text && m.engine == s.Engine && m.cmd != nil
	if unchanged && m.hash == panelHash {
		m.lastErr = ""
		return nil
	}

	if err := os.MkdirAll(m.dir, 0o755); err != nil {
		return m.failLocked(err)
	}
	// spec.json is the source of truth for Restore. Publish it only after
	// activation succeeds, including when a hostname resolves to the same IP.
	path := filepath.Join(m.dir, "spec.json")
	data, err := json.Marshal(desired)
	if err != nil {
		return m.failLocked(err)
	}
	defer os.Remove(path + ".new")
	if err = os.WriteFile(path+".new", data, 0o600); err != nil {
		return m.failLocked(err)
	}
	commit := func() error { return os.Rename(path+".new", path) }
	switch {
	case len(desired.Pools) == 0:
		if err = commit(); err == nil {
			m.stopLocked()
		}
	case unchanged:
		err = commit()
	default:
		if err := m.checkNewIPv6Listeners(s); err != nil {
			return m.failLocked(err)
		}
		err = m.activateLocked(ctx, s.Engine, text, commit)
	}
	if err != nil {
		return m.failLocked(err)
	}
	m.engine, m.desired, m.cur, m.hash, m.rendered = s.Engine, desired, s, panelHash, text
	m.lastErr, m.appliedAt = "", time.Now()
	warnKeepalive(s)
	logConfig.Infof("apply: config applied engine=%s pools=%d spec=%s %s", s.Engine, len(s.Pools), panelHash[:12], describePools(s))
	return nil
}

// Engine config tests do not bind ports and reload signals are asynchronous.
// Before replacing a working configuration, check new IPv6 sockets. Sockets
// already owned by this engine must stay open while it reloads.
func (m *Manager) checkNewIPv6Listeners(s spec.Spec) error {
	type listener struct {
		proto string
		port  int
	}
	active := map[listener]bool{}
	if m.cmd != nil {
		for _, p := range m.cur.Pools {
			if p.DualStack {
				active[listener{p.Proto, p.ListenPort}] = true
			}
		}
	}
	for _, p := range s.Pools {
		if !p.DualStack || active[listener{p.Proto, p.ListenPort}] {
			continue
		}
		addr := net.JoinHostPort("::", strconv.Itoa(p.ListenPort))
		var err error
		if p.Proto == spec.ProtoUDP {
			var c net.PacketConn
			if c, err = net.ListenPacket("udp6", addr); err == nil {
				err = c.Close()
			}
		} else {
			var l net.Listener
			if l, err = net.Listen("tcp6", addr); err == nil {
				err = l.Close()
			}
		}
		if err != nil {
			return fmt.Errorf("pool %d: cannot bind IPv6 %s listener %s: %w", p.ID, p.Proto, addr, err)
		}
	}
	return nil
}

func (m *Manager) activateLocked(ctx context.Context, engine, text string, commit func() error) error {
	live := m.livePath(engine)
	candidate := live + ".new"
	defer os.Remove(candidate)
	if err := os.WriteFile(candidate, []byte(text), 0o600); err != nil {
		return err
	}
	if out, err := checkConfig(ctx, engine, candidate); err != nil {
		return fmt.Errorf("%s rejected the config: %v: %s", engine, err, truncate(out))
	}
	// Keep the previous file available for atomic rollback, even if the
	// engine exits and its supervisor is already waiting to restart it.
	backup := live + ".previous"
	if err := os.Remove(backup); err != nil && !os.IsNotExist(err) {
		return err
	}
	hadLive := true
	if err := os.Link(live, backup); os.IsNotExist(err) {
		hadLive = false
	} else if err != nil {
		return err
	}
	if err := os.Rename(candidate, live); err != nil {
		_ = os.Remove(backup)
		return err
	}

	oldEngine, oldWant := m.engine, m.want
	switched := m.cmd != nil && oldEngine != engine
	if switched {
		m.stopLocked()
	}
	m.engine = engine
	start := m.cmd == nil
	var err error
	if start {
		err = m.startLocked(live)
		if err == nil {
			// Start only confirms exec. Catch immediate startup failures
			// (e.g. a bind error) before committing a new restart target.
			select {
			case exit := <-m.exited:
				m.cmd, m.exited = nil, nil
				err = fmt.Errorf("%s exited during startup: %v", engine, exit)
			case <-time.After(200 * time.Millisecond):
			}
		}
	} else {
		err = m.reloadLocked()
	}
	activated := err == nil
	if activated {
		err = commit()
	}
	if err == nil {
		_ = os.Remove(backup)
		return nil
	}
	if start && activated {
		m.stopLocked()
	}
	m.engine, m.want = oldEngine, oldWant
	var rollback error
	if hadLive {
		rollback = os.Rename(backup, live)
	} else {
		rollback = os.Remove(live)
	}
	if rollback != nil && engine == oldEngine {
		m.want = false // never let the supervisor launch a rejected file
	} else if switched && oldWant {
		rollback = errors.Join(rollback, m.startLocked(m.livePath(oldEngine)))
	} else if activated && !start {
		rollback = errors.Join(rollback, m.reloadLocked())
	}
	if rollback != nil {
		return errors.Join(err, fmt.Errorf("engine rollback failed: %w", rollback))
	}
	return err
}

func (m *Manager) fail(err error) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.failLocked(err)
}

func (m *Manager) failLocked(err error) error {
	m.lastErr = err.Error()
	m.cnt.applyErrors.Add(1)
	logConfig.Errorf("apply failed: %v", err)
	return err
}

func truncate(s string) string {
	if len(s) > 800 {
		return s[:800] + "..."
	}
	return s
}

func checkConfig(ctx context.Context, engine, path string) (string, error) {
	ctx, cancel := context.WithTimeout(ctx, 20*time.Second)
	defer cancel()
	var cmd *exec.Cmd
	if engine == spec.EngineNginx {
		cmd = exec.CommandContext(ctx, nginxBin(), "-t", "-c", path)
	} else {
		cmd = exec.CommandContext(ctx, haproxyBin(), "-c", "-f", path)
	}
	out, err := cmd.CombinedOutput()
	return string(out), err
}

func (m *Manager) command(live string) *exec.Cmd {
	if m.engine == spec.EngineNginx {
		return exec.Command(nginxBin(), "-c", live, "-g", "daemon off;")
	}
	return exec.Command(haproxyBin(), "-W", "-db", "-f", live)
}

func (m *Manager) startLocked(live string) error {
	cmd := m.command(live)
	// HAProxy logs sessions to stdout (log stdout), nginx to stderr/stdout (error_log, access_log): both flow into the
	// journal as parsed events and are still mirrored to the container log.
	finish := logger.CaptureOutputFunc(cmd, logger.Entry{Source: "balancer", Component: CompEngine}, m.classifyEngineLine)
	if err := cmd.Start(); err != nil {
		finish()
		return err
	}
	exited := make(chan error, 1)
	m.cmd, m.want, m.exited = cmd, true, exited
	logEngine.Infof("%s started pid=%d", m.engine, cmd.Process.Pid)
	go m.supervise(cmd, live, finish, exited)
	return nil
}

// supervise restarts the engine if it exits while it should be running.
func (m *Manager) supervise(cmd *exec.Cmd, live string, finish func(), exited chan<- error) {
	err := cmd.Wait()
	exited <- err // startup and shutdown waiters hold m.mu
	finish()
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.cmd != cmd {
		return // replaced or stopped on purpose
	}
	m.cmd, m.exited = nil, nil
	if !m.want {
		return
	}
	logEngine.Errorf("%s exited unexpectedly: %v; restarting in 2s (existing client connections are lost)", m.engine, err)
	m.lastErr = fmt.Sprintf("engine exited: %v", err)
	go func() {
		time.Sleep(2 * time.Second)
		m.mu.Lock()
		defer m.mu.Unlock()
		if m.want && m.cmd == nil && live == m.livePath(m.engine) {
			if err := m.startLocked(live); err != nil {
				m.lastErr = err.Error()
			}
		}
	}()
}

func (m *Manager) reloadLocked() error {
	if m.cmd == nil || m.cmd.Process == nil {
		return errors.New("engine is not running")
	}
	sig := syscall.SIGUSR2 // haproxy master-worker: graceful re-exec
	if m.engine == spec.EngineNginx {
		sig = syscall.SIGHUP
	}
	m.cnt.reloads.Add(1)
	logEngine.Infof("reload requested (%s, signal %v): existing connections stay on the old worker, new ones use the new config", m.engine, sig)
	return m.cmd.Process.Signal(sig)
}

func (m *Manager) stopLocked() {
	m.want = false
	cmd, exited := m.cmd, m.exited
	m.cmd, m.exited = nil, nil
	if cmd != nil && cmd.Process != nil {
		_ = cmd.Process.Signal(syscall.SIGTERM)
		// Give the old engine time to release the port before a switch.
		if exited != nil {
			select {
			case <-exited:
			case <-time.After(2 * time.Second):
			}
		}
	}
}

// Stop terminates the engine.
func (m *Manager) Stop() {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.stopLocked()
}

// MemberStatus is the health of one backend.
type MemberStatus struct {
	Host     string `json:"host"`
	Port     int    `json:"port"`
	Up       *bool  `json:"up"` // nil = unknown (UDP)
	Sessions int    `json:"sessions"`
	Total    int64  `json:"total"` // connections served since the engine started (HAProxy only)
	// RTTMs is the TCP connect latency from this balancer to the member, in milliseconds; nil when
	// not measured (UDP members, or the probe failed). Used by balancer pools with weightMode "ping"
	// (see web/service/balancer_weight.go) to weight members by how close they are to this balancer.
	RTTMs *int64 `json:"rttMs,omitempty"`
}

// PoolStatus is the health of one pool.
type PoolStatus struct {
	ID    int    `json:"id"`
	Port  int    `json:"port"`
	Proto string `json:"proto"`
	// Listening is whether the listener really accepts connections on the port (false = the bind failed, e.g. the port is
	// taken by another program). nil for UDP, where this cannot be probed.
	Listening     *bool          `json:"listening"`
	ListeningIPv6 *bool          `json:"listeningIpv6,omitempty"`
	Members       []MemberStatus `json:"members"`
}

// Status is what the agent reports to the panel.
type Status struct {
	DualStackSupported bool         `json:"dualStackSupported"`
	Engine             string       `json:"engine"`
	Running            bool         `json:"running"`
	Hash               string       `json:"hash"`
	AppliedAt          int64        `json:"appliedAt"`
	LastError          string       `json:"lastError"`
	Pools              []PoolStatus `json:"pools"`
	Diag               Diag         `json:"diag"`
}

// Status probes the backends and reads engine statistics.
func (m *Manager) Status() Status {
	m.mu.Lock()
	st := Status{DualStackSupported: true, Engine: m.engine, Running: m.cmd != nil, Hash: m.hash, LastError: m.lastErr}
	if !m.appliedAt.IsZero() {
		st.AppliedAt = m.appliedAt.Unix()
	}
	cur := m.cur
	engine := m.engine
	m.mu.Unlock()

	var stats map[string]haproxyServer
	if engine == spec.EngineHAProxy && st.Running {
		stats, _ = readHAProxyStats()
	}
	sel := map[string]int64{}
	for _, p := range cur.Pools {
		ps := PoolStatus{ID: p.ID, Port: p.ListenPort, Proto: p.Proto}
		if p.Proto == spec.ProtoTCP && st.Running {
			l := probeTCP("127.0.0.1", p.ListenPort)
			if p.DualStack {
				v6 := probeTCP("::1", p.ListenPort)
				ps.ListeningIPv6 = &v6
				l = l && v6
			}
			ps.Listening = &l
		}
		for i, mem := range p.Members {
			ms := MemberStatus{Host: mem.Host, Port: mem.Port}
			var probedUp *bool
			var probedRTT int64
			if p.Proto == spec.ProtoTCP {
				up, rtt := probeTCPTimed(mem.Host, mem.Port)
				probedUp = &up
				probedRTT = rtt
			}
			if hs, ok := stats[fmt.Sprintf("be_%d/s%d", p.ID, i)]; ok {
				up := hs.Up
				ms.Up, ms.Sessions, ms.Total = &up, hs.Sessions, hs.Total
				sel[fmt.Sprintf("%d/%s:%d", p.ID, mem.Host, mem.Port)] = hs.Total
			} else if probedUp != nil {
				ms.Up = probedUp
			}
			// RTT comes from this balancer's own TCP-connect probe regardless of the health source
			// above (HAProxy's stats say nothing about latency), used by balancer pools with
			// weightMode "ping" (see web/service/balancer_weight.go).
			if probedUp != nil && *probedUp {
				ms.RTTMs = &probedRTT
			}
			ps.Members = append(ps.Members, ms)
		}
		st.Pools = append(st.Pools, ps)
	}
	st.Diag = m.diag(sel)
	return st
}

func probeTCP(host string, port int) bool {
	up, _ := probeTCPTimed(host, port)
	return up
}

// probeTCPTimed is probeTCP plus the connect latency in milliseconds (0 when the probe failed).
func probeTCPTimed(host string, port int) (bool, int64) {
	start := time.Now()
	c, err := net.DialTimeout("tcp", net.JoinHostPort(host, fmt.Sprint(port)), 2*time.Second)
	if err != nil {
		return false, 0
	}
	rtt := time.Since(start).Milliseconds()
	_ = c.Close()
	return true, rtt
}

// describePools summarises a spec for the journal: "pool 1 tcp :443 -> 10.0.0.1:443(w2),10.0.0.2:443(w1)".
func describePools(s spec.Spec) string {
	var parts []string
	for _, p := range s.Pools {
		var mem []string
		for _, mm := range p.Members {
			b := ""
			if mm.Backup {
				b = ",backup"
			}
			mem = append(mem, fmt.Sprintf("%s:%d(w%d%s)", mm.Host, mm.Port, weightOrOne(mm.Weight), b))
		}
		parts = append(parts, fmt.Sprintf("[pool %d %s :%d %s -> %s]", p.ID, p.Proto, p.ListenPort, p.Algorithm, strings.Join(mem, ",")))
	}
	return strings.Join(parts, " ")
}

func weightOrOne(w int) int {
	if w <= 0 {
		return 1
	}
	return w
}

// warnKeepalive tells the operator about the one dead-peer case the config cannot cover: nginx probes the node side of a
// TCP session with the kernel's keepalive defaults (2 hours), so a node that vanishes silently keeps its sessions until
// the idle timeout. HAProxy tunes this per socket and is not affected.
func warnKeepalive(s spec.Spec) {
	if s.Engine != spec.EngineNginx {
		return
	}
	hasTCP := false
	for _, p := range s.Pools {
		hasTCP = hasTCP || p.Proto == spec.ProtoTCP
	}
	b, err := os.ReadFile("/proc/sys/net/ipv4/tcp_keepalive_time")
	if err != nil || !hasTCP {
		return
	}
	if n, _ := strconv.Atoi(strings.TrimSpace(string(b))); n > 600 {
		logConfig.Warningf("nginx TCP pools: kernel tcp_keepalive_time is %ds, so sessions to a node that disappears silently are held for hours; set net.ipv4.tcp_keepalive_time=120 on this server or use the HAProxy engine for TCP", n)
	}
}
