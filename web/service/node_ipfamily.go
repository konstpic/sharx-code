package service

import (
	"context"
	"encoding/json"
	"net"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/konstpic/sharx-code/v2/database"
	"github.com/konstpic/sharx-code/v2/database/model"
	"github.com/konstpic/sharx-code/v2/util/netinfo"
)

// NodeIPFamilyResult is the reachability probe result of one address family.
type NodeIPFamilyResult struct {
	Port    int    `json:"port,omitempty"`
	Host    string `json:"host,omitempty"`    // host name or literal from the node address
	Address string `json:"address,omitempty"` // IP that was actually dialed
	OK      bool   `json:"ok"`
	Ms      int64  `json:"ms,omitempty"`
	Error   string `json:"error,omitempty"`
}

// NodeIPCheck is the stored IPv4/IPv6 reachability result of a node API address
// (nodes.ip_check, shown in the panel next to the node).
type NodeIPCheck struct {
	At   int64               `json:"at"`
	Port int                 `json:"port"` // primary port for older clients; each result has its own port
	IPv4 *NodeIPFamilyResult `json:"ipv4,omitempty"`
	IPv6 *NodeIPFamilyResult `json:"ipv6,omitempty"`
}

// addressHostPort extracts the host and TCP port from an API URL or host:port.
// A bare host (no port) gets the scheme default: 443 for https, 80 otherwise.
func addressHostPort(raw string) (string, int) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return "", 0
	}
	if !strings.Contains(raw, "://") {
		raw = "http://" + raw
	}
	u, err := url.Parse(raw)
	if err != nil {
		return "", 0
	}
	host := u.Hostname()
	if host == "" {
		return "", 0
	}
	if p := u.Port(); p != "" {
		// An explicit port must be valid: an out-of-range explicit port means "invalid
		// endpoint" (port 0), never the scheme default, which could probe another listener.
		n, err := strconv.Atoi(p)
		if err != nil || n <= 0 || n > 65535 {
			return host, 0
		}
		return host, n
	}
	if u.Scheme == "https" {
		return host, 443
	}
	return host, 80
}

func ipMatchesFamily(ip net.IP, family string) bool {
	if ip == nil {
		return false
	}
	if family == model.IPVersionIPv4 {
		return ip.To4() != nil
	}
	return ip.To4() == nil
}

// probeHostFamily resolves host for one family (A for ipv4, AAAA for ipv6) and
// TCP-connects to port. An IP literal is accepted only when it belongs to the
// family, so an IPv4-only node address reports "not ipv4"/"not ipv6" instead of
// silently dialing the other stack.
func probeHostFamily(ctx context.Context, host string, port int, family string) *NodeIPFamilyResult {
	res := &NodeIPFamilyResult{Host: host, Port: port}
	host = strings.Trim(host, "[]")
	if host == "" {
		res.Error = "empty host"
		return res
	}
	if port <= 0 || port > 65535 {
		res.Error = "invalid port"
		return res
	}
	var ips []net.IP
	if ip := net.ParseIP(host); ip != nil {
		if !ipMatchesFamily(ip, family) {
			res.Error = "address is not " + family
			return res
		}
		ips = []net.IP{ip}
	} else {
		network := "ip4"
		if family == model.IPVersionIPv6 {
			network = "ip6"
		}
		rctx, cancel := context.WithTimeout(ctx, 3*time.Second)
		found, err := net.DefaultResolver.LookupIP(rctx, network, host)
		cancel()
		if err != nil {
			res.Error = err.Error()
			return res
		}
		if len(found) == 0 {
			res.Error = "no " + family + " address"
			return res
		}
		ips = found
	}
	var lastErr error
	for _, ip := range ips {
		addr := ip.String()
		res.Address = addr
		start := time.Now()
		dctx, cancel := context.WithTimeout(ctx, 3*time.Second)
		conn, err := (&net.Dialer{}).DialContext(dctx, "tcp", net.JoinHostPort(addr, strconv.Itoa(port)))
		cancel()
		if err == nil {
			_ = conn.Close()
			res.OK = true
			res.Ms = time.Since(start).Milliseconds()
			res.Error = ""
			return res
		}
		lastErr = err
	}
	if lastErr != nil {
		res.Error = lastErr.Error()
	}
	return res
}

