package mesh

import (
	"encoding/json"
	"errors"
	"fmt"
	"github.com/konstpic/sharx-code/v2/mesh/protocol"
	"net"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"time"
)

type Host struct {
	UUID    string `json:"uuid"`
	Address string `json:"address"`
	Port    int    `json:"port"`
	RawPort int    `json:"raw_port"`
	// InboundPort is the port of the inbound the host belongs to. A host
	// that does not set a port itself takes the port of its inbound, so the
	// port of the host follows the inbound and can change at any time.
	InboundPort int      `json:"inbound_port"`
	Customized  bool     `json:"customized"`
	Nodes       []string `json:"nodes"`
	Enabled     bool     `json:"enabled"`
	Eligible    bool     `json:"mesh_eligible"`
	InboundID   int      `json:"inbound_id,omitempty"`
	// UDP marks a host whose inbound is carried over UDP/QUIC datagrams; the
	// relay MTU warning depends on it.
	UDP bool `json:"udp,omitempty"`
	// SubscriptionSNI is the SNI override of the subscription link. Empty
	// means the link falls back to the host address.
	SubscriptionSNI string `json:"subscription_sni,omitempty"`
}
type HostPlan struct {
	UUID       string `json:"uuid"`
	Address    string `json:"address"`
	Port       int    `json:"port"`
	RawPort    int    `json:"raw_port"`
	Customized bool   `json:"customized"`
	NewAddress string `json:"new_address"`
	NewPort    int    `json:"new_port"`
	SNI        string `json:"sni,omitempty"`
	NewSNI     string `json:"new_sni,omitempty"`
	// ManageSNI makes the relay own subscription_sni for this host, even when
	// the relayed SNI equals the original one (fronted hosts with an explicit
	// SNI): the journal then guards the SNI against manual edits on restore.
	ManageSNI bool `json:"manage_sni,omitempty"`
}
type RelayOperation struct {
	Target bool       `json:"target"`
	Hosts  []HostPlan `json:"hosts"`
	Reason string     `json:"reason"`
}
type RelayState struct {
	On        bool            `json:"on"`
	Saved     []HostPlan      `json:"saved"`
	Operation *RelayOperation `json:"operation,omitempty"`
	Since     int64           `json:"since"`
	Reason    string          `json:"reason"`
	// Scope limits the relay to the hosts of these inbound IDs. Empty means
	// the legacy behaviour: every eligible placement host of the exit.
	Scope []int `json:"scope,omitempty"`
}

// PlanPorts calculates the relay port of a connection. Every port of the mesh
// has a stable number and an exit node publishes it as
// 55000 + 100 * slot + number.
type PlanPorts struct {
	Slot  int
	Ports map[string]int
}

// RelayPort returns the relay port of a connection that listens on the given
// port.
func (p PlanPorts) RelayPort(port int) (int, bool) {
	idx, ok := p.Ports[strconv.Itoa(port)]
	if !ok || idx < 0 || idx >= 100 {
		return 0, false
	}
	return 55000 + 100*p.Slot + idx, true
}

func PlanEnable(hosts []Host, d Enrolled, address string, ports map[string]int, saved []HostPlan, scope []int) ([]HostPlan, []HostPlan, error) {
	if d.Slot == nil {
		return nil, nil, errors.New("exit has no relay slot")
	}
	pp := PlanPorts{Slot: *d.Slot, Ports: ports}
	plans := []HostPlan{}
	originals := append([]HostPlan{}, saved...)
	known := map[string]bool{}
	for _, s := range saved {
		known[s.UUID] = true
	}
	scoped := map[int]bool{}
	for _, id := range scope {
		scoped[id] = true
	}
	for _, h := range hosts {
		if !h.Enabled || !h.Eligible || !contains(h.Nodes, d.Node) || h.Address == address {
			continue
		}
		if len(scope) > 0 && !scoped[h.InboundID] {
			continue
		}
		newPort, ok := pp.RelayPort(h.Port)
		if !ok {
			continue
		}
		if known[h.UUID] {
			return nil, nil, fmt.Errorf("host %s was changed outside the relay plan", h.UUID)
		}
		// The relay address is usually a bare IP: keep the original hostname in
		// the subscription SNI so the TLS front still answers with the right name.
		newSNI := h.SubscriptionSNI
		if newSNI == "" && net.ParseIP(h.Address) == nil {
			newSNI = h.Address
		}
		p := HostPlan{
			UUID:       h.UUID,
			Address:    h.Address,
			Port:       h.Port,
			RawPort:    h.RawPort,
			Customized: h.Customized,
			NewAddress: address,
			NewPort:    newPort,
			SNI:        h.SubscriptionSNI,
			NewSNI:     newSNI,
			ManageSNI:  newSNI != "",
		}
		plans = append(plans, p)
		originals = append(originals, p)
	}
	return plans, originals, nil
}

