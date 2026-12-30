package engine

import (
	"io"
	"net"
	"testing"

	"github.com/konstpic/sharx-code/v2/balancer/spec"
)

func TestNewIPv6Listeners(t *testing.T) {
	for _, proto := range []string{spec.ProtoTCP, spec.ProtoUDP} {
		t.Run(proto, func(t *testing.T) {
			var port int
			var socket io.Closer
			if proto == spec.ProtoTCP {
				l, err := net.Listen("tcp6", "[::]:0")
				if err != nil {
					t.Skipf("IPv6 unavailable: %v", err)
				}
				port, socket = l.Addr().(*net.TCPAddr).Port, l
			} else {
				c, err := net.ListenPacket("udp6", "[::]:0")
				if err != nil {
					t.Skipf("IPv6 unavailable: %v", err)
				}
				port, socket = c.LocalAddr().(*net.UDPAddr).Port, c
			}
			m := &Manager{}
			s := spec.Spec{Pools: []spec.Pool{{ID: 1, Proto: proto, ListenPort: port}}}
			if err := m.checkNewIPv6Listeners(s); err != nil {
				t.Error("IPv4-only ports should never probe IPv6")
			}
			s.Pools[0].DualStack = true
			if err := m.checkNewIPv6Listeners(s); err == nil {
				t.Error("missed IPv6 port conflict")
			}
			if err := socket.Close(); err != nil {
				t.Fatal(err)
			}
			if err := m.checkNewIPv6Listeners(s); err != nil {
				t.Fatal(err)
			}
		})
	}
}

// A failed IPv6 activation must leave both the old process and the persisted
// restart configuration on the working IPv4-only listener.
func TestDualStackConflictPreservesIPv4OnRestart(t *testing.T) {
	l, err := net.Listen("tcp6", "[::]:0")
	if err != nil {
		t.Skipf("IPv6 unavailable: %v", err)
	}
	defer l.Close()
	fakeEngine(t, "HAPROXY_BIN", "-c", ":")
	m := &Manager{dir: t.TempDir()}
	defer m.Stop()
	before := auditPool(spec.EngineHAProxy, "127.0.0.1")
	before.Pools[0].ListenPort = l.Addr().(*net.TCPAddr).Port
	if err := m.Apply(t.Context(), before); err != nil {
		t.Fatal(err)
	}
	next := auditPool(spec.EngineHAProxy, "127.0.0.1")
	next.Pools[0].ListenPort, next.Pools[0].DualStack = before.Pools[0].ListenPort, true
	if err := m.Apply(t.Context(), next); err == nil {
		t.Fatal("accepted unavailable IPv6 port")
	}
	if st := m.Status(); !st.Running || st.Hash != before.Hash() || st.LastError == "" {
		t.Fatal("active configuration lost")
	}
	m.Stop()
	restarted := &Manager{dir: m.dir}
	defer restarted.Stop()
	if err := restarted.Restore(); err != nil || restarted.hash != before.Hash() {
		t.Fatalf("last working config not restored after reboot: %v", err)
	}
}
