package mesh

import (
	"context"
	"encoding/json"
	"fmt"
	"sort"
	"strconv"
	"strings"

	"github.com/konstpic/sharx-code/v2/mesh/protocol"
)

// mtu returns the controller's MTU settings; unset means the historical default.
func (s Settings) mtu() protocol.MTUSettings {
	return protocol.MTUSettings{MTU: protocol.ClampMTU(s.MTU), Auto: s.MTUAuto && s.MTU != 0}
}

// mtuSettingsPublished reports whether the etcd value already carries the
// configured MTU settings. Anything unreadable counts as stale, so the next
// cycle rewrites it.
func mtuSettingsPublished(raw json.RawMessage, want protocol.MTUSettings) bool {
	if len(raw) == 0 {
		return false
	}
	var have protocol.MTUSettings
	return json.Unmarshal(raw, &have) == nil && have == want
}

// publishMTUSettings mirrors the MTU settings into etcd, the live channel to
// the agents (config.json is only re-seeded on enroll/remove). The key is
// written only when the stored value differs, so an unchanged configuration
// writes nothing, and comparing against the stored value keeps a controller
// restart idempotent. current is the stored value, nil when the key is absent.
func (c *Controller) publishMTUSettings(ctx context.Context, s *protocol.Store, current json.RawMessage) error {
	want := c.settings.mtu()
	if mtuSettingsPublished(current, want) {
		return nil
	}
	if e := s.Put(ctx, protocol.SettingsKey, want, 0); e != nil {
		return e
	}
	// The very first start after the upgrade only announces the default.
	if len(current) > 0 || want != (protocol.MTUSettings{MTU: protocol.MTUDefault}) {
		if want.Auto {
			c.event(fmt.Sprintf("MTU WireGuard: авто (1280–%d по подложке)", protocol.MTUMax))
		} else {
			c.event("MTU WireGuard: " + strconv.Itoa(want.MTU))
		}
	}
	return nil
}

// syncMTUSettings is publishMTUSettings for a caller that has not read the
// stored value yet.
func (c *Controller) syncMTUSettings(ctx context.Context, s *protocol.Store) error {
	var current json.RawMessage
	found, e := s.Get(ctx, protocol.SettingsKey, &current)
	if e != nil {
		return e
	}
	if !found {
		current = nil
	}
	return c.publishMTUSettings(ctx, s, current)
}

// mtuSynced reports the outcome of mirroring the MTU settings into etcd. The
// cycle retries every round: the journal gets one line per distinct failure,
// not one per round, and a failure that returns after a quiet round is new.
func (c *Controller) mtuSynced(e error) {
	msg := ""
	if e != nil {
		msg = e.Error()
	}
	if msg == c.mtuSyncError {
		return
	}
	c.mtuSyncError = msg
	if e != nil {
		c.event("MTU mesh: " + msg)
	}
}

// mtuRange reduces a node's per-peer MTU map to its smallest and largest
// value, nil when it reports none.
func mtuRange(m map[string]int) (lo, hi any) {
	var low, high int
	for _, v := range m {
		if lo == nil || v < low {
			lo, low = v, v
		}
		if hi == nil || v > high {
			hi, high = v, v
		}
	}
	return lo, hi
}

func relayActive(s *RelayState) bool { return s != nil && (s.On || s.Operation != nil) }

// RelayPathMTU returns the smallest MTU of the outgoing WireGuard devices on
// the way from exit to every entry: exit -> entry, or exit -> transit -> entry
// following the exit's own routes. Large QUIC packets travel from the exit,
// so this bound decides whether they fit. A device that is not reported (an
// image without the MTU settings, a stale observation) counts as 1280 and is
// listed in unknown as "<node> -> <peer>". Without an entry there is no path: 0.
func RelayPathMTU(exit string, entries []string, routes map[string]map[string]string, obs map[string]protocol.Observation) (mtu int, unknown []string) {
	unknown = []string{}
	mtu = 0
	seen := map[string]bool{}
	consider := func(v int, ok bool, label string) {
		if !ok || !protocol.ValidMTU(v) {
			v = protocol.MTUDefault
			if !seen[label] {
				seen[label] = true
				unknown = append(unknown, label)
			}
		}
		if mtu == 0 || v < mtu {
			mtu = v
		}
	}
	for _, entry := range entries {
		if entry == exit {
			continue
		}
		next := routes[exit][entry]
		if next == "" || next == exit || next == entry {
			next = entry
		}
		v, ok := obs[exit].MTU[next]
		consider(v, ok, exit+" -> "+next)
		if next != entry {
			v, ok = obs[next].MTU[entry]
			consider(v, ok, next+" -> "+entry)
		}
	}
	return mtu, unknown
}