// HostPlanRefresh aligns a stored relay plan with the current state of the
// connections. A connection takes the port of its inbound, so the port can
// change at any time (the inbound is edited in the panel). A plan that still
// describes the old port does not match the host any more: the relay
// operation never finishes and the mesh reports a manual change. The
// refreshed plan keeps the address of the connection and recalculates the
// relay port from the current one.
func HostPlanRefresh(plans []HostPlan, hosts []Host, pp PlanPorts) []HostPlan {
	live := map[string]Host{}
	for _, h := range hosts {
		live[h.UUID] = h
	}
	out := append([]HostPlan{}, plans...)
	for i := range out {
		p := &out[i]
		h, ok := live[p.UUID]
		if !ok {
			continue
		}
		if p.RawPort != 0 {
			// the host sets the port itself, it cannot drift away
			continue
		}
		var connPort int
		switch h.Address {
		case p.Address:
			connPort = h.Port
		case p.NewAddress:
			connPort = h.InboundPort
		default:
			continue
		}
		if connPort <= 0 || connPort == p.Port {
			continue
		}
		newPort, known := pp.RelayPort(connPort)
		if !known {
			continue
		}
		p.Port = connPort
		p.NewPort = newPort
	}
	return out
}

// RelayDrift returns the hosts of a running relay that have to be published
// again: the connection changed its port while the relay was on and the host
// still points to the relay port of the old connection. Only a connection
// with a known relay port is reported, so the relay cannot run into a loop.
func RelayDrift(plans []HostPlan, hosts []Host, pp PlanPorts) []HostPlan {
	live := map[string]Host{}
	for _, h := range hosts {
		live[h.UUID] = h
	}
	out := []HostPlan{}
	for _, p := range plans {
		h, ok := live[p.UUID]
		if !ok || h.Address != p.NewAddress {
			continue
		}
		refreshed := HostPlanRefresh([]HostPlan{p}, hosts, pp)
		if len(refreshed) != 1 {
			continue
		}
		r := refreshed[0]
		if r.Port == p.Port || r.NewPort == p.NewPort || r.NewPort == h.Port {
			continue
		}
		out = append(out, r)
	}
	return out
}

// HostPatches computes the host patches of a relay operation. The address
// identifies a host: a connection that takes the port of its inbound may
// change it at any time, so the port is only a part of the identity when the
// host sets the port itself.
func HostPatches(plans []HostPlan, hosts []Host, on bool) ([]map[string]any, error) {
	live := map[string]Host{}
	for _, h := range hosts {
		live[h.UUID] = h
	}
	out := []map[string]any{}
	for _, p := range plans {
		h, ok := live[p.UUID]
		if !ok {
			continue
		}
		byPort := p.RawPort != 0
		original := h.Address == p.Address && (!byPort || h.Port == p.Port)
		relayed := h.Address == p.NewAddress && (!byPort || h.Port == p.NewPort)
		if !original && !relayed {
			return nil, fmt.Errorf("host %s изменён вручную; согласуйте адрес перед повтором", p.UUID)
		}
		// Legacy plans without SNI fields keep the old behaviour. A plan that
		// journaled an SNI owns it explicitly, even when old and new SNI match.
		manageSNI := p.ManageSNI || p.NewSNI != ""
		if manageSNI && h.SubscriptionSNI != p.SNI && h.SubscriptionSNI != p.NewSNI {
			return nil, fmt.Errorf("host %s: SNI изменён вручную; согласуйте SNI перед повтором", p.UUID)
		}
		if on {
			if relayed && h.Port == p.NewPort && (!manageSNI || h.SubscriptionSNI == p.NewSNI) {
				continue
			}
			patch := map[string]any{"uuid": p.UUID, "address": p.NewAddress, "port": p.NewPort, "expectedAddress": h.Address, "expectedPort": h.Port, "restore": false, "originalPort": p.RawPort, "originalCustomized": p.Customized}
			if manageSNI {
				patch["manageSni"] = true
				patch["sni"] = p.NewSNI
				patch["expectedSni"] = h.SubscriptionSNI
			}
			out = append(out, patch)
			continue
		}
		if original && (!manageSNI || h.SubscriptionSNI == p.SNI) {
			continue
		}
		patch := map[string]any{"uuid": p.UUID, "address": p.Address, "port": p.Port, "expectedAddress": h.Address, "expectedPort": h.Port, "restore": true, "originalPort": p.RawPort, "originalCustomized": p.Customized}
		if manageSNI {
			patch["manageSni"] = true
			patch["sni"] = p.SNI
			patch["expectedSni"] = h.SubscriptionSNI
		}
		out = append(out, patch)
	}
	return out, nil
}
func (c *Controller) saveRelays() error { return c.save("relays.json", c.relays) }

