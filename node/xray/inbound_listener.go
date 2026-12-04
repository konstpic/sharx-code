package xray

import (
	"bufio"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"net"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strconv"
	"strings"

	core "github.com/konstpic/sharx-code/v2/xray"
)

// InboundListenerStatus is local evidence only. No addresses, tags or other
// configuration values cross the node API.
type InboundListenerStatus struct {
	ConfigStatus        string `json:"configStatus"`
	SocketStatus        string `json:"socketStatus"`
	Transport           string `json:"transport,omitempty"`
	ConfiguredTCPMaxSeg *int   `json:"configuredTcpMaxSeg,omitempty"`
}

func (m *Manager) InboundListener(tag string) InboundListenerStatus {
	m.lock.Lock()
	defer m.lock.Unlock()
	unknown := InboundListenerStatus{ConfigStatus: "unknown", SocketStatus: "unknown"}
	pid := m.process.RunningPID()
	if pid == 0 || m.process.GetConfig() == nil {
		return unknown
	}
	cfg := m.process.GetConfig()
	state := inboundListenerStatus(cfg, tag, filepath.Join("/proc", strconv.Itoa(pid)))
	if runtime.GOOS == "linux" && state.ConfigStatus == "present" && state.Transport == "tcp" {
		state.ConfiguredTCPMaxSeg = runningListenerTCPMaxSeg(cfg, tag)
	}
	if m.process.RunningPID() != pid {
		return unknown
	}
	return state
}

func serviceListener(cfg *core.Config, tag string) bool {
	management := []string{"api", "metrics"}
	for _, raw := range [][]byte{cfg.API, cfg.Metrics} {
		var endpoint struct{ Tag string }
		if json.Unmarshal(raw, &endpoint) == nil && endpoint.Tag != "" {
			management = append(management, endpoint.Tag)
		}
	}
	if slices.Contains(management, tag) {
		return true
	}
	// A management endpoint can be configured with a custom inbound tag.
	var route struct {
		Rules []struct {
			InboundTag  []string
			OutboundTag string
		}
	}
	if len(cfg.RouterConfig) > 0 && json.Unmarshal(cfg.RouterConfig, &route) != nil {
		return true
	}
	for _, rule := range route.Rules {
		if slices.Contains(management, rule.OutboundTag) && slices.Contains(rule.InboundTag, tag) {
			return true
		}
	}
	return false
}

func inboundListenerStatus(cfg *core.Config, tag, procDir string) InboundListenerStatus {
	state := InboundListenerStatus{ConfigStatus: "absent", SocketStatus: "unknown"}
	if serviceListener(cfg, tag) {
		return state
	}
	var match *core.InboundConfig
	for i := range cfg.InboundConfigs {
		ib := &cfg.InboundConfigs[i]
		if ib.Tag != tag {
			continue
		}
		state.ConfigStatus = "present"
		if match != nil {
			return state
		}
		match = ib
	}
	if match == nil || match.Port <= 0 || match.Port > 65535 {
		return state
	}
	for i := range cfg.InboundConfigs {
		if &cfg.InboundConfigs[i] != match && cfg.InboundConfigs[i].Port == match.Port {
			return state
		}
	}
	if match.Protocol == "wireguard" {
		state.Transport = "udp"
	} else {
		switch match.Protocol {
		case "vless", "vmess", "trojan": // These protocols use their stream transport's listener.
		default:
			return state
		}
		var stream struct {
			Network   string
			Finalmask json.RawMessage
		}
		if len(match.StreamSettings) > 0 && json.Unmarshal(match.StreamSettings, &stream) != nil {
			return state
		}
		if len(stream.Finalmask) > 0 && string(stream.Finalmask) != "null" {
			return state
		}
		switch stream.Network {
		case "", "tcp", "raw", "ws", "httpupgrade", "grpc":
			state.Transport = "tcp"
		case "kcp", "mkcp", "quic":
			state.Transport = "udp"
		default:
			return state
		}
	}
	var address string
	if len(match.Listen) > 0 && json.Unmarshal(match.Listen, &address) != nil {
		return state
	}
	var ip net.IP
	if address != "" {
		ip = net.ParseIP(address)
		if ip == nil {
			return state
		}
	}
	state.SocketStatus = ownedListener(procDir, state.Transport, match.Port, ip)
	return state
}

// Read only the child's namespace socket tables. A matching port alone does
// not identify the process: also require the socket inode in the child's fd set.
// Large or inaccessible proc tables produce unknown instead of an unbounded scan.
func ownedListener(procDir, transport string, port int, ip net.IP) string {
	inodes := map[string]bool{}
	ambiguousWildcard := false
	for _, suffix := range []string{"", "6"} {
		path := filepath.Join(procDir, "net", transport+suffix)
		f, err := os.Open(path)
		if err != nil {
			return "unknown"
		}
		scanner := bufio.NewScanner(f)
		complete := true
		for n := 0; scanner.Scan(); n++ {
			if n == 0 {
				continue
			}
			if n > 4096 {
				complete = false
				break
			}
			fields := strings.Fields(scanner.Text())
			if len(fields) < 10 {
				complete = false
				break
			}
			if (transport == "tcp" && fields[3] != "0A") || (transport == "udp" && fields[3] != "07") {
				continue
			}
			addr, p, ok := strings.Cut(fields[1], ":")
			v, err := strconv.ParseUint(p, 16, 16)
			if !ok || err != nil || int(v) != port {
				continue
			}
			raw, err := hex.DecodeString(addr)
			if err != nil || len(raw) != net.IPv4len && len(raw) != net.IPv6len {
				complete = false
				break
			}
			for i := 0; i < len(raw); i += 4 {
				binary.BigEndian.PutUint32(raw[i:], binary.NativeEndian.Uint32(raw[i:]))
			}
			got := net.IP(raw)
			// A wildcard IPv6 listener may accept IPv4-mapped clients. proc
			// does not expose IPV6_V6ONLY, so a family mismatch is inconclusive.
			if ip != nil && ip.IsUnspecified() && got.IsUnspecified() && !ip.Equal(got) {
				ambiguousWildcard = true
			}
			if ip != nil && !ip.Equal(got) || ip == nil && !got.IsUnspecified() {
				continue
			}
			inodes["socket:["+fields[9]+"]"] = true
		}
		f.Close()
		if !complete || scanner.Err() != nil {
			return "unknown"
		}
	}
	if len(inodes) == 0 {
		if ambiguousWildcard {
			return "unknown"
		}
		return "not_observed"
	}
	fd, err := os.Open(filepath.Join(procDir, "fd"))
	if err != nil {
		return "unknown"
	}
	defer fd.Close()
	names, err := fd.Readdirnames(2049)
	if err != nil && !errors.Is(err, io.EOF) || len(names) > 2048 {
		return "unknown"
	}
	for _, name := range names {
		link, err := os.Readlink(filepath.Join(procDir, "fd", name))
		if err != nil {
			return "unknown"
		}
		if inodes[link] {
			return "observed"
		}
	}
	return "not_observed"
}
