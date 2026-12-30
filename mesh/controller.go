package mesh

import (
	"context"
	"crypto/rand"
	"crypto/x509"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"github.com/konstpic/sharx-code/v2/mesh/agent"
	"github.com/konstpic/sharx-code/v2/mesh/protocol"
	"golang.org/x/crypto/ssh"
	"net"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"
)

// ProbeTarget describes a single TLS probe from an entry node to an exit node.
// Node is optional: when set the target applies only to that exit. This lets
// one entry probe different client-facing ports with the SNI each inbound
// actually serves, instead of using a single global SNI for every port.
type ProbeTarget struct {
	Node string `json:"node,omitempty"`
	Port int    `json:"port"`
	SNI  string `json:"sni"`
}

type Settings struct {
	Enabled      bool          `json:"enabled"`
	RelayAddress string        `json:"relay_address"`
	Ports        []int         `json:"probe_ports"`
	SNI          string        `json:"sni"`
	Probes       []ProbeTarget `json:"probes,omitempty"`
	Balancer     string        `json:"balancer_uuid"`
	Interval     int           `json:"interval"`
	// MTU is the WireGuard MTU of the mesh links (1280..1420, unset = 1280);
	// with MTUAuto every link derives its own value from its underlay.
	MTU     int  `json:"mtu"`
	MTUAuto bool `json:"mtu_auto"`
}
type Member struct {
	Name      string `json:"name"`
	Host      string `json:"host"`
	Overlay   string `json:"overlay"`
	ClientURL string `json:"client_url"`
	PeerURL   string `json:"peer_url"`
}
type Job struct {
	ID     string `json:"id"`
	Title  string `json:"title"`
	Status string `json:"status"`
	Error  string `json:"error,omitempty"`
	Steps  []Step `json:"steps"`
	T0     int64  `json:"t0"`
}
type Step struct {
	TS   int64  `json:"ts"`
	T    string `json:"t"`
	Text string `json:"text"`
}
type Event struct {
	Level string `json:"level"`
	TS    int64  `json:"ts"`
	ID    string `json:"id"`
	T     string `json:"t"`
	Msg   string `json:"msg"`
}
type Flags struct {
	AutoRelay    bool              `json:"auto_relay"`
	AutoBalancer bool              `json:"auto_balancer"`
	AutoIP       bool              `json:"auto_ip_update"`
	Modes        map[string]string `json:"relay_modes"`
	Pinned       []string          `json:"pin_disabled"`
}
type Health struct {
	Healthy   *bool
	good, bad int
}

func (h *Health) observe(ok bool) {
	if ok {
		h.good++
		h.bad = 0
	} else {
		h.bad++
		h.good = 0
	}
	if (ok && h.good >= 3) || (!ok && h.bad >= 3) {
		v := ok
		h.Healthy = &v
	}
}

type ExitHealth struct {
	Direct Health
	WG     Health
}
type Controller struct {
	dir          string
	ctx          context.Context
	cancel       context.CancelFunc
	bridge       Bridge
	signer       ssh.Signer
	ca           *x509.Certificate
	caKey        any
	caPEM        []byte
	settings     Settings
	enrolled     map[string]Enrolled
	members      []Member
	flags        Flags
	ports        map[string]int
	relays       map[string]*RelayState
	operation    *MembershipOperation
	retiring     map[string]retirement
	observations map[string]protocol.Observation
	routes       map[string]map[string]string
	// relayHosts are the placement hosts of active relays: the inbound
	// transport behind the relay MTU warning. relayHostsOK stays false until
	// a lookup succeeds, so a failed one means "unknown", never "no UDP".
	relayHosts   []Host
	relayHostsOK bool
	// mtuSyncError is the failure to mirror the MTU settings into etcd that
	// the journal already carries; an unchanged one is not repeated.
	mtuSyncError  string
	matrix        map[string]map[string]map[string]agent.PathResult
	targets       map[string]map[string]map[string]agent.PathResult
	health        map[string]*ExitHealth
	ipSeen        map[string]string
	ipCount       map[string]int
	ipTS          map[string]int64
	quorum        map[string]any
	events        []Event
	routeChanges  []RouteChange
	routePending  bool
	balancerError string
	cycles        int
	lastCycle     int64
	op            sync.Mutex
	jobsMu        sync.Mutex
	jobs          []*Job
	busy          atomic.Bool
	view          atomic.Value
	life          sync.Mutex
	wg            sync.WaitGroup
	wake          chan struct{}
}

