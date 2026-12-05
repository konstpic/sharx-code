package amneziawg

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"net"
	"os/exec"
	"strconv"
	"time"

	"github.com/konstpic/sharx-code/v2/node/nodecache"
)

var errMTUChanged = errors.New("AWG interface or peer changed")
var errInterfaceMTU = errors.New("AWG interface MTU could not be applied or verified")

type MTUChange struct {
	InboundID int    `json:"inboundId"`
	Tag       string `json:"tag"`
	Peer      string `json:"peer"`
	Revision  string `json:"revision"`
	From      int    `json:"from"`
	To        int    `json:"to"`
}

func validLinkMTU(n int) bool { return n >= 68 && n <= 65535 }
func PeerFingerprint(key string) string {
	h := sha256.Sum256([]byte(key))
	return hex.EncodeToString(h[:])
}
func interfaceRevision(st *procState, index int, key string) string {
	if st.cmd == nil || st.cmd.Process == nil {
		return ""
	}
	h := sha256.Sum256([]byte(fmt.Sprintf("%d\x00%d\x00%s\x00%s\x00%s", st.cmd.Process.Pid, index, st.iface, st.hash, key)))
	return hex.EncodeToString(h[:])
}

func setLinkMTU(ctx context.Context, iface string, mtu int) error {
	if !validLinkMTU(mtu) {
		return errInterfaceMTU
	}
	ctx, cancel := context.WithTimeout(ctx, 2*time.Second)
	defer cancel()
	if err := exec.CommandContext(ctx, "ip", "link", "set", "dev", iface, "mtu", strconv.Itoa(mtu)).Run(); err != nil {
		return errInterfaceMTU
	}
	return nil
}
func reconcileInterfaceMTU(iface string, mtu int) error {
	if mtu == 0 {
		return nil
	} // old payloads did not specify a link MTU
	link, e := net.InterfaceByName(iface)
	if e != nil {
		return errInterfaceMTU
	}
	if link.MTU == mtu {
		return nil
	}
	if e := setLinkMTU(context.Background(), iface, mtu); e != nil {
		return e
	}
	observed, e := net.InterfaceByName(iface)
	if e != nil || observed.Index != link.Index || observed.MTU != mtu {
		return errInterfaceMTU
	}
	return nil
}

func (m *Manager) ChangeMTU(ctx context.Context, c MTUChange) error {
	return m.changeMTU(ctx, c, net.InterfaceByName, setLinkMTU)
}

func (m *Manager) changeMTU(ctx context.Context, c MTUChange, lookup func(string) (*net.Interface, error), set func(context.Context, string, int) error) error {
	if m == nil || c.InboundID <= 0 || len(c.Peer) != 64 || len(c.Revision) != 64 || c.From == c.To || c.From < 1280 || c.To < 1280 || !validLinkMTU(c.From) || !validLinkMTU(c.To) {
		return errMTUChanged
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	st := m.running[c.Tag]
	if st == nil || !st.configured || st.done == nil {
		return errMTUChanged
	}
	select {
	case <-st.done:
		return errMTUChanged
	default:
	}
	key := ""
	for pk, name := range st.peerEmails {
		if ClientSelector(name) == c.Peer {
			if key != "" {
				return errMTUChanged
			}
			key = pk
		}
	}
	link, e := lookup(st.iface)
	if key == "" || e != nil || link.MTU != c.From || interfaceRevision(st, link.Index, key) != c.Revision {
		return errMTUChanged
	}
	replay, ok := m.ReplaySnapshotForRestart()
	idx := -1
	for i, p := range replay {
		if p.Tag == c.Tag {
			if idx != -1 || p.InboundId != c.InboundID || p.MTU != 0 && p.MTU != c.From && p.MTU != c.To {
				return errMTUChanged
			}
			idx = i
		}
	}
	if !ok || idx < 0 {
		return errMTUChanged
	}
	if err := set(ctx, st.iface, c.To); err != nil {
		return err
	}
	observed, e := lookup(st.iface)
	if e != nil || observed.Index != link.Index || observed.MTU != c.To {
		return errInterfaceMTU
	}
	replay[idx].MTU = c.To
	if path := m.getCachePath(); path != "" {
		if err := nodecache.Save(path, replay); err != nil {
			_ = set(context.WithoutCancel(ctx), st.iface, c.From)
			return errInterfaceMTU
		}
	}
	m.replayMu.Lock()
	m.replay = replay
	m.replayMu.Unlock()
	return nil
}