func validateInboundScope(inbounds []int) error {
	seen := map[int]bool{}
	for _, id := range inbounds {
		if id <= 0 {
			return errors.New("неверный id инбаунда для релея")
		}
		if seen[id] {
			return errors.New("повторяющийся id инбаунда для релея")
		}
		seen[id] = true
	}
	return nil
}

func normalizeScope(scope []int) []int {
	if len(scope) == 0 {
		return nil
	}
	out := append([]int{}, scope...)
	sort.Ints(out)
	return out
}

func sameScope(a, b []int) bool {
	na, nb := normalizeScope(a), normalizeScope(b)
	if len(na) != len(nb) {
		return false
	}
	for i := range na {
		if na[i] != nb[i] {
			return false
		}
	}
	return true
}

// setRelayScope changes which inbounds of the exit are relayed. An active
// relay is switched off first so the mode loop re-enables it with the new
// scope; scope survives direct/relay/auto mode changes.
func (c *Controller) setRelayScope(name string, scope []int) error {
	d, ok := c.enrolled[name]
	if !ok || d.Role != "exit" || d.Slot == nil {
		return errors.New("нужна установленная выходная нода")
	}
	s := c.relays[name]
	if s == nil {
		s = &RelayState{Saved: []HostPlan{}}
		c.relays[name] = s
	}
	if s.Operation != nil {
		if e := c.finishRelay(name, s); e != nil {
			return e
		}
	}
	if sameScope(s.Scope, scope) {
		return nil
	}
	if s.On {
		if e := c.setRelay(name, false, "scope changed"); e != nil {
			return e
		}
	}
	s.Scope = normalizeScope(scope)
	return c.saveRelays()
}
func (c *Controller) forwarding(extra string, on bool) ([]map[string]any, error) {
	rules := []map[string]any{}
	for n, s := range c.relays {
		active := s.On
		if s.Operation != nil && s.Operation.Target {
			active = true
		}
		if n == extra {
			active = on
		}
		if !active {
			continue
		}
		d, ok := c.enrolled[n]
		if !ok || !protocol.Name.MatchString(n) || d.Slot == nil || !protocol.Overlay(d.Overlay) {
			return nil, errors.New("invalid relay inventory")
		}
		// The global map reserves stable numbers, but an exit must expose only
		// inbound ports actually assigned to that node.
		id, _ := strconv.Atoi(n[1:])
		var assigned []int
		if e := c.rpc("ports", map[string]any{"ids": []int{id}}, &assigned); e != nil {
			return nil, e
		}
		// A scoped relay may only expose the ports of its own hosts, never
		// the other inbounds of the node that happen to be assigned too.
		allowed := map[int]bool{}
		if len(s.Scope) > 0 {
			for _, p := range s.Saved {
				if p.Port > 0 {
					allowed[p.Port] = true
				}
			}
			if s.Operation != nil {
				for _, p := range s.Operation.Hosts {
					if p.Port > 0 {
						allowed[p.Port] = true
					}
				}
			}
		}
		maps := [][]any{}
		for _, port := range assigned {
			if len(s.Scope) > 0 && !allowed[port] {
				continue
			}
			idx, known := c.ports[strconv.Itoa(port)]
			if !known || port < 1 || port > 65535 || idx < 0 || idx >= 100 || *d.Slot < 0 || *d.Slot >= 100 {
				return nil, errors.New("invalid stable port mapping")
			}
			// Both protocols are mapped on the same relay port: a scoped TCP
			// inbound sharing its port with an unrelated UDP service exposes
			// that UDP port too (documented limitation of the port-based map).
			for _, proto := range []string{"tcp", "udp"} {
				maps = append(maps, []any{proto, 55000 + 100**d.Slot + idx, port})
			}
		}
		rules = append(rules, map[string]any{"id": n, "target": d.Overlay, "maps": maps})
	}
	sort.Slice(rules, func(i, j int) bool { return rules[i]["id"].(string) < rules[j]["id"].(string) })
	return rules, nil
}
func (c *Controller) pushForwards(extra string, on bool) error {
	rules, e := c.forwarding(extra, on)
	if e != nil {
		return e
	}
	// Validate the full delivery before changing the first entry. Each entry
	// uses its own overlay as the source for precisely these exit mappings.
	var entries []string
	sources := map[string]bool{}
	for name, d := range c.enrolled {
		if d.Role != "entry" {
			continue
		}
		if !protocol.Name.MatchString(name) || !protocol.Overlay(d.Overlay) || sources[d.Overlay] {
			return errors.New("invalid relay entry identity")
		}
		sources[d.Overlay] = true
		for _, rule := range rules {
			if rule["target"] == d.Overlay {
				return errors.New("relay target is the entry itself")
			}
		}
		entries = append(entries, name)
	}
	sort.Strings(entries)
	for _, n := range entries {
		d := c.enrolled[n]
		perEntry := make([]map[string]any, 0, len(rules))
		for _, rule := range rules {
			perEntry = append(perEntry, map[string]any{"id": rule["id"], "target": rule["target"], "maps": rule["maps"], "source": d.Overlay})
		}
		b, e := json.Marshal(map[string]any{"rules": perEntry})
		if e != nil {
			return e
		}
		if d.Transport == "embedded" {
			if e = c.agentCall(n, "forward", json.RawMessage(b), nil); e != nil {
				return e
			}
			continue
		}
		if e = c.put(n, "/etc/systemd/system/sharx-mesh-fwd.service", []byte(sshForwardUnit), "600"); e != nil {
			return e
		}
		if _, e = c.remote(n, installSSHForwards, b, 45*time.Second); e != nil {
			return e
		}
	}
	if len(entries) == 0 {
		return errors.New("нужна хотя бы одна входная mesh-нода")
	}
	return nil
}