// ProbeTargetResult is the live result of one configured check.
type ProbeTargetResult struct {
	Node   string            `json:"node"`
	Port   int               `json:"port"`
	SNI    string            `json:"sni"`
	Direct *agent.PathResult `json:"direct,omitempty"`
	WG     *agent.PathResult `json:"wg,omitempty"`
}

// targetView lists the result of every configured check per exit node.
func (c *Controller) targetView() []ProbeTargetResult {
	out := []ProbeTargetResult{}
	exits := make([]string, 0, len(c.targets))
	for exit := range c.targets {
		exits = append(exits, exit)
	}
	sort.Strings(exits)
	for _, exit := range exits {
		m := c.targets[exit]
		keys := make([]string, 0, len(m))
		for k := range m {
			keys = append(keys, k)
		}
		sort.Strings(keys)
		for _, key := range keys {
			parts := strings.SplitN(key, "|", 3)
			if len(parts) != 3 {
				continue
			}
			port, e := strconv.Atoi(parts[1])
			if e != nil {
				continue
			}
			r := ProbeTargetResult{Node: parts[0], Port: port, SNI: parts[2]}
			if v, ok := m[key]["direct"]; ok {
				cp := v
				r.Direct = &cp
			}
			if v, ok := m[key]["wg"]; ok {
				cp := v
				r.WG = &cp
			}
			out = append(out, r)
		}
	}
	return out
}