// probeTarget is one API endpoint candidate: a host and its own port.
type probeTarget struct {
	host string
	port int
}

// nodeAPIURL applies the node's own URL rules (UseTLS, pairing mode) to raw, so a
// legacy node with Address="http://node.example" and use_tls=true is probed as
// https://node.example:443, exactly like real panel requests (nodeRequestBaseURL).
func nodeAPIURL(n *model.Node, raw string) string {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return ""
	}
	c := *n
	c.Address = raw
	c.AddressIPv6 = ""
	c.IPVersion = model.IPVersionAuto
	return nodeRequestBaseURL(&c)
}

// probeTargets converts configured URLs into host:port pairs, each URL keeping
// its own port, and drops empty/invalid ones.
func probeTargets(urls ...string) []probeTarget {
	out := make([]probeTarget, 0, len(urls))
	seen := map[string]struct{}{}
	for _, raw := range urls {
		host, port := addressHostPort(raw)
		if host == "" || port <= 0 || port > 65535 {
			continue
		}
		key := net.JoinHostPort(host, strconv.Itoa(port))
		if _, dup := seen[key]; dup {
			continue
		}
		seen[key] = struct{}{}
		out = append(out, probeTarget{host: host, port: port})
	}
	return out
}

func reversedProbeTargets(in []probeTarget) []probeTarget {
	out := make([]probeTarget, len(in))
	for i := range in {
		out[len(in)-1-i] = in[i]
	}
	return out
}

// probeFamilyTargets tries every candidate (each on its own host and port) and
// returns the first success, otherwise the last meaningful failure.
func probeFamilyTargets(ctx context.Context, targets []probeTarget, family string) *NodeIPFamilyResult {
	var last *NodeIPFamilyResult
	for _, t := range targets {
		res := probeHostFamily(ctx, t.host, t.port, family)
		if res.OK {
			return res
		}
		if last == nil || (last.Error == "empty host" && res.Error != "empty host") {
			last = res
		}
	}
	if last == nil {
		return &NodeIPFamilyResult{Error: "no host configured"}
	}
	return last
}

// Probe both families under the same wall-clock limit. Multiple unreachable
// A records must not consume the time needed to check a healthy AAAA record.
func probeIPFamilies(ctx context.Context, targets []probeTarget, probe func(context.Context, []probeTarget, string) *NodeIPFamilyResult) *NodeIPCheck {
	port := 8080
	if len(targets) > 0 {
		port = targets[0].port
	}
	ctx, cancel := context.WithTimeout(ctx, 12*time.Second)
	defer cancel()
	check := &NodeIPCheck{At: time.Now().Unix(), Port: port}
	ipv4 := make(chan *NodeIPFamilyResult, 1)
	go func() { ipv4 <- probe(ctx, targets, model.IPVersionIPv4) }()
	check.IPv6 = probe(ctx, reversedProbeTargets(targets), model.IPVersionIPv6)
	check.IPv4 = <-ipv4
	return check
}