// relayPathMTU is RelayPathMTU for the mesh as currently observed.
func (c *Controller) relayPathMTU(exit string) (int, []string) {
	entries := []string{}
	for n, d := range c.enrolled {
		if d.Role == "entry" {
			entries = append(entries, n)
		}
	}
	sort.Strings(entries)
	return RelayPathMTU(exit, entries, c.routes, c.observations)
}

// relayInbounds lists the inbounds an active relay serves: its explicit
// scope, or for a legacy scope-less relay every enabled placement host of
// the exit that is eligible for the relay or already managed by it.
func relayInbounds(s *RelayState, node, address string, hosts []Host) []int {
	ids := map[int]bool{}
	if len(s.Scope) > 0 {
		for _, id := range s.Scope {
			ids[id] = true
		}
	} else {
		// After HostPatches the panel sees the relay address and mapped
		// port. Such hosts no longer pass PlanEnable's direct-host checks.
		// Match the saved plan so unrelated hosts at that address stay out.
		managed := make(map[string]string, len(s.Saved))
		for _, p := range s.Saved {
			managed[p.UUID] = p.NewAddress
		}
		for _, h := range hosts {
			if h.InboundID <= 0 || !h.Enabled || !contains(h.Nodes, node) {
				continue
			}
			target, saved := managed[h.UUID]
			direct := h.Eligible && (address == "" || h.Address != address)
			if direct || (saved && h.Address == target) {
				ids[h.InboundID] = true
			}
		}
	}
	out := make([]int, 0, len(ids))
	for id := range ids {
		out = append(out, id)
	}
	sort.Ints(out)
	return out
}

// relayCarriesUDP reports whether any inbound an active relay serves is
// carried over UDP/QUIC datagrams (Hysteria, Hysteria2, MASQUE, QUIC/KCP
// transports), i.e. whether its clients depend on datagrams fitting the path.
func relayCarriesUDP(s *RelayState, node, address string, hosts []Host) bool {
	ids := relayInbounds(s, node, address, hosts)
	if len(ids) == 0 {
		return false
	}
	udp := map[int]bool{}
	for _, h := range hosts {
		udp[h.InboundID] = udp[h.InboundID] || h.UDP
	}
	for _, id := range ids {
		if udp[id] {
			return true
		}
	}
	return false
}

// RelayMTUWarning explains a relay whose path cannot carry the first QUIC
// packet, when a relayed inbound is carried over UDP/QUIC. It is advisory
// and never blocks the relay.
func RelayMTUWarning(mtu int, udp bool) string {
	if !udp || mtu <= 0 || mtu >= protocol.QUICMinMTU {
		return ""
	}
	return fmt.Sprintf("WG MTU пути %d < %d — QUIC/UDP-релей (Hysteria2) для этого выхода с Xray ≤ 26.11.9 работать не будет; Xray ≥ 26.12.22 подключается, но с задержкой ≈200 мс на каждое соединение. Включите авто-MTU или MTU ≥ %d", mtu, protocol.QUICMinMTU, protocol.QUICMinMTU)
}

// loadRelayHosts refreshes the placement hosts that active relays serve: the
// source of the inbound transport for the MTU warning. It is advisory, a
// failed lookup only leaves the transport unknown until the next cycle.
func (c *Controller) loadRelayHosts() {
	c.relayHosts, c.relayHostsOK = nil, false
	active := false
	for _, s := range c.relays {
		if relayActive(s) {
			active = true
			break
		}
	}
	if !active {
		return
	}
	var hosts []Host
	if c.rpc("hosts", nil, &hosts) == nil {
		c.relayHosts, c.relayHostsOK = hosts, true
	}
}

// relayUDP reports whether an active relay serves an inbound carried over
// UDP/QUIC, and whether that is known at all: without the placement hosts it
// is unknown, which must never be read as "no UDP inbound".
func (c *Controller) relayUDP(s *RelayState, node string) (udp, known bool) {
	if !c.relayHostsOK {
		return false, false
	}
	return relayCarriesUDP(s, node, c.settings.RelayAddress, c.relayHosts), true
}

// staleMTUNodes names the agents behind the unreported "<node> -> <peer>"
// devices of a relay path that are not heard of at all: no observation
// younger than 60 s. A device of an agent that does report carries no MTU
// instead, which is a different cause and not listed here.
func (c *Controller) staleMTUNodes(unknown []string) []string {
	out := []string{}
	for _, label := range unknown {
		node, _, _ := strings.Cut(label, " -> ")
		if _, fresh := c.observations[node]; !fresh && !contains(out, node) {
			out = append(out, node)
		}
	}
	return out
}