func NewController(ctx context.Context, dir string, bridge Bridge) (*Controller, error) {
	ctx, cancel := context.WithCancel(ctx)
	c := &Controller{dir: dir, ctx: ctx, cancel: cancel, bridge: bridge, enrolled: map[string]Enrolled{}, ports: map[string]int{}, relays: map[string]*RelayState{}, observations: map[string]protocol.Observation{}, routes: map[string]map[string]string{}, matrix: map[string]map[string]map[string]agent.PathResult{}, targets: map[string]map[string]map[string]agent.PathResult{}, health: map[string]*ExitHealth{}, ipSeen: map[string]string{}, ipCount: map[string]int{}, ipTS: map[string]int64{}, wake: make(chan struct{}, 1)}
	fail := func(e error) (*Controller, error) { cancel(); return nil, e }
	if e := readJSON(filepath.Join(dir, "settings.json"), &c.settings); e != nil {
		return fail(e)
	}
	c.settings.MTU = protocol.ClampMTU(c.settings.MTU)
	if e := os.MkdirAll(dir, 0700); e != nil {
		return fail(e)
	}
	for _, v := range []struct {
		path   string
		target any
	}{{"enrolled.json", &c.enrolled}, {"ports.json", &c.ports}, {"flags.json", &c.flags}, {"relays.json", &c.relays}, {"events.json", &c.events}, {"membership.json", &c.operation}, {retirementsFile, &c.retiring}} {
		if e := loadOptional(filepath.Join(dir, v.path), v.target); e != nil {
			return fail(fmt.Errorf("cannot read mesh state %s", v.path))
		}
	}
	// Observability data must not prevent the controller from starting.
	c.loadRouteChanges()
	var seeds struct {
		Members []Member `json:"members"`
	}
	if e := loadOptional(filepath.Join(dir, "etcd-seeds.json"), &seeds); e != nil {
		return fail(e)
	}
	c.members = seeds.Members
	if c.flags.Modes == nil {
		c.flags.Modes = map[string]string{}
	}
	if e := c.identity(); e != nil {
		return fail(e)
	}
	if len(c.enrolled) > 0 {
		if e := protocol.Validate(c.seed()); e != nil {
			return fail(e)
		}
	}
	for _, m := range c.members {
		d, ok := c.enrolled[m.Name]
		if !ok || d.Overlay != m.Overlay || m.ClientURL != "https://"+d.Overlay+":2399" || m.PeerURL != "https://"+d.Overlay+":2391" {
			return fail(errors.New("invalid saved etcd membership"))
		}
	}
	c.publish()
	c.wg.Add(1)
	go c.loop()
	return c, nil
}
func (c *Controller) Stop() { c.life.Lock(); c.cancel(); c.life.Unlock(); c.wg.Wait() }
func (c *Controller) loop() {
	defer c.wg.Done()
	for {
		if c.ctx.Err() != nil {
			return
		}
		if !c.busy.Load() {
			c.op.Lock()
			if !c.busy.Load() {
				c.cycle()
			}
			c.publish()
			c.op.Unlock()
		}
		interval := c.settings.Interval
		if interval < 15 {
			interval = 15
		}
		select {
		case <-c.ctx.Done():
			return
		case <-c.wake:
		case <-time.After(time.Duration(interval) * time.Second):
		}
	}
}
func (c *Controller) Wake() {
	select {
	case c.wake <- struct{}{}:
	default:
	}
}
func (c *Controller) rpc(action string, body any, out any) error {
	return c.rpcCtx(c.ctx, action, body, out)
}
func (c *Controller) rpcCtx(ctx context.Context, action string, body any, out any) error {
	if c.bridge == nil {
		return errors.New("panel bridge unavailable")
	}
	b, e := json.Marshal(body)
	if e != nil {
		return e
	}
	obj, e := c.bridge(ctx, action, b)
	if e != nil {
		return e
	}
	b, e = json.Marshal(obj)
	if e != nil {
		return e
	}
	if out == nil {
		return nil
	}
	return json.Unmarshal(b, out)
}
func (c *Controller) save(name string, v any) error { return AtomicJSON(filepath.Join(c.dir, name), v) }
func (c *Controller) seed() map[string]protocol.Node {
	out := map[string]protocol.Node{}
	for n, d := range c.enrolled {
		out[n] = protocol.Node{Underlay: d.Host, Overlay: d.Overlay, Pubkey: d.Pubkey}
	}
	return out
}
func (c *Controller) event(msg string) { c.eventLevel(msg, "info") }
func (c *Controller) eventLevel(msg, level string) {
	now := time.Now()
	c.events = append([]Event{{Level: level, TS: now.UnixMilli(), ID: randomID(), T: now.Format(time.DateTime), Msg: msg}}, c.events...)
	if len(c.events) > 50 {
		c.events = c.events[:50]
	}
	_ = c.save("events.json", c.events)
}
func randomID() string { b := make([]byte, 12); rand.Read(b); return hex.EncodeToString(b) }
func (c *Controller) step(j *Job, msg string) {
	if j == nil {
		return
	}
	c.jobsMu.Lock()
	j.Steps = append(j.Steps, Step{TS: time.Now().UnixMilli(), T: time.Now().Format("15:04:05"), Text: msg})
	c.jobsMu.Unlock()
}
func (c *Controller) startJob(title string, fn func(*Job) error) (any, error) {
	c.life.Lock()
	defer c.life.Unlock()
	if c.ctx.Err() != nil {
		return nil, errors.New("controller stopping")
	}
	if !c.busy.CompareAndSwap(false, true) {
		return nil, errors.New("дождитесь завершения текущей операции mesh")
	}
	j := &Job{ID: randomID(), Title: title, Status: "running", Steps: []Step{}, T0: time.Now().Unix()}
	c.jobsMu.Lock()
	c.jobs = append([]*Job{j}, c.jobs...)
	if len(c.jobs) > 5 {
		c.jobs = c.jobs[:5]
	}
	c.jobsMu.Unlock()
	c.wg.Add(1)
	go func() {
		defer c.wg.Done()
		c.op.Lock()
		defer c.op.Unlock()
		e := fn(j)
		c.jobsMu.Lock()
		if e != nil {
			j.Status = "failed"
			j.Error = e.Error()
		} else {
			j.Status = "done"
		}
		c.jobsMu.Unlock()
		if e != nil {
			c.eventLevel(title+": "+e.Error(), "error")
		} else {
			c.event(title + ": завершено")
		}
		c.publish()
		c.busy.Store(false)
		c.Wake()
	}()
	return map[string]string{"job": j.ID}, nil
}
func (c *Controller) publish() {
	quorum := c.quorum
	if quorum == nil {
		quorum = map[string]any{"healthy": 0, "size": len(c.members), "members": []any{}}
	}
	top := []any{}
	inventory := map[string]any{}
	relay := map[string]any{}
	relayMTU := map[string]any{}
	modes := map[string]string{}
	exits := map[string]any{}
	obs := protocol.Graph{}
	routes := map[string]map[string]string{}
	for n, d := range c.enrolled {
		var age, mtuMin, mtuMax, mtuError any
		// mtuReported separates an agent that predates the MTU settings (false)
		// from one that has not been heard of at all (null). An agent without
		// a single peer reports an empty map, which still counts as reported.
		var mtuReported any
		if o, ok := c.observations[n]; ok {
			age = time.Now().Unix() - o.TS
			obs[n] = o.Links
			// Only the range leaves the controller: the status is polled every
			// few seconds, and a per-peer map of every node would dominate it.
			mtuMin, mtuMax = mtuRange(o.MTU)
			mtuError, mtuReported = o.MTUErrors, o.MTU != nil
		}
		routes[n] = c.routes[n]
		inventory[n] = map[string]any{"host": d.Host, "overlay": d.Overlay, "role": d.Role, "rw_node": d.Node, "transport": d.Transport}
		isMember := false
		for _, m := range c.members {
			if m.Name == n {
				isMember = true
			}
		}
		leader, _ := quorum["leader"].(string)
		relayOn := false
		if state := c.relays[n]; state != nil {
			relayOn = state.On
		}
		top = append(top, map[string]any{"name": n, "role": d.Role, "underlay": d.Host, "overlay": d.Overlay, "agent_age": age, "etcd": isMember, "leader": leader == n, "relay": relayOn, "mtu_min": mtuMin, "mtu_max": mtuMax, "mtu_reported": mtuReported, "mtu_error": mtuError})
		if d.Role == "exit" {
			mode := c.flags.Modes[n]
			if mode == "" {
				mode = "auto"
			}
			modes[n] = mode
			if h := c.health[n]; h != nil {
				exits[n] = map[string]any{"direct_healthy": h.Direct.Healthy, "wg_healthy": h.WG.Healthy}
			}
		}
	}
	for n, s := range c.relays {
		// Publish only panel host IDs, never the saved addresses or SNI.
		hostIDs := make([]int, 0, len(s.Saved))
		for _, plan := range s.Saved {
			if raw, ok := strings.CutPrefix(plan.UUID, "host-"); ok {
				if id, err := strconv.Atoi(raw); err == nil && id > 0 {
					hostIDs = append(hostIDs, id)
				}
			}
		}
		view := map[string]any{"hostIds": hostIDs, "on": s.On, "pending": s.Operation != nil, "hosts": len(s.Saved), "reason": s.Reason, "since": s.Since, "scope": s.Scope}
		relay[n] = view
		// MTU of the path towards every entry, with a warning when it cannot
		// carry the first QUIC packet of a relayed UDP/QUIC inbound.
		if relayActive(s) {
			mtu, unknown := c.relayPathMTU(n)
			udp, udpKnown := c.relayUDP(s, c.enrolled[n].Node)
			low := mtu > 0 && mtu < protocol.QUICMinMTU
			view["mtu"], view["mtu_known"], view["mtu_low"], view["mtu_quic"] = mtu, len(unknown) == 0, low, low && udp
			// Inbounds that could not be looked up do not hide the warning:
			// it is advisory, and a false alarm costs less than a missed one.
			if w := RelayMTUWarning(mtu, udp || !udpKnown); w != "" {
				view["mtu_warning"] = w
			}
			// Who is behind an assumed 1280: an agent that is not heard of
			// at all (stale data) is named; the others report, but no MTU.
			if stale := c.staleMTUNodes(unknown); len(stale) > 0 {
				view["mtu_stale"] = stale
			}
			path := map[string]any{"mtu": mtu, "known": len(unknown) == 0, "unknown": unknown, "low": low, "udp": nil}
			if udpKnown {
				path["udp"] = udp
			}
			relayMTU[n] = path
		}
	}
	_, bootstrapErr := os.Stat(filepath.Join(c.dir, "bootstrap.json"))
	sort.Slice(top, func(i, j int) bool {
		return top[i].(map[string]any)["name"].(string) < top[j].(map[string]any)["name"].(string)
	})
	view := map[string]any{"snapshot_at": time.Now().Unix(), "settings": c.settings, "implementation": "go", "enrolled": inventory, "inventory": inventory, "quorum": quorum, "etcd_mtls": true, "topology": map[string]any{"nodes": top}, "overlay": map[string]any{"nodes": c.seed(), "obs": obs, "route": routes, "etcd_up": c.storeHealthy()}, "relay_modes": modes, "relays": relay, "relay_mtu": relayMTU, "auto_relay": c.flags.AutoRelay, "auto_balancer": c.flags.AutoBalancer, "auto_ip_update": c.flags.AutoIP, "pinned_disabled": c.flags.Pinned, "exits": exits, "events": c.events, "cycles": c.cycles, "last_cycle": c.lastCycle, "probe_matrix": c.matrix, "probe_targets": c.targetView(), "balancer_error": c.balancerError, "bootstrap_pending": bootstrapErr == nil, "etcd_operation": c.operation}
	view["route_changes"] = c.routeChanges
	b, _ := json.Marshal(view)
	c.view.Store(b)
}
func (c *Controller) status() any {
	out := map[string]any{}
	if b := c.view.Load(); b != nil {
		json.Unmarshal(b.([]byte), &out)
	}
	out["busy"] = c.busy.Load()
	c.jobsMu.Lock()
	b, _ := json.Marshal(c.jobs)
	c.jobsMu.Unlock()
	var jobs []any
	json.Unmarshal(b, &jobs)
	if jobs == nil {
		jobs = []any{}
	}
	out["jobs"] = jobs
	return out
}
func (c *Controller) Action(ctx context.Context, action string, raw json.RawMessage) (any, error) {
	if ctx.Err() != nil {
		return nil, ctx.Err()
	}
	if action == "status" {
		return c.status(), nil
	}
	if action == "probe" {
		c.Wake()
		return map[string]bool{"ok": true}, nil
	}
	if !json.Valid(raw) {
		return nil, errors.New("invalid mesh request")
	}
	switch action {
	case "enroll":
		var q EnrollRequest
		if e := json.Unmarshal(raw, &q); e != nil {
			return nil, e
		}
		return c.startJob("Установка mesh", func(j *Job) error { return c.enroll(q, j) })
	case "bootstrap":
		var q struct {
			Names []string `json:"names"`
		}
		if e := json.Unmarshal(raw, &q); e != nil {
			return nil, e
		}
		return c.startJob("Первичная установка etcd с mTLS", func(j *Job) error { return c.bootstrap(q.Names, j) })
	case "etcd":
		var q struct {
			Name   string `json:"name"`
			Member bool   `json:"member"`
		}
		if e := json.Unmarshal(raw, &q); e != nil {
			return nil, e
		}
		return c.startJob("Изменение состава etcd", func(j *Job) error { return c.changeMember(q.Name, q.Member, j) })
	case "remove":
		var q struct {
			Name string `json:"name"`
		}
		if e := json.Unmarshal(raw, &q); e != nil {
			return nil, e
		}
		return c.startJob("Отключение mesh", func(j *Job) error { return c.remove(q.Name, j) })
	case "flags", "pin", "relay":
		return c.startJob("Настройки mesh", func(j *Job) error { return c.update(action, raw) })
	}
	return nil, errors.New("неизвестная операция mesh")
}

