package engine

import (
	"context"
	"net"
	"time"

	"github.com/konstpic/sharx-code/v2/balancer/spec"
	"github.com/konstpic/sharx-code/v2/logger"
)

// resolveForNginx replaces backend host names with IPs: nginx refuses to load a config whose upstream name does not
// resolve, which would take the whole balancer down because of one bad node. Unresolvable members are dropped
// (and a pool without members is skipped) instead.
func resolveForNginx(s spec.Spec) spec.Spec {
	out := spec.Spec{Engine: s.Engine}
	for _, p := range s.Pools {
		np := p
		np.Members = nil
		for _, m := range p.Members {
			ip := resolveHost(m.Host)
			if ip == "" {
				logger.Warningf("balancer: cannot resolve backend %q of pool %d, skipping it", m.Host, p.ID)
				continue
			}
			m.Host = ip
			np.Members = append(np.Members, m)
		}
		if len(np.Members) > 0 {
			out.Pools = append(out.Pools, np)
		}
	}
	return out
}

func resolveHost(h string) string {
	if net.ParseIP(h) != nil {
		return h
	}
	done := make(chan []string, 1)
	go func() {
		addrs, _ := net.LookupHost(h)
		done <- addrs
	}()
	select {
	case addrs := <-done:
		for _, a := range addrs {
			if ip := net.ParseIP(a); ip != nil && ip.To4() != nil {
				return a
			}
		}
		if len(addrs) > 0 {
			return addrs[0]
		}
	case <-time.After(5 * time.Second):
	}
	return ""
}

// nginx uses literal IPs. Re-resolve hostnames locally instead of relying
// on a mismatched panel hash to trigger an Apply.
func (m *Manager) watchDNS() {
	for {
		time.Sleep(30 * time.Second)
		m.refreshDNS(resolveForNginx)
	}
}

func (m *Manager) refreshDNS(resolve func(spec.Spec) spec.Spec) {
	m.mu.Lock()
	s, want := m.desired, m.want
	m.mu.Unlock()
	if !want || s.Engine != spec.EngineNginx {
		return
	}
	for _, p := range s.Pools {
		for _, member := range p.Members {
			if net.ParseIP(member.Host) == nil {
				_ = m.applyResolved(context.Background(), s, resolve(s), true)
				return
			}
		}
	}
}