// Type=simple on the mesh agent reports started before its first round assigns
// the overlay to lo. Give the oneshot a bounded retry window during boot.
const sshForwardUnit = `[Unit]
Description=SharX mesh relay rules
After=network-online.target docker.service sharx-mesh-agent.service
StartLimitIntervalSec=180
StartLimitBurst=20
[Service]
Type=oneshot
ExecStart=/usr/local/lib/sharx-mesh/sharx-mesh-agent forward
RemainAfterExit=yes
Restart=on-failure
RestartSec=5s
[Install]
WantedBy=multi-user.target
`

// Accept the candidate on stdin. The original CLI reads only the installed
// path. Keep a copy across its activation and restore it on failure.
const installSSHForwards = `set -eu
umask 077
dir=/etc/sharx-meshfwd
mkdir -p "$dir"
cd "$dir"
exec 9>.apply-lock
flock -w 15 9
staged=$(mktemp -d .apply-XXXXXX)
rollback=false
finish() {
    rc=$?
    trap - EXIT HUP INT TERM
    if "$rollback"; then
        mv -f "$staged/previous" rules.json && systemctl restart sharx-mesh-fwd || rc=2
    fi
    rm -rf -- "$staged"
    exit "$rc"
}
trap finish EXIT
trap 'exit 1' HUP INT TERM
cat > "$staged/new"
if test -f rules.json; then
    cp -p rules.json "$staged/previous"
else
    echo '{"rules":[]}' > "$staged/previous"
fi
systemctl daemon-reload
systemctl enable sharx-mesh-fwd >/dev/null
rollback=true
mv -f "$staged/new" rules.json
systemctl restart sharx-mesh-fwd
rollback=false
`