type EnrollRequest struct {
	Transport   string `json:"transport"`
	Kind        string `json:"kind"`
	NodeID      int    `json:"nodeId"`
	Role        string `json:"role"`
	User        string `json:"user"`
	SSHPort     int    `json:"sshPort"`
	Fingerprint string `json:"fingerprint"`
	KeyType     string `json:"keyType"`
	Password    string `json:"password"`
	PrivateKey  string `json:"privateKey"`
	Passphrase  string `json:"passphrase"`
}

func (c *Controller) enroll(q EnrollRequest, j *Job) error {
	if q.Transport != "ssh" {
		return c.enrollEmbedded(q, j)
	}
	if q.NodeID < 1 || q.NodeID > 9999999 || (q.Role != "entry" && q.Role != "exit") {
		return errors.New("invalid node ID or role")
	}
	if c.operation != nil {
		return errors.New("завершите изменение состава etcd")
	}
	if q.User == "" {
		q.User = "root"
	}
	if q.SSHPort == 0 {
		q.SSHPort = 22
	}
	if !regexp.MustCompile(`^[a-z_][a-z0-9_-]{0,31}$`).MatchString(q.User) || q.SSHPort < 1 || q.SSHPort > 65535 || !regexp.MustCompile(`^SHA256:[A-Za-z0-9+/]{43}$`).MatchString(q.Fingerprint) {
		return errors.New("проверьте SSH user, port и подтверждённый отпечаток")
	}
	switch q.KeyType {
	case ssh.KeyAlgoED25519, ssh.KeyAlgoECDSA256, ssh.KeyAlgoECDSA384, ssh.KeyAlgoECDSA521, ssh.KeyAlgoRSA:
	default:
		return errors.New("подтвердите тип SSH host key")
	}
	var rows []struct {
		UUID    string `json:"uuid"`
		Address string `json:"address"`
		Enabled bool   `json:"enabled"`
	}
	if e := c.rpc("nodes", nil, &rows); e != nil {
		return e
	}
	var host string
	for _, r := range rows {
		if r.UUID == fmt.Sprintf("node-%d", q.NodeID) && r.Enabled {
			host = r.Address
		}
	}
	ip := net.ParseIP(host)
	if ip == nil || ip.To4() == nil || ip.IsLoopback() || ip.IsUnspecified() || ip.IsMulticast() {
		return errors.New("для установки нужен IPv4 включённой ноды")
	}
	name := "n" + strconv.Itoa(q.NodeID)
	if err := c.checkRetirement(name); err != nil {
		return err
	}
	d := Enrolled{Host: host, User: q.User, Sudo: q.User != "root", Role: q.Role, Node: fmt.Sprintf("node-%d", q.NodeID), Fingerprint: q.Fingerprint, SSHPort: q.SSHPort, KeyType: q.KeyType}
	if old, ok := c.enrolled[name]; ok {
		if old.Host != host || old.Role != q.Role {
			return errors.New("сначала безопасно выведите ноду с изменённой ролью/адресом")
		}
		d.Overlay = old.Overlay
		d.Slot = old.Slot
	}
	var auth ssh.AuthMethod
	if q.PrivateKey != "" {
		var k ssh.Signer
		var e error
		if q.Passphrase != "" {
			k, e = ssh.ParsePrivateKeyWithPassphrase([]byte(q.PrivateKey), []byte(q.Passphrase))
		} else {
			k, e = ssh.ParsePrivateKey([]byte(q.PrivateKey))
		}
		if e != nil {
			return errors.New("не удалось прочитать одноразовый SSH-ключ")
		}
		auth = ssh.PublicKeys(k)
	} else if q.Password != "" {
		auth = ssh.Password(q.Password)
	} else {
		return errors.New("нужны одноразовые SSH credentials")
	}
	cl, e := sshDial(c.ctx, d, auth)
	q.Password = ""
	q.PrivateKey = ""
	q.Passphrase = ""
	auth = nil
	if e != nil {
		return e
	}
	pub := strings.TrimSpace(string(ssh.MarshalAuthorizedKey(c.signer.PublicKey()))) + " sharx-mesh@panel"
	ctx, cancel := context.WithTimeout(c.ctx, 30*time.Second)
	_, e = runSSH(ctx, cl, Enrolled{}, "umask 077; mkdir -p ~/.ssh; touch ~/.ssh/authorized_keys; grep -qxF "+quote(pub)+" ~/.ssh/authorized_keys || printf '%s\\n' "+quote(pub)+" >> ~/.ssh/authorized_keys", nil)
	cancel()
	cl.Close()
	if e != nil {
		return e
	}
	c.step(j, "SSH host key проверен, ключ контроллера установлен")
	if d.Overlay == "" {
		used := map[string]bool{}
		for _, v := range c.enrolled {
			used[v.Overlay] = true
		}
		for i := 1; i <= 200; i++ {
			ip := "10.203.0." + strconv.Itoa(i)
			if !used[ip] {
				d.Overlay = ip
				break
			}
		}
	}
	if d.Overlay == "" {
		return errors.New("нет свободных overlay адресов")
	}
	if d.Role == "exit" && d.Slot == nil {
		used := map[int]bool{}
		for _, v := range c.enrolled {
			if v.Slot != nil {
				used[*v.Slot] = true
			}
		}
		for i := 0; i < 100; i++ {
			if !used[i] {
				v := i
				d.Slot = &v
				break
			}
		}
		if d.Slot == nil {
			return errors.New("нет свободных слотов релея")
		}
	}
	// Save the enrollment before installation so interrupted SSH jobs can be retried.
	// A public key must be obtained before publishing this record to any agent.
	cl, e = c.connect(d)
	if e != nil {
		return e
	}
	ctx, cancel = context.WithTimeout(c.ctx, 10*time.Minute)
	out, e := runSSH(ctx, cl, d, "command -v systemctl >/dev/null && command -v ip >/dev/null && (command -v wg >/dev/null && command -v iptables >/dev/null || (DEBIAN_FRONTEND=noninteractive apt-get update -qq && DEBIAN_FRONTEND=noninteractive apt-get install -y -qq wireguard-tools iptables >/dev/null)); install -d -m 700 /etc/wireguard /etc/sharx-mesh; test -s /etc/wireguard/sharx-mesh.key || (umask 077; wg genkey > /etc/wireguard/sharx-mesh.key); wg pubkey < /etc/wireguard/sharx-mesh.key", nil)
	cancel()
	cl.Close()
	if e != nil {
		return e
	}
	key := strings.TrimSpace(string(out))
	kb, e := base64.StdEncoding.DecodeString(key)
	if e != nil || len(kb) != 32 {
		return errors.New("invalid WireGuard public key")
	}
	d.Pubkey = key
	c.enrolled[name] = d
	if e = c.save("enrolled.json", c.enrolled); e != nil {
		return e
	}
	if e = c.configurePorts(); e != nil {
		return e
	}
	if e = c.seedAgents(j); e != nil {
		return e
	}
	if len(c.members) > 0 {
		return c.publishRegistry()
	}
	return nil
}
func (c *Controller) installAgent(name string) error {
	d := c.enrolled[name]
	if d.Transport == "embedded" {
		return c.configureEmbedded(name)
	}
	out, e := c.remote(name, "uname -m", nil, 20*time.Second)
	if e != nil {
		return e
	}
	arch := ""
	switch strings.TrimSpace(string(out)) {
	case "x86_64":
		arch = "amd64"
	case "aarch64", "arm64":
		arch = "arm64"
	default:
		return errors.New("agent supports Linux amd64/arm64")
	}
	base := os.Getenv("XUI_MESH_AGENT_DIR")
	if base == "" {
		base = "/opt/sharx-mesh"
	}
	binary, e := os.ReadFile(filepath.Join(base, "linux-"+arch))
	if e != nil {
		return errors.New("native Go agent binary missing from panel image")
	}
	if e = c.put(name, "/usr/local/lib/sharx-mesh/sharx-mesh-agent", binary, "700"); e != nil {
		return e
	}
	seed, _ := json.Marshal(c.seed())
	if e = c.put(name, "/etc/sharx-mesh/nodes.json", seed, "600"); e != nil {
		return e
	}
	cert, key, e := c.issue("sharx-mesh-agent-"+name, nil, false)
	if e != nil {
		return e
	}
	for _, file := range []struct {
		name string
		data []byte
	}{{"ca.crt", c.caPEM}, {"client.crt", cert}, {"client.key", key}} {
		if e = c.put(name, "/etc/sharx-mesh/tls/"+file.name, file.data, "600"); e != nil {
			return e
		}
	}
	eps := []string{}
	for _, m := range c.members {
		eps = append(eps, m.ClientURL)
	}
	cfg := agent.Config{Name: name, Overlay: d.Overlay, KeyFile: "/etc/wireguard/sharx-mesh.key", NodesFile: "/etc/sharx-mesh/nodes.json", Etcd: eps, MTU: c.settings.MTU, MTUAuto: c.settings.MTUAuto, TLS: agent.TLSFiles{CA: "/etc/sharx-mesh/tls/ca.crt", Cert: "/etc/sharx-mesh/tls/client.crt", Key: "/etc/sharx-mesh/tls/client.key"}}
	b, _ := json.Marshal(cfg)
	if e = c.put(name, "/etc/sharx-mesh/config.json", b, "600"); e != nil {
		return e
	}
	unit := "[Unit]\nDescription=SharX native Go mesh agent\nAfter=network-online.target\nWants=network-online.target\n[Service]\nExecStart=/usr/local/lib/sharx-mesh/sharx-mesh-agent run /etc/sharx-mesh/config.json\nRestart=always\nRestartSec=5\nUMask=0077\n[Install]\nWantedBy=multi-user.target\n"
	if e = c.put(name, "/etc/systemd/system/sharx-mesh-agent.service", []byte(unit), "600"); e != nil {
		return e
	}
	_, e = c.remote(name, "systemctl daemon-reload && systemctl enable sharx-mesh-agent >/dev/null && systemctl restart sharx-mesh-agent && systemctl is-active --quiet sharx-mesh-agent", nil, 45*time.Second)
	return e
}
func (c *Controller) seedAgents(j *Job) error {
	return c.seedAgentsMode(j, false)
}

