package amneziawg

import (
	"bufio"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"io"
	"net"
	"os/exec"
	"strconv"
	"strings"
	"time"
)

// PeerStatus contains only measurements for one peer on one interface.
type PeerStatus struct {
	InterfaceMTU      int    `json:"interfaceMtu,omitempty"`
	InterfaceRevision string `json:"interfaceRevision,omitempty"`
	PeerFingerprint   string `json:"peerFingerprint,omitempty"`
	Status            string `json:"status"`
	Handshake         int64  `json:"handshake,omitempty"`
	RX                uint64 `json:"rx,omitempty"`
	TX                uint64 `json:"tx,omitempty"`
}

func ClientSelector(name string) string {
	h := sha256.Sum256([]byte(strings.ToLower(strings.TrimSpace(name))))
	return hex.EncodeToString(h[:])
}

func (m *Manager) PeerStatus(ctx context.Context, tag, selector string) PeerStatus {
	unknown := PeerStatus{Status: "unavailable"}
	if m == nil {
		return unknown
	}
	m.mu.Lock()
	st := m.running[tag]
	if st == nil || !st.configured {
		m.mu.Unlock()
		return PeerStatus{Status: "not_running"}
	}
	iface := st.iface
	key := ""
	for pk, email := range st.peerEmails {
		if ClientSelector(email) == selector {
			if key != "" {
				m.mu.Unlock()
				return unknown
			}
			key = pk
		}
	}
	m.mu.Unlock()
	if key == "" {
		return PeerStatus{Status: "unmapped"}
	}
	awg := findAwgBinary()
	if awg == "" || iface == "" {
		return unknown
	}
	ctx, cancel := context.WithTimeout(ctx, 2*time.Second)
	defer cancel()
	hs, ok := readPeerValues(ctx, awg, iface, "latest-handshakes", key, 1)
	if !ok || hs[0] > uint64(time.Now().Unix()) {
		return unknown
	}
	bytes, ok := readPeerValues(ctx, awg, iface, "transfer", key, 2)
	if !ok {
		return unknown
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.running[tag] != st || !st.configured || st.peerEmails[key] == "" || ClientSelector(st.peerEmails[key]) != selector {
		return unknown
	}
	result := PeerStatus{Status: "observed", Handshake: int64(hs[0]), RX: bytes[0], TX: bytes[1]}
	if link, err := net.InterfaceByName(iface); err == nil {
		result.InterfaceMTU = link.MTU
		result.InterfaceRevision = interfaceRevision(st, link.Index, key)
		result.PeerFingerprint = PeerFingerprint(key)
	}
	return result
}

// Streaming the two public columns avoids reading keys or endpoints from a full interface dump.
func readPeerValues(parent context.Context, awg, iface, field, key string, count int) ([]uint64, bool) {
	ctx, cancel := context.WithCancel(parent)
	defer cancel()
	cmd := exec.CommandContext(ctx, awg, "show", iface, field)
	out, err := cmd.StdoutPipe()
	if err != nil || cmd.Start() != nil {
		return nil, false
	}
	limit := &io.LimitedReader{R: out, N: 2 << 20}
	rows := bufio.NewScanner(limit)
	var values []uint64
	for rows.Scan() {
		parts := strings.Fields(rows.Text())
		if len(parts) == 0 || parts[0] != key {
			continue
		}
		if values != nil || len(parts) != count+1 {
			cancel()
			break
		}
		values = make([]uint64, count)
		for i, s := range parts[1:] {
			n, e := strconv.ParseUint(s, 10, 64)
			if e != nil {
				cancel()
				break
			}
			values[i] = n
		}
		if ctx.Err() != nil {
			break
		}
	}
	if rows.Err() != nil || limit.N == 0 {
		cancel()
	}
	err = cmd.Wait()
	return values, err == nil && ctx.Err() == nil && values != nil
}