// planPorts returns the port map of an exit node: the stable number of every
// port of the mesh and the slot of the node.
func (c *Controller) planPorts(name string) (PlanPorts, error) {
	d, ok := c.enrolled[name]
	if !ok || d.Slot == nil {
		return PlanPorts{}, errors.New("нужна установленная выходная нода")
	}
	return PlanPorts{Slot: *d.Slot, Ports: c.ports}, nil
}
func (c *Controller) finishRelay(name string, s *RelayState) error {
	op := s.Operation
	if op == nil {
		return nil
	}
	pp, e := c.planPorts(name)
	if e != nil {
		return e
	}
	if op.Target {
		if e := c.pushForwards(name, true); e != nil {
			return e
		}
	}
	var hosts []Host
	if e := c.rpc("hosts", nil, &hosts); e != nil {
		return e
	}
	// The plan describes the ports of the connections. A connection can change
	// its port while the operation waits, the plan has to follow it.
	plans := HostPlanRefresh(op.Hosts, hosts, pp)
	saved := HostPlanRefresh(s.Saved, hosts, pp)
	patches, e := HostPatches(plans, hosts, op.Target)
	if e != nil {
		return e
	}
	for _, p := range patches {
		if e = c.rpc("host-patch", p, nil); e != nil {
			return e
		}
	}
	// Re-read into a fresh slice: Host subscription_sni is omitempty, and
	// decoding over a reused slice would keep the stale SNI of a restored host.
	hosts = nil
	if e = c.rpc("hosts", nil, &hosts); e != nil {
		return e
	}
	plans = HostPlanRefresh(plans, hosts, pp)
	saved = HostPlanRefresh(saved, hosts, pp)
	patches, e = HostPatches(plans, hosts, op.Target)
	if e != nil {
		return e
	}
	if len(patches) > 0 {
		return errors.New("изменения хостов ещё не применены; журнал сохранён")
	}
	if !op.Target {
		if e = c.pushForwards(name, false); e != nil {
			return e
		}
	}
	old := *s
	s.Saved = saved
	s.On = op.Target
	s.Since = time.Now().Unix()
	s.Reason = op.Reason
	s.Operation = nil
	if !s.On {
		s.Saved = []HostPlan{}
	}
	if e = c.saveRelays(); e != nil {
		*s = old
		return e
	}
	c.event(name + ": переключение релея завершено")
	return nil
}
func (c *Controller) setRelay(name string, on bool, reason string) error {
	d, ok := c.enrolled[name]
	if !ok || d.Role != "exit" || d.Slot == nil {
		return errors.New("нужна установленная выходная нода")
	}
	s := c.relays[name]
	if s == nil {
		s = &RelayState{Saved: []HostPlan{}}
		c.relays[name] = s
	}
	if s.Operation != nil {
		if e := c.finishRelay(name, s); e != nil {
			return e
		}
	}
	if s.On == on {
		return nil
	}
	var plans, saved []HostPlan
	if on {
		if c.settings.RelayAddress == "" {
			return errors.New("задайте адрес входа для релеев")
		}
		var hosts []Host
		if e := c.rpc("hosts", nil, &hosts); e != nil {
			return e
		}
		var e error
		plans, saved, e = PlanEnable(hosts, d, c.settings.RelayAddress, c.ports, s.Saved, s.Scope)
		if e != nil {
			return e
		}
		if len(plans) == 0 {
			return errors.New("нет подходящих прямых placement-хостов")
		}
	} else {
		plans = append([]HostPlan{}, s.Saved...)
		saved = s.Saved
	}
	old := *s
	s.Saved = saved
	s.Operation = &RelayOperation{Target: on, Hosts: plans, Reason: reason}
	if e := c.saveRelays(); e != nil {
		*s = old
		return e
	}
	return c.finishRelay(name, s)
}
func (c *Controller) update(action string, raw json.RawMessage) error {
	if !c.storeHealthy() {
		return errors.New("для изменения mesh нужен здоровый кворум etcd")
	}
	old := c.flags
	next := old
	next.Modes = map[string]string{}
	for k, v := range old.Modes {
		next.Modes[k] = v
	}
	relayExit := ""
	var relayScope []int
	relayScopeSet := false
	switch action {
	case "flags":
		var q map[string]bool
		if e := json.Unmarshal(raw, &q); e != nil {
			return e
		}
		for k, v := range q {
			switch k {
			case "auto_relay":
				next.AutoRelay = v
			case "auto_balancer":
				next.AutoBalancer = v
			case "auto_ip_update":
				next.AutoIP = v
			default:
				return errors.New("invalid automation flag")
			}
		}
		if (next.AutoRelay || next.AutoBalancer) && (len(c.settings.Ports) == 0 || c.settings.SNI == "") {
			return errors.New("сначала настройте рабочие TLS-пробы")
		}
		if next.AutoRelay && c.settings.RelayAddress == "" {
			return errors.New("укажите адрес релея")
		}
		if next.AutoBalancer && c.settings.Balancer == "" {
			return errors.New("выберите конкретный пул балансировщика")
		}
	case "relay":
		var q struct {
			Exit     string `json:"exit"`
			Mode     string `json:"mode"`
			Inbounds []int  `json:"inbounds"`
		}
		if e := json.Unmarshal(raw, &q); e != nil {
			return e
		}
		d, known := c.enrolled[q.Exit]
		if !known || d.Role != "exit" || (q.Mode != "auto" && q.Mode != "relay" && q.Mode != "direct") {
			return errors.New("invalid exit or relay mode")
		}
		if q.Mode == "relay" && c.settings.RelayAddress == "" {
			return errors.New("укажите адрес релея")
		}
		if q.Inbounds != nil {
			if e := validateInboundScope(q.Inbounds); e != nil {
				return e
			}
			relayExit = q.Exit
			relayScope = q.Inbounds
			relayScopeSet = true
		}
		next.Modes[q.Exit] = q.Mode
	case "pin":
		var q struct {
			Node   string `json:"node"`
			Pinned bool   `json:"pinned"`
		}
		if e := json.Unmarshal(raw, &q); e != nil {
			return e
		}
		known := false
		for _, d := range c.enrolled {
			if d.Node == q.Node && d.Role == "exit" {
				known = true
			}
		}
		if !known {
			return errors.New("неизвестная выходная нода")
		}
		pins := []string{}
		for _, n := range old.Pinned {
			if n != q.Node {
				pins = append(pins, n)
			}
		}
		if q.Pinned {
			pins = append(pins, q.Node)
		}
		sort.Strings(pins)
		next.Pinned = pins
	}
	// Persist the scope before publishing the relay mode: a crash between the
	// two must never leave mode=relay with an empty legacy scope that would
	// relay every eligible host of the exit.
	if action == "relay" && relayScopeSet {
		if e := c.setRelayScope(relayExit, relayScope); e != nil {
			return e
		}
	}
	s, e := c.store()
	if e != nil {
		return e
	}
	defer s.Client.CloseIdleConnections()
	if e = s.Put(c.ctx, protocol.Prefix+"flags/main", next, 0); e != nil {
		return e
	}
	if e = c.save("flags.json", next); e != nil {
		return e
	}
	c.flags = next
	if action == "relay" {
		for n, m := range next.Modes {
			if m == "direct" || m == "relay" {
				if e = c.setRelay(n, m == "relay", "manual"); e != nil {
					return e
				}
			}
		}
	}
	return nil
}
func (c *Controller) remove(name string, j *Job) error {
	d, known := c.enrolled[name]
	if !known {
		return errors.New("неизвестная нода")
	}
	if err := c.checkRetirement(name); err != nil {
		return err
	}
	if c.operation != nil {
		return errors.New("завершите изменение состава etcd")
	}
	for _, m := range c.members {
		if m.Name == name {
			return errors.New("сначала выведите ноду из состава etcd")
		}
	}
	if d.Role == "entry" {
		for _, s := range c.relays {
			if s.On || s.Operation != nil {
				return errors.New("сначала отключите релейные режимы и восстановите хосты")
			}
		}
	}
	if s := c.relays[name]; s != nil && (s.On || s.Operation != nil) {
		if e := c.setRelay(name, false, "node removed"); e != nil {
			return e
		}
	}
	if len(c.members) > 0 {
		s, e := c.store()
		if e != nil {
			return e
		}
		defer s.Client.CloseIdleConnections()
		for _, suffix := range []string{"nodes", "inventory", "obs", "route", "relay", "ipmap"} {
			if e = s.Delete(c.ctx, protocol.Prefix+suffix+"/"+name); e != nil {
				return e
			}
		}
	}
	cmd := "systemctl disable --now sharx-mesh-agent >/dev/null 2>&1; for d in $(ip -o link show | grep -o 'sxm-n[0-9]*' | sort -u); do ip link del \"$d\"; done; ip addr del " + quote(d.Overlay+"/32") + " dev lo 2>/dev/null || true"
	var removeErr error
	if d.Transport == "embedded" {
		removeErr = c.agentCall(name, "remove", nil, nil)
	} else {
		_, removeErr = c.remote(name, cmd, nil, 45*time.Second)
	}
	if e := removeErr; e != nil {
		return e
	}
	delete(c.enrolled, name)
	delete(c.relays, name)
	delete(c.flags.Modes, name)
	if e := c.save("enrolled.json", c.enrolled); e != nil {
		return e
	}
	if e := c.saveRelays(); e != nil {
		return e
	}
	if e := c.save("flags.json", c.flags); e != nil {
		return e
	}
	if len(c.members) > 0 {
		if e := c.publishRegistry(); e != nil {
			return e
		}
	}
	return c.seedAgents(j)
}