// CheckNodeIP probes the node API address over IPv4 and IPv6 (A/AAAA of the host
// or the stored literals), TCP-connecting to each configured URL's API port, and
// stores the result in nodes.ip_check. The IPv4 probe tries the primary Address
// first and then the AddressIPv6 URL (it may still carry an A record); IPv6 tries
// AddressIPv6 first. Each URL is probed on its own port.
func (s *NodeService) CheckNodeIP(node *model.Node) (*NodeIPCheck, error) {
	if node == nil {
		return nil, &NodeIPCheckError{"node is nil"}
	}
	targets := probeTargets(nodeAPIURL(node, node.Address), nodeAPIURL(node, node.AddressIPv6))
	check := probeIPFamilies(context.Background(), targets, probeFamilyTargets)

	raw, _ := json.Marshal(check)
	if db := database.GetDB(); db != nil && node.Id > 0 {
		// A save while the TCP probes were running invalidates this result.
		tx := db.Model(&model.Node{}).
			Where("id = ? AND address = ? AND address_ipv6 = ? AND use_tls = ? AND auth_mode = ?",
				node.Id, node.Address, node.AddressIPv6, node.UseTLS, node.AuthMode).
			Update("ip_check", string(raw))
		if tx.Error != nil {
			return nil, tx.Error
		}
		if tx.RowsAffected == 0 {
			return nil, &NodeIPCheckError{"node target changed during IP check, reload and retry"}
		}
	}
	node.IPCheck = string(raw)
	return check, nil
}

// NodeIPCheckError is returned for invalid check requests.
type NodeIPCheckError struct{ msg string }

func (e *NodeIPCheckError) Error() string { return e.msg }

// SetNodeInterfacesFromStatus stores the "interfaces" block the node worker
// reports in GET /api/v1/status ({"ipv4":[...],"ipv6":[...]}). Rows are written
// only when the reported set changed. Workers that predate the field send
// nothing and the stored values stay untouched.
func (s *NodeService) SetNodeInterfacesFromStatus(nodeId int, st map[string]interface{}) {
	if nodeId <= 0 || st == nil {
		return
	}
	raw, ok := st["interfaces"]
	if !ok || raw == nil {
		return
	}
	b, err := json.Marshal(raw)
	if err != nil {
		return
	}
	var ifc netinfo.Interfaces
	if err := json.Unmarshal(b, &ifc); err != nil {
		return
	}
	if ifc.IPv4 == nil {
		ifc.IPv4 = []string{}
	}
	if ifc.IPv6 == nil {
		ifc.IPv6 = []string{}
	}
	v4, _ := json.Marshal(ifc.IPv4)
	v6, _ := json.Marshal(ifc.IPv6)
	db := database.GetDB()
	if db == nil {
		return
	}
	_ = db.Model(&model.Node{}).
		Where("id = ? AND (iface_ipv4 <> ? OR iface_ipv6 <> ?)", nodeId, string(v4), string(v6)).
		Updates(map[string]any{"iface_ipv4": string(v4), "iface_ipv6": string(v6)}).Error
}

// CheckBalancerIP probes the balancer agent API address over IPv4 and IPv6 and
// stores the result in balancers.ip_check. It mirrors CheckNodeIP for the
// balancer agent (ApiAddress / ApiAddressIPv6).
func (s *BalancerService) CheckBalancerIP(b *model.Balancer) (*NodeIPCheck, error) {
	if b == nil {
		return nil, &NodeIPCheckError{"balancer is nil"}
	}
	api := strings.TrimSpace(b.ApiAddress)
	if api == "" {
		api = "http://" + strings.TrimSpace(b.Address) + ":8080"
	}
	v6 := balancerIPv6URL(api, b.ApiAddressIPv6)
	targets := probeTargets(api, v6)
	check := probeIPFamilies(context.Background(), targets, probeFamilyTargets)

	raw, _ := json.Marshal(check)
	if db := database.GetDB(); db != nil && b.Id > 0 {
		q := db.Model(&model.Balancer{}).
			Where("id = ? AND api_address = ? AND api_address_ipv6 = ?", b.Id, b.ApiAddress, b.ApiAddressIPv6)
		if strings.TrimSpace(b.ApiAddress) == "" {
			q = q.Where("address = ?", b.Address)
		}
		tx := q.Update("ip_check", string(raw))
		if tx.Error != nil {
			return nil, tx.Error
		}
		if tx.RowsAffected == 0 {
			return nil, &NodeIPCheckError{"balancer target changed during IP check, reload and retry"}
		}
	}
	b.IPCheck = string(raw)
	return check, nil
}