// seedAgentsAll configures every reachable participant and reports failures
// together, so one unreachable node does not stop the rest of the mesh.
func (c *Controller) seedAgentsAll(j *Job) error {
	return c.seedAgentsMode(j, true)
}

func (c *Controller) seedAgentsMode(j *Job, keepGoing bool) error {
	names := []string{}
	for n := range c.enrolled {
		names = append(names, n)
	}
	sort.Strings(names)
	var errs []error
	for _, n := range names {
		if e := c.installAgent(n); e != nil {
			if !keepGoing {
				return fmt.Errorf("agent %s: %w", n, e)
			}
			errs = append(errs, fmt.Errorf("agent %s: %w", n, e))
			continue
		}
		if j != nil {
			if c.enrolled[n].Transport == "embedded" {
				c.step(j, "Встроенный mesh "+n+" настроен через API; ключ сохранён в томе участника")
			} else {
				c.step(j, "Go-агент "+n+" установлен; WireGuard private key сохранён в томе участника")
			}
		}
	}
	return errors.Join(errs...)
}
func (c *Controller) configurePorts() error {
	ids := []int{}
	for n := range c.enrolled {
		if strings.HasPrefix(n, "b") {
			continue
		}
		id, _ := strconv.Atoi(n[1:])
		ids = append(ids, id)
	}
	var ports []int
	if e := c.rpc("ports", map[string]any{"ids": ids}, &ports); e != nil {
		return e
	}
	next := map[string]int{}
	for p, v := range c.ports {
		next[p] = v
	}
	for _, p := range ports {
		if p < 1 || p > 65535 {
			return errors.New("invalid inbound port")
		}
		key := strconv.Itoa(p)
		if _, ok := next[key]; !ok {
			if len(next) >= 100 {
				return errors.New("максимум 100 различных портов mesh")
			}
			next[key] = len(next)
		}
	}
	if e := c.save("ports.json", next); e != nil {
		return e
	}
	c.ports = next
	return nil
}
func (c *Controller) publishRegistry() error {
	s, e := c.store()
	if e != nil {
		return e
	}
	defer s.Client.CloseIdleConnections()
	for n, d := range c.enrolled {
		if e = s.Put(c.ctx, protocol.Prefix+"nodes/"+n, c.seed()[n], 0); e != nil {
			return e
		}
		if e = s.Put(c.ctx, protocol.Prefix+"inventory/"+n, d, 0); e != nil {
			return e
		}
	}
	if e = s.Put(c.ctx, protocol.Prefix+"registry", c.seed(), 0); e != nil {
		return e
	}
	// The agents learn the etcd member list from this key. A bootstrap only
	// caches the list locally and membership changes are rare, so without
	// this write a lost key never comes back.
	if e = s.Put(c.ctx, protocol.Prefix+"control/etcd", map[string]any{"members": c.members}, 0); e != nil {
		return e
	}
	// The MTU settings are a mirror: enroll, relay and membership flows must
	// not fail because it could not be written. It comes last, so the keys
	// above never depend on it.
	c.mtuSynced(c.syncMTUSettings(c.ctx, s))
	return nil
}
func (c *Controller) storeHealthy() bool {
	if c.quorum == nil {
		return false
	}
	n, _ := c.quorum["healthy"].(int)
	size := len(c.members)
	return size > 0 && n >= size/2+1
}
