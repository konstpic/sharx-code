package amneziawg

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"net"
	"net/netip"
	"os/exec"
	"strings"
	"time"

	"github.com/konstpic/sharx-code/v2/node/amneziawg/probe"
)

const ProbeFileBytes = probe.FileBytes

const ProbeFileSHA256 = probe.FileSHA256

type ProbeAttempt struct {
	probe.Result
	Route  string     `json:"route,omitempty"`
	Before PeerStatus `json:"before"`
	After  PeerStatus `json:"after"`
}

var activeOrigin = make(chan struct{}, 1)

func (m *Manager) ProbePeer(ctx context.Context, tag, selector string) ProbeAttempt {
	out := ProbeAttempt{Result: probe.Result{Status: "unavailable"}}
	if m == nil {
		return out
	}
	select {
	case activeOrigin <- struct{}{}:
		defer func() { <-activeOrigin }()
	default:
		out.Status = "busy"
		return out
	}
	ctx, cancel := context.WithTimeout(ctx, 12*time.Second)
	defer cancel()
	m.mu.Lock()
	st := m.running[tag]
	if st == nil || !st.configured {
		m.mu.Unlock()
		return out
	}
	iface, key := st.iface, ""
	for k, v := range st.peerEmails {
		if ClientSelector(v) == selector {
			if key != "" {
				m.mu.Unlock()
				return out
			}
			key = k
		}
	}
	m.mu.Unlock()
	if iface == "" || key == "" {
		return out
	}
	awg := findAwgBinary()
	if awg == "" {
		return out
	}
	readAllowed := func() netip.Addr {
		cmd := exec.CommandContext(ctx, awg, "show", iface, "allowed-ips")
		// Only public prefix mappings are requested. Never request the interface dump.
		data, e := cmd.Output()
		if e != nil || len(data) > 2<<20 {
			return netip.Addr{}
		}
		return awgProbePeerAddress(string(data), key)
	}
	peer := readAllowed()
	if !peer.IsValid() {
		return out
	}
	device, e := net.InterfaceByName(iface)
	if e != nil {
		return out
	}
	addrs, e := device.Addrs()
	if e != nil {
		return out
	}
	var local netip.Addr
	for _, a := range addrs {
		p, e := netip.ParsePrefix(a.String())
		if e == nil && p.Contains(peer) && p.Addr() != peer {
			if local.IsValid() {
				return out
			}
			local = p.Addr()
		}
	}
	if !local.IsValid() {
		return out
	}
	out.Before = m.PeerStatus(ctx, tag, selector)
	if out.Before.Status != "observed" {
		return out
	}
	h := sha256.Sum256([]byte(tag + "\x00" + key + "\x00" + iface + "\x00" + local.String() + "\x00" + peer.String()))
	out.Route = hex.EncodeToString(h[:])
	out.Result = probe.Run(ctx, iface, local, peer)
	out.After = m.PeerStatus(ctx, tag, selector)
	m.mu.Lock()
	stable := m.running[tag] == st && st.configured && ClientSelector(st.peerEmails[key]) == selector
	m.mu.Unlock()
	if !stable || out.After.Status != "observed" || peer != readAllowed() || out.After.RX < out.Before.RX || out.After.TX < out.Before.TX {
		out.Status = "changed"
		out.Route = ""
	}
	if out.Status == "verified" && (out.After.RX <= out.Before.RX || out.After.TX-out.Before.TX < uint64(out.FileBytes)) {
		out.Status = "counters_unverified"
	}
	return out
}
func awgProbePeerAddress(data, key string) netip.Addr {
	var selected netip.Addr
	for _, line := range strings.Split(data, "\n") {
		fields := strings.Fields(line)
		if len(fields) < 2 || fields[0] != key {
			continue
		}
		if len(fields) != 2 || selected.IsValid() {
			return netip.Addr{}
		}
		p, e := netip.ParsePrefix(fields[1])
		if e != nil || p.Bits() != p.Addr().BitLen() || !p.Addr().IsGlobalUnicast() {
			return netip.Addr{}
		}
		selected = p.Addr()
	}
	return selected
}