// Recover relay journals before new decisions; never drop a partially restored host.
func (c *Controller) reconcileRelays() error {
	for n, s := range c.relays {
		if s.Operation != nil {
			if e := c.finishRelay(n, s); e != nil {
				return e
			}
		}
	}
	for n, d := range c.enrolled {
		if d.Role != "exit" {
			continue
		}
		mode := c.flags.Modes[n]
		if mode == "relay" || mode == "direct" {
			if e := c.setRelay(n, mode == "relay", "manual mode"); e != nil {
				return e
			}
		} else if c.flags.AutoRelay {
			h := c.health[n]
			if h == nil || h.Direct.Healthy == nil {
				continue
			}
			want := false
			if !*h.Direct.Healthy {
				if h.WG.Healthy == nil || !*h.WG.Healthy {
					continue
				}
				want = true
			}
			if e := c.setRelay(n, want, "automatic path health"); e != nil {
				return e
			}
		}
		s := c.relays[n]
		if s == nil || !s.On || s.Operation != nil {
			continue
		}
		var hosts []Host
		if e := c.rpc("hosts", nil, &hosts); e != nil {
			return e
		}
		plans, saved, e := PlanEnable(hosts, d, c.settings.RelayAddress, c.ports, s.Saved, s.Scope)
		if e != nil {
			return e
		}
		if len(plans) > 0 {
			old := *s
			s.Saved = saved
			s.Operation = &RelayOperation{Target: true, Hosts: plans, Reason: "new placement hosts"}
			if e = c.saveRelays(); e != nil {
				*s = old
				return e
			}
			if e = c.finishRelay(n, s); e != nil {
				return e
			}
			continue
		}
		if e = c.repairRelay(n, s, hosts); e != nil {
			return e
		}
	}
	return nil
}

// repairRelay republishes the hosts of a running relay that do not match the
// plan any more. A connection can change its port while the relay is on, the
// published host then points to the relay port of the old connection.
func (c *Controller) repairRelay(name string, s *RelayState, hosts []Host) error {
	pp, e := c.planPorts(name)
	if e != nil {
		return e
	}
	drifted := RelayDrift(s.Saved, hosts, pp)
	if len(drifted) == 0 {
		return nil
	}
	old := *s
	s.Operation = &RelayOperation{Target: true, Hosts: drifted, Reason: "порт подключения изменился"}
	if e = c.saveRelays(); e != nil {
		*s = old
		return e
	}
	return c.finishRelay(name, s)
}

// Pending journals live on the panel's persistent volume; never in the image.
func (c *Controller) bootstrapPending() bool {
	_, e := os.Stat(filepath.Join(c.dir, "bootstrap.json"))
	return !os.IsNotExist(e)
}
