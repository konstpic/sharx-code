package service

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/konstpic/sharx-code/v2/balancer/spec"
	"github.com/konstpic/sharx-code/v2/database"
	"github.com/konstpic/sharx-code/v2/database/model"
	"github.com/konstpic/sharx-code/v2/logger"
	"gorm.io/gorm"
)

// BalancerService manages edge balancers, their pools and the config pushed to their agents.
// See docs/architecture/balancer.md.
type BalancerService struct{}

// ---------- validation helpers ----------

// balancerHostOnly reduces "https://host:443/x" or "host:443" to "host".
func balancerHostOnly(raw string) string {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return ""
	}
	if strings.Contains(raw, "://") {
		if u, err := url.Parse(raw); err == nil {
			raw = u.Host
		}
	}
	if h, _, err := net.SplitHostPort(raw); err == nil {
		raw = h
	}
	return strings.Trim(raw, "[]/ ")
}

// An alternate authority without a scheme must not downgrade an HTTPS API.
func balancerIPv6URL(primary, alternate string) string {
	raw := strings.TrimRight(strings.TrimSpace(alternate), "/")
	if raw == "" || strings.Contains(raw, "://") {
		return raw
	}
	if u, err := url.Parse(strings.TrimSpace(primary)); err == nil && u.Scheme == "https" {
		return "https://" + raw
	}
	return "http://" + raw
}

func normalizeBalancer(b *model.Balancer) error {
	b.Name = strings.TrimSpace(b.Name)
	b.Address = balancerHostOnly(b.Address)
	b.Remark = strings.TrimSpace(b.Remark)
	if b.Name == "" {
		return errors.New("name is required")
	}
	if b.Address == "" {
		return errors.New("public address is required")
	}
	switch strings.ToLower(strings.TrimSpace(b.Engine)) {
	case model.BalancerEngineNginx:
		b.Engine = model.BalancerEngineNginx
	default:
		b.Engine = model.BalancerEngineHAProxy
	}
	b.ApiAddress = strings.TrimRight(strings.TrimSpace(b.ApiAddress), "/")
	if b.ApiAddress == "" {
		b.ApiAddress = "http://" + b.Address + ":8080"
	}
	if !strings.Contains(b.ApiAddress, "://") {
		b.ApiAddress = "http://" + b.ApiAddress
	}
	if u, err := url.Parse(b.ApiAddress); err != nil || u.Host == "" {
		return errors.New("invalid agent API address")
	}
	// Dual-stack agent API: optional IPv6 URL; ip_version selects which one the panel uses.
	b.IPVersion = model.NormalizeIPVersion(b.IPVersion)
	b.ApiAddressIPv6 = balancerIPv6URL(b.ApiAddress, b.ApiAddressIPv6)
	if b.ApiAddressIPv6 != "" {
		if u, err := url.Parse(b.ApiAddressIPv6); err != nil || u.Host == "" {
			return errors.New("invalid IPv6 agent API address")
		}
	}
	if b.IPVersion == model.IPVersionIPv6 && b.ApiAddressIPv6 == "" {
		return errors.New("IPv6 agent API address is required when IPv6 is selected")
	}
	return nil
}

// balancerAgentBaseURL is the agent API base URL the panel talks to: the IPv6 one
// when ip_version=ipv6 and it is configured, the primary ApiAddress otherwise.
func balancerAgentBaseURL(b *model.Balancer) string {
	if b == nil {
		return ""
	}
	if model.NormalizeIPVersion(b.IPVersion) == model.IPVersionIPv6 {
		if v6 := balancerIPv6URL(b.ApiAddress, b.ApiAddressIPv6); v6 != "" {
			return v6
		}
	}
	return strings.TrimRight(strings.TrimSpace(b.ApiAddress), "/")
}

// BalancerInstallPort is shared by SSH provisioning and the downloadable Compose file.
// Keep the default agent listener behind a reverse proxy with no explicit API port.
func BalancerInstallPort(b *model.Balancer) int {
	if u, err := url.Parse(balancerAgentBaseURL(b)); err == nil {
		if port, err := strconv.Atoi(u.Port()); err == nil && port > 0 && port <= 65535 {
			return port
		}
	}
	return 8080
}

// PoolTransport reports whether an inbound is carried over tcp or udp (decides the engine and the listener).
func PoolTransport(protocol model.Protocol, streamSettings string) string {
	switch model.NormalizeProtocol(protocol) {
	case model.Masque, model.Hysteria, model.Hysteria2, model.WireGuard, model.AmneziaWG:
		return spec.ProtoUDP
	}
	var st struct {
		Network string `json:"network"`
	}
	if json.Unmarshal([]byte(streamSettings), &st) == nil {
		switch strings.ToLower(st.Network) {
		case "kcp", "mkcp", "quic", "hysteria":
			return spec.ProtoUDP
		}
	}
	return spec.ProtoTCP
}

// ---------- reads ----------

// List returns all balancers with their pools and members.
func (s *BalancerService) List() ([]*model.Balancer, error) {
	db := database.GetDB()
	var out []*model.Balancer
	if err := db.Order("sort_order ASC, id ASC").Find(&out).Error; err != nil {
		return nil, err
	}
	for _, b := range out {
		pools, err := s.poolsFor(b.Id)
		if err != nil {
			return nil, err
		}
		b.Pools = pools
	}
	return out, nil
}

// Get returns one balancer with pools and members.
func (s *BalancerService) Get(id int) (*model.Balancer, error) {
	db := database.GetDB()
	var b model.Balancer
	if err := db.First(&b, id).Error; err != nil {
		return nil, err
	}
	pools, err := s.poolsFor(b.Id)
	if err != nil {
		return nil, err
	}
	b.Pools = pools
	return &b, nil
}

func (s *BalancerService) poolsFor(balancerId int) ([]model.BalancerPool, error) {
	db := database.GetDB()
	var pools []model.BalancerPool
	if err := db.Where("balancer_id = ?", balancerId).Order("sort_order ASC, id ASC").Find(&pools).Error; err != nil {
		return nil, err
	}
	nodeSvc := &NodeService{}
	for i := range pools {
		p := &pools[i]
		var ib model.Inbound
		if err := db.Select("id, remark, protocol, port, stream_settings").First(&ib, p.InboundId).Error; err == nil {
			p.InboundRemark, p.InboundProtocol, p.InboundPort = ib.Remark, string(ib.Protocol), ib.Port
			p.Transport = PoolTransport(ib.Protocol, ib.StreamSettings)
		}
		members, err := s.effectiveMembers(p, nodeSvc)
		if err != nil {
			return nil, err
		}
		p.Members = members
	}
	return pools, nil
}

// effectiveMembers returns the pool's members. With auto_members every node of the inbound is a member (stored rows
// only carry per-node overrides); otherwise only the stored rows are members.
func (s *BalancerService) effectiveMembers(p *model.BalancerPool, nodeSvc *NodeService) ([]model.BalancerPoolMember, error) {
	db := database.GetDB()
	var rows []model.BalancerPoolMember
	if err := db.Where("pool_id = ?", p.Id).Order("id ASC").Find(&rows).Error; err != nil {
		return nil, err
	}
	byNode := map[int]model.BalancerPoolMember{}
	for _, r := range rows {
		byNode[r.NodeId] = r
	}
	var out []model.BalancerPoolMember
	add := func(n *model.Node, r model.BalancerPoolMember, hasRow bool) {
		if !hasRow {
			r = model.BalancerPoolMember{PoolId: p.Id, NodeId: n.Id, Weight: 1, Enable: true}
		}
		r.NodeName, r.NodeAddr, r.NodeStatus = n.Name, balancerHostOnly(n.Address), n.Status
		r.NodeAddrIPv6 = balancerHostOnly(n.AddressIPv6)
		if !n.Enable {
			r.NodeStatus = "disabled"
		}
		out = append(out, r)
	}
	if p.AutoMembers {
		nodes, err := nodeSvc.GetNodesForInbound(p.InboundId)
		if err != nil {
			return nil, err
		}
		for _, n := range nodes {
			r, ok := byNode[n.Id]
			add(n, r, ok)
		}
		return out, nil
	}
	for _, r := range rows {
		n, err := nodeSvc.GetNode(r.NodeId)
		if err != nil || n == nil {
			continue
		}
		add(n, r, true)
	}
	return out, nil
}

// ---------- writes ----------

// Add creates a balancer.
func (s *BalancerService) Add(b *model.Balancer) error {
	if err := normalizeBalancer(b); err != nil {
		return err
	}
	b.Id, b.Status, b.Enable = 0, "unknown", true
	if err := database.GetDB().Create(b).Error; err != nil {
		return err
	}
	return database.GetDB().First(b, b.Id).Error // reload the trigger-assigned sort_order
}

// Update changes the editable fields of a balancer.
func (s *BalancerService) Update(in *model.Balancer) error {
	defer TriggerHostSync()
	var cur model.Balancer
	db := database.GetDB()
	if err := db.First(&cur, in.Id).Error; err != nil {
		return err
	}
	// Validate the effective pair, including values omitted by older clients.
	hasV6 := in.ApiAddressIPv6Set || in.ApiAddressIPv6 != ""
	hasVersion := strings.TrimSpace(in.IPVersion) != ""
	next := *in
	in = &next
	if !hasV6 {
		in.ApiAddressIPv6 = cur.ApiAddressIPv6
	}
	if !hasVersion {
		in.IPVersion = cur.IPVersion
	}
	if err := normalizeBalancer(in); err != nil {
		return err
	}
	if in.Engine == model.BalancerEngineHAProxy {
		pools, err := s.poolsFor(cur.Id)
		if err != nil {
			return err
		}
		for _, p := range pools {
			if p.Transport == spec.ProtoUDP {
				return fmt.Errorf("pool %q is UDP: the HAProxy engine cannot balance it, use nginx", p.InboundRemark)
			}
		}
	}
	updates := map[string]any{
		"name": in.Name, "address": in.Address, "api_address": in.ApiAddress, "remark": in.Remark,
		"ip_check": gorm.Expr("CASE WHEN api_address = ? AND (? OR api_address_ipv6 = ?) THEN ip_check ELSE '' END",
			in.ApiAddress, !hasV6, in.ApiAddressIPv6),
		"engine": in.Engine, "updated_at": time.Now().Unix(),
	}
	if hasV6 {
		updates["api_address_ipv6"] = in.ApiAddressIPv6
	}
	if hasVersion {
		updates["ip_version"] = in.IPVersion
	}
	q := db.Model(&model.Balancer{}).Where("id = ?", in.Id)
	// A partial edit must not invalidate a concurrently changed address/preference pair.
	if hasV6 != hasVersion {
		q = q.Where("api_address_ipv6 = ? AND ip_version = ?", cur.ApiAddressIPv6, cur.IPVersion)
	}
	tx := q.Updates(updates)
	if tx.Error != nil {
		return tx.Error
	}
	if tx.RowsAffected == 0 {
		return errors.New("balancer changed, reload and retry")
	}
	return nil
}

// SetEnabled turns a balancer on or off. A disabled balancer is not pushed to, and disappears from subscriptions.
func (s *BalancerService) SetEnabled(id int, enable bool) error {
	defer TriggerHostSync()
	return database.GetDB().Model(&model.Balancer{}).Where("id = ?", id).Update("enable", enable).Error
}

// Delete removes a balancer (pools and members cascade).
func (s *BalancerService) Delete(id int) error {
	if e := meshDeletionGuard(fmt.Sprint("balancer-", id)); e != nil {
		return e
	}
	defer TriggerHostSync()
	if err := database.GetDB().Delete(&model.Balancer{}, id).Error; err != nil {
		return err
	}
	balancerAppliedEndpoints.Delete(id)
	return nil
}

// Reorder stores the manual order of balancers.
func (s *BalancerService) Reorder(ids []int) error {
	if len(ids) == 0 {
		return errors.New("ids are required")
	}
	db := database.GetDB()
	var current []int
	if err := db.Model(&model.Balancer{}).Order("sort_order ASC, id ASC").Pluck("id", &current).Error; err != nil {
		return err
	}
	final := mergeOrder(current, ids)
	return db.Transaction(func(tx *gorm.DB) error {
		for i, id := range final {
			if err := tx.Exec("UPDATE balancers SET sort_order = ? WHERE id = ?", i+1, id).Error; err != nil {
				return err
			}
		}
		return nil
	})
}

func normalizeWeightMode(m string) string {
	switch m {
	case "load", "ping":
		return m
	default:
		return "manual"
	}
}

func normalizePoolAlgo(a string) string {
	switch strings.ToLower(strings.TrimSpace(a)) {
	case spec.AlgoLeastConn:
		return spec.AlgoLeastConn
	case spec.AlgoSource:
		return spec.AlgoSource
	default:
		return spec.AlgoRoundRobin
	}
}

// A reserve dials the listener directly. Only the listener's requirements
// matter here, not whether the balancer sends a header on its own connections.
func validateFailoverInbound(ib *model.Inbound) error {
	if !model.ProtocolSupportsJSONOutbound(ib.Protocol) {
		return fmt.Errorf("failover mode is not available for %s inbounds: the JSON subscription cannot build an outbound for this protocol", ib.Protocol)
	}
	var stream map[string]any
	if strings.TrimSpace(ib.StreamSettings) != "" {
		if err := json.Unmarshal([]byte(ib.StreamSettings), &stream); err != nil {
			return errors.New("cannot validate failover with invalid inbound stream settings")
		}
	}
	// Imported Xray configs may also require the header at the socket or
	// active transport. Ignore dormant transport settings.
	sock, _ := stream["sockopt"].(map[string]any)
	network, _ := stream["network"].(string)
	var key string
	switch strings.ToLower(network) {
	case "", "tcp", "raw":
		key = "rawSettings"
	case "ws", "websocket":
		key = "wsSettings"
	case "httpupgrade":
		key = "httpupgradeSettings"
	}
	transport, _ := stream[key].(map[string]any)
	if panelAcceptProxyProtocol(stream) || sock["acceptProxyProtocol"] == true || transport["acceptProxyProtocol"] == true {
		return errors.New("failover requires direct connections, but the inbound requires a PROXY protocol header")
	}
	return nil
}

// SavePool creates (Id == 0) or updates a pool and replaces its member overrides.
func (s *BalancerService) SavePool(p *model.BalancerPool, members []model.BalancerPoolMember) (*model.BalancerPool, error) {
	defer TriggerHostSync()
	db := database.GetDB()
	var bal model.Balancer
	if err := db.First(&bal, p.BalancerId).Error; err != nil {
		return nil, errors.New("balancer not found")
	}
	// The panel cannot reassign an existing pool. Validate its stored binding
	// before using caller-supplied metadata or replacing any member rows.
	var stored model.BalancerPool
	if p.Id != 0 {
		if err := db.Select("inbound_id", "frontend_ip_version").Where("balancer_id = ?", p.BalancerId).First(&stored, p.Id).Error; err != nil {
			return nil, err
		}
		if stored.InboundId != p.InboundId {
			return nil, errors.New("cannot change the inbound of an existing balancer pool")
		}
	}
	var ib model.Inbound
	if err := db.First(&ib, p.InboundId).Error; err != nil {
		return nil, errors.New("inbound not found")
	}
	transport := PoolTransport(ib.Protocol, ib.StreamSettings)
	if transport == spec.ProtoUDP && bal.Engine != model.BalancerEngineNginx {
		return nil, errors.New("this inbound uses UDP: switch the balancer engine to nginx")
	}
	p.Algorithm = normalizePoolAlgo(p.Algorithm)
	p.WeightMode = normalizeWeightMode(p.WeightMode)
	p.SubMode = model.NormalizeBalancerSubMode(p.SubMode)
	// Older clients omit these selectors. Only write a provided selector during
	// updates, so concurrent saves cannot overwrite an omitted field.
	hasBackend := strings.TrimSpace(p.BackendIPVersion) != ""
	if hasBackend || p.Id == 0 {
		p.BackendIPVersion = model.NormalizeIPVersion(p.BackendIPVersion)
	}
	p.FrontendIPVersion = strings.ToLower(strings.TrimSpace(p.FrontendIPVersion))
	switch p.FrontendIPVersion {
	case "":
		if p.Id == 0 {
			p.FrontendIPVersion = model.IPVersionIPv4
		}
	case model.IPVersionIPv4:
	case "dual":
		if stored.FrontendIPVersion == "dual" {
			break
		}
		// Check the installed agent before persisting a listener it cannot serve.
		st, err := s.Refresh(bal.Id)
		if err != nil {
			return nil, fmt.Errorf("cannot verify IPv6 listener support: %w", err)
		}
		if !st.DualStackSupported {
			return nil, errors.New("update the balancer agent to 2.18.0 or newer to enable IPv6 listeners")
		}
	default:
		return nil, errors.New("invalid frontendIpVersion: expected ipv4 or dual")
	}
	if p.SubMode == model.BalancerSubFailover {
		if err := validateFailoverInbound(&ib); err != nil {
			return nil, err
		}
	}
	if p.ListenPort < 0 || p.ListenPort > 65535 {
		return nil, errors.New("invalid listen port")
	}
	if p.ProxyProtocol && transport == spec.ProtoUDP {
		return nil, errors.New("PROXY protocol is not available for UDP")
	}
	effective := p.ListenPort
	if effective == 0 {
		effective = ib.Port
	}
	// One listener per (port, transport) on a balancer.
	var others []model.BalancerPool
	if err := db.Where("balancer_id = ? AND id <> ?", p.BalancerId, p.Id).Find(&others).Error; err != nil {
		return nil, err
	}
	for _, o := range others {
		var oib model.Inbound
		if err := db.Select("id, protocol, port, stream_settings").First(&oib, o.InboundId).Error; err != nil {
			continue
		}
		op := o.ListenPort
		if op == 0 {
			op = oib.Port
		}
		if op == effective && PoolTransport(oib.Protocol, oib.StreamSettings) == transport {
			return nil, fmt.Errorf("port %d/%s is already used by another pool of this balancer: set a different listen port", effective, transport)
		}
	}

	now := time.Now().Unix()
	err := db.Transaction(func(tx *gorm.DB) error {
		if p.Id == 0 {
			p.CreatedAt, p.UpdatedAt = now, now
			if err := tx.Create(p).Error; err != nil {
				if strings.Contains(err.Error(), "uq_balancer_pool_inbound") {
					return errors.New("this inbound is already in the balancer")
				}
				return err
			}
		} else {
			changes := map[string]any{
				"listen_port": p.ListenPort, "algorithm": p.Algorithm, "proxy_protocol": p.ProxyProtocol,
				"health_check": p.HealthCheck, "sub_enabled": p.SubEnabled, "sub_mode": p.SubMode,
				"auto_members": p.AutoMembers, "enable": p.Enable, "weight_mode": p.WeightMode, "updated_at": now,
			}
			if hasBackend {
				changes["backend_ip_version"] = p.BackendIPVersion
			}
			if p.FrontendIPVersion != "" {
				changes["frontend_ip_version"] = p.FrontendIPVersion
			}
			result := tx.Model(&model.BalancerPool{}).
				Where("id = ? AND balancer_id = ? AND inbound_id = ?", p.Id, p.BalancerId, ib.Id).
				Updates(changes)
			if result.Error != nil {
				return result.Error
			}
			if result.RowsAffected != 1 {
				return gorm.ErrRecordNotFound
			}
		}
		if members != nil {
			if err := tx.Where("pool_id = ?", p.Id).Delete(&model.BalancerPoolMember{}).Error; err != nil {
				return err
			}
			seen := map[int]bool{}
			for _, m := range members {
				if m.NodeId == 0 || seen[m.NodeId] {
					continue
				}
				seen[m.NodeId] = true
				if m.Weight < 0 || m.Weight > 256 {
					return errors.New("weight must be between 0 and 256")
				}
				if m.Weight == 0 {
					m.Weight = 1
				}
				row := model.BalancerPoolMember{
					PoolId: p.Id, NodeId: m.NodeId, Weight: m.Weight, Backup: m.Backup, Enable: m.Enable,
					AddressOverride: strings.TrimSpace(m.AddressOverride), PortOverride: m.PortOverride,
				}
				if err := tx.Create(&row).Error; err != nil {
					return err
				}
			}
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	go func() { _ = s.Apply(p.BalancerId) }()
	pools, err := s.poolsFor(p.BalancerId)
	if err != nil {
		return nil, err
	}
	for i := range pools {
		if pools[i].Id == p.Id {
			return &pools[i], nil
		}
	}
	return p, nil
}

// DeletePool removes a pool.
func (s *BalancerService) DeletePool(id int) error {
	defer TriggerHostSync()
	db := database.GetDB()
	var p model.BalancerPool
	if err := db.First(&p, id).Error; err != nil {
		return err
	}
	if err := db.Delete(&model.BalancerPool{}, id).Error; err != nil {
		return err
	}
	go func() { _ = s.Apply(p.BalancerId) }()
	return nil
}

// ---------- spec ----------

// BuildSpec computes the desired agent configuration from the DB.
func (s *BalancerService) BuildSpec(id int) (spec.Spec, error) {
	b, err := s.Get(id)
	if err != nil {
		return spec.Spec{}, err
	}
	return s.buildSpecFor(b), nil
}

// balancerBackend is shared by the rendered spec and the panel's live status view.
// The frontend listen port can differ from the port on the upstream node.
//
// backendIPVersion (auto|ipv4|ipv6) picks the family the balancer uses to reach the
// member. For ipv6 the node's IPv6 address (AddressIPv6 host) is preferred when the
// primary address is IPv4-only, for ipv4/ipv6 host names are resolved to a literal
// of that family at spec build time (HAProxy/nginx would otherwise pick a family
// themselves). When the family cannot be resolved the original host is kept.
func balancerBackend(m model.BalancerPoolMember, inboundPort int, meshAddresses map[int]string) (string, int) {
	return balancerBackendFamily(m, inboundPort, meshAddresses, model.IPVersionAuto)
}

// balancerBackendFamily is balancerBackend with an explicit backend_ip_version of the pool.
func balancerBackendFamily(m model.BalancerPoolMember, inboundPort int, meshAddresses map[int]string, backendIPVersion string) (string, int) {
	host := strings.TrimSpace(m.AddressOverride)
	viaMesh := false
	if host == "" {
		host = meshAddresses[m.NodeId]
		viaMesh = host != ""
		if host == "" {
			host = m.NodeAddr
		}
	}
	port := m.PortOverride
	if port == 0 {
		port = inboundPort
	}
	if !viaMesh {
		// An explicit member override (AddressOverride) resolves on its own: the node's
		// IPv6 address is only a fallback for members that use the node address. Mixing
		// them would send an overridden member to a different (node) listener.
		nodeV6 := m.NodeAddrIPv6
		if strings.TrimSpace(m.AddressOverride) != "" {
			nodeV6 = ""
		}
		host = resolveBackendFamily(host, nodeV6, model.NormalizeIPVersion(backendIPVersion))
	}
	return host, port
}

// resolveBackendFamily resolves host (and, for IPv6, the node's IPv6 host as a
// fallback) to an IP literal of the requested family. auto or an unresolvable
// host leaves the host untouched.
func resolveBackendFamily(host, nodeHostIPv6, family string) string {
	if family != model.IPVersionIPv4 && family != model.IPVersionIPv6 {
		return host
	}
	if picked := pickHostFamily(host, family); picked != "" {
		return picked
	}
	if family == model.IPVersionIPv6 && strings.TrimSpace(nodeHostIPv6) != "" {
		if picked := pickHostFamily(nodeHostIPv6, family); picked != "" {
			return picked
		}
	}
	return host
}

// pickHostFamily returns host resolved to a literal of the family (an IP literal
// is returned as is only when it matches), or "" when the host has no address of
// that family.
func pickHostFamily(host, family string) string {
	host = strings.Trim(strings.TrimSpace(host), "[]")
	if host == "" {
		return ""
	}
	if ip := net.ParseIP(host); ip != nil {
		if (family == model.IPVersionIPv4) == (ip.To4() != nil) {
			return host
		}
		return ""
	}
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	network := "ip4"
	if family == model.IPVersionIPv6 {
		network = "ip6"
	}
	ips, err := net.DefaultResolver.LookupIP(ctx, network, host)
	if err != nil || len(ips) == 0 {
		return ""
	}
	// Stable pick regardless of resolver answer order: the applied spec, endpoint
	// display and ping-weight matching all rely on the same literal.
	candidates := make([]string, 0, len(ips))
	for _, ip := range ips {
		candidates = append(candidates, ip.String())
	}
	sort.Strings(candidates)
	return candidates[0]
}

// balancerEndpoint is one member endpoint of the applied spec.
type balancerEndpoint struct {
	host string
	port int
}

// balancerEndpointMap maps pool id -> node id -> applied backend endpoint.
type balancerEndpointMap map[int]map[int]balancerEndpoint

// Publish the immutable endpoint map together with the spec hash it belongs to.
type appliedBalancerSpec struct {
	hash      string
	endpoints balancerEndpointMap
}

// balancerAppliedEndpoints keeps the member endpoints of the last spec confirmed
// by each balancer (balancer id -> appliedBalancerSpec). The agent reports
// exactly these hosts/ports in its live status, so endpoint display and ping
// auto-weights reuse them instead of resolving DNS again (a different answer order or
// record set would show another endpoint and break the RTT match).
var balancerAppliedEndpoints sync.Map

func appliedSpecFor(id int) appliedBalancerSpec {
	v, _ := balancerAppliedEndpoints.Load(id)
	spec, _ := v.(appliedBalancerSpec)
	return spec
}

func balancerAppliedEndpoint(balancerId, poolId, nodeId int) (balancerEndpoint, bool) {
	ep := appliedSpecFor(balancerId).endpoints[poolId][nodeId]
	return ep, ep.host != ""
}

// PopulateBackendEndpoints enriches the response without replacing the public
// address or writing the current Mesh mapping back into manual overrides.
func (s *BalancerService) PopulateBackendEndpoints(b *model.Balancer) {
	meshAddresses := meshAddressesForBalancer(b.Id)
	for _, p := range b.Pools {
		for i := range p.Members {
			m := &p.Members[i]
			// Show the endpoint the agent was actually given (last applied spec); fall
			// back to resolving the current configuration when the pool or member was
			// not part of it yet.
			if ep, ok := balancerAppliedEndpoint(b.Id, p.Id, m.NodeId); ok {
				m.BackendHost, m.BackendPort = ep.host, ep.port
				continue
			}
			m.BackendHost, m.BackendPort = balancerBackendFamily(*m, p.InboundPort, meshAddresses, p.BackendIPVersion)
		}
	}
}

func (s *BalancerService) buildSpecFor(b *model.Balancer) spec.Spec {
	sp, _ := s.buildSpec(b)
	return sp
}

// buildSpec builds the deployable spec and the member endpoint map of that spec
// (pool id -> node id -> endpoint actually placed into the spec).
func (s *BalancerService) buildSpec(b *model.Balancer) (spec.Spec, balancerEndpointMap) {
	out := spec.Spec{Engine: b.Engine, Pools: []spec.Pool{}}
	endpoints := balancerEndpointMap{}
	meshDisabled := meshPoolDisabled()
	meshAddresses := meshAddressesForBalancer(b.Id)
	for _, p := range b.Pools {
		if !p.Enable {
			continue
		}
		port := p.ListenPort
		if port == 0 {
			port = p.InboundPort
		}
		sp := spec.Pool{
			ID: p.Id, Name: p.InboundRemark, ListenPort: port, Proto: p.Transport, Algorithm: p.Algorithm,
			ProxyProtocol: p.ProxyProtocol, HealthCheck: p.HealthCheck,
			DualStack: p.FrontendIPVersion == "dual",
		}
		for _, m := range p.Members {
			if !m.Enable || m.NodeStatus == "disabled" || meshDisabled[fmt.Sprint("pool-", p.Id)][fmt.Sprint("node-", m.NodeId)] {
				continue
			}
			host, bport := balancerBackendFamily(m, p.InboundPort, meshAddresses, p.BackendIPVersion)
			if host == "" || bport == 0 {
				continue
			}
			sp.Members = append(sp.Members, spec.Member{Host: host, Port: bport, Weight: m.Weight, Backup: m.Backup})
			if endpoints[p.Id] == nil {
				endpoints[p.Id] = map[int]balancerEndpoint{}
			}
			endpoints[p.Id][m.NodeId] = balancerEndpoint{host: host, port: bport}
		}
		if len(sp.Members) == 0 {
			logger.Warningf("balancer %d: pool %d has no usable members, not deployed", b.Id, p.Id)
			delete(endpoints, p.Id)
			continue
		}
		out.Pools = append(out.Pools, sp)
	}
	return out, endpoints
}

// ---------- agent communication ----------

var balancerHTTP = &http.Client{Timeout: 15 * time.Second}

type agentStatusResp struct {
	AgentVersion   string            `json:"agentVersion"`
	EngineVersions map[string]string `json:"engineVersions"`
	Status         json.RawMessage   `json:"status"`
	Interfaces     json.RawMessage   `json:"interfaces,omitempty"`
}

// AgentStatus is the parsed part of the agent status the panel keeps and shows.
type AgentStatus struct {
	DualStackSupported bool   `json:"dualStackSupported"`
	Engine             string `json:"engine"`
	Running            bool   `json:"running"`
	Hash               string `json:"hash"`
	AppliedAt          int64  `json:"appliedAt"`
	LastError          string `json:"lastError"`
	Pools              []struct {
		ID            int    `json:"id"`
		Port          int    `json:"port"`
		Proto         string `json:"proto"`
		Listening     *bool  `json:"listening"`
		ListeningIPv6 *bool  `json:"listeningIpv6,omitempty"`
		Members       []struct {
			Host     string `json:"host"`
			Port     int    `json:"port"`
			Up       *bool  `json:"up"`
			Sessions int    `json:"sessions"`
			Total    int64  `json:"total"`
			RTTMs    *int64 `json:"rttMs,omitempty"`
		} `json:"members"`
	} `json:"pools"`
	// Diag is the agent's production counters (connections, errors, timeouts, failovers, conntrack, interface drops),
	// passed through to the UI as the agent sent it.
	Diag json.RawMessage `json:"diag,omitempty"`
	// Interfaces are the balancer host's interface addresses per family, as the agent reports them.
	Interfaces json.RawMessage `json:"interfaces,omitempty"`
}

// balancerLog returns a journal logger bound to one balancer, so every event shows up in Balancers -> Logs.
func balancerLog(b *model.Balancer, component string) *logger.Scoped {
	return logger.WithComponent(component).ForEntity("balancer", strconv.Itoa(b.Id))
}

var (
	balancerLiveMu sync.Mutex
	balancerLive   = map[int]*AgentStatus{}
	balancerTry    = map[int]struct {
		hash string
		at   time.Time
	}{}
	balancerApplyMu sync.Map // id -> *sync.Mutex
)

// LiveStatus returns the last agent status the panel saw (nil if none).
func (s *BalancerService) LiveStatus(id int) *AgentStatus {
	balancerLiveMu.Lock()
	defer balancerLiveMu.Unlock()
	return balancerLive[id]
}

func (s *BalancerService) agentRequest(b *model.Balancer, method, path string, body []byte) (*http.Response, error) {
	tok, err := (&NodeService{}).bearerTokenForNode(&model.Node{})
	if err != nil {
		return nil, err
	}
	req, err := http.NewRequest(method, balancerAgentBaseURL(b)+path, bytes.NewReader(body))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Authorization", "Bearer "+tok)
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	return balancerHTTP.Do(req)
}

// TriggerDockerUpdaterOnBalancer asks the balancer agent's Docker sidecar (Watchtower) to pull and
// recreate the balancer container, mirroring NodeService.TriggerDockerUpdaterOnNode. The client
// timeout is long because Watchtower's HTTP API blocks until the pull/recreate finishes.
func (s *BalancerService) TriggerDockerUpdaterOnBalancer(ctx context.Context, b *model.Balancer) error {
	tok, err := (&NodeService{}).bearerTokenForNode(&model.Node{})
	if err != nil {
		return err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, balancerAgentBaseURL(b)+"/api/v1/docker-updater/trigger", nil)
	if err != nil {
		return err
	}
	req.Header.Set("Authorization", "Bearer "+tok)
	client := &http.Client{Timeout: 3*time.Minute + 15*time.Second}
	resp, err := client.Do(req)
	if err != nil {
		return &transientTriggerError{err: err}
	}
	defer resp.Body.Close()
	body, _ := io.ReadAll(io.LimitReader(resp.Body, 4096))
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		msg := strings.TrimSpace(string(body))
		if msg == "" {
			msg = resp.Status
		}
		return fmt.Errorf("HTTP %d: %s", resp.StatusCode, msg)
	}
	return nil
}

// TriggerDockerUpdaterOnAllBalancers invokes the docker updater on every enabled balancer. Returns
// human-readable errors (empty if all succeeded).
func (s *BalancerService) TriggerDockerUpdaterOnAllBalancers(ctx context.Context) []string {
	balancers, err := s.List()
	if err != nil {
		return []string{fmt.Sprintf("list balancers: %v", err)}
	}
	var out []string
	for _, b := range balancers {
		if b == nil || !b.Enable {
			continue
		}
		if err := s.TriggerDockerUpdaterOnBalancer(ctx, b); err != nil {
			logger.Warningf("[Balancer: %s] docker-updater trigger: %v", b.Name, err)
			out = append(out, fmt.Sprintf("%s: %v", b.Name, err))
		}
	}
	return out
}

// Refresh polls the agent: reachability, versions and per-backend health.
func (s *BalancerService) Refresh(id int) (*AgentStatus, error) {
	b, err := s.Get(id)
	if err != nil {
		return nil, err
	}
	start := time.Now()
	resp, err := s.agentRequest(b, http.MethodGet, "/api/v1/status", nil)
	rt := time.Since(start).Milliseconds()
	db := database.GetDB()
	set := func(status string, fields map[string]any) {
		fields["status"], fields["last_check"], fields["response_time"] = status, time.Now().Unix(), rt
		db.Model(&model.Balancer{}).Where("id = ?", id).Updates(fields)
		if b.Status != status {
			// only transitions are journaled; a steady state would write a line every 15 s
			if status == "online" {
				balancerLog(b, "health").Infof("[Balancer: %s] agent is online again (was %s), response %d ms", b.Name, orUnknown(b.Status), rt)
			} else {
				balancerLog(b, "health").Warningf("[Balancer: %s] agent status %s -> %s", b.Name, orUnknown(b.Status), status)
			}
		}
	}
	if err != nil {
		balancerLog(b, "health").Debugf("[Balancer: %s] agent status request failed: %v", b.Name, err)
		set("offline", map[string]any{})
		balancerLiveMu.Lock()
		delete(balancerLive, id)
		balancerLiveMu.Unlock()
		return nil, err
	}
	defer resp.Body.Close()
	raw, _ := io.ReadAll(io.LimitReader(resp.Body, 4<<20))
	if resp.StatusCode != http.StatusOK {
		balancerLog(b, "health").Warningf("[Balancer: %s] agent returned HTTP %d to the status request", b.Name, resp.StatusCode)
		set("error", map[string]any{})
		return nil, fmt.Errorf("agent returned %d", resp.StatusCode)
	}
	var full agentStatusResp
	if err := json.Unmarshal(raw, &full); err != nil {
		balancerLog(b, "health").Warningf("[Balancer: %s] cannot parse the agent status: %v", b.Name, err)
		set("error", map[string]any{})
		return nil, err
	}
	var st AgentStatus
	_ = json.Unmarshal(full.Status, &st)
	st.Interfaces = full.Interfaces
	ev := ""
	if st.Engine != "" {
		ev = full.EngineVersions[st.Engine]
	}
	set("online", map[string]any{"agent_version": full.AgentVersion, "engine_version": ev})
	balancerLiveMu.Lock()
	balancerLive[id] = &st
	balancerLiveMu.Unlock()
	return &st, nil
}

func balancerApplyLock(id int) *sync.Mutex {
	mu, _ := balancerApplyMu.LoadOrStore(id, &sync.Mutex{})
	return mu.(*sync.Mutex)
}

// Apply pushes the current desired spec to the agent.
func (s *BalancerService) Apply(id int) error {
	mu := balancerApplyLock(id)
	mu.Lock()
	defer mu.Unlock()
	return s.applyLocked(id)
}

func (s *BalancerService) applyLocked(id int) error {
	b, err := s.Get(id)
	if err != nil {
		return err
	}
	sp, endpoints := s.buildSpec(b)
	hash := sp.Hash()
	db := database.GetDB()
	cfgLog := balancerLog(b, "config")
	cfgLog.Infof("[Balancer: %s] pushing config %s (%s, %d pool(s)): %s", b.Name, hash[:12], sp.Engine, len(sp.Pools), describeSpec(sp))
	db.Model(&model.Balancer{}).Where("id = ?", id).Update("config_hash", hash)
	if err := sp.Validate(); err != nil {
		cfgLog.Errorf("[Balancer: %s] config %s is invalid, nothing was sent: %v", b.Name, hash[:12], err)
		db.Model(&model.Balancer{}).Where("id = ?", id).Update("last_error", err.Error())
		return err
	}
	body, _ := json.Marshal(sp)
	path := "/api/v1/apply"
	for _, p := range sp.Pools {
		if p.DualStack {
			path = "/api/v1/apply-dual-stack"
			break
		}
	}
	resp, err := s.agentRequest(b, http.MethodPost, path, body)
	if err != nil {
		cfgLog.Errorf("[Balancer: %s] config %s not delivered, agent unreachable: %v", b.Name, hash[:12], err)
		db.Model(&model.Balancer{}).Where("id = ?", id).Updates(map[string]any{"last_error": "agent unreachable: " + err.Error(), "status": "offline"})
		return err
	}
	defer resp.Body.Close()
	raw, _ := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if resp.StatusCode != http.StatusOK {
		var e struct {
			Error string `json:"error"`
		}
		_ = json.Unmarshal(raw, &e)
		msg := e.Error
		if path == "/api/v1/apply-dual-stack" && resp.StatusCode == http.StatusNotFound {
			msg = "dual-stack listeners require balancer agent 2.18.0 or newer"
		}
		if msg == "" {
			msg = fmt.Sprintf("agent returned %d", resp.StatusCode)
		}
		cfgLog.Errorf("[Balancer: %s] agent rejected config %s (HTTP %d): %s", b.Name, hash[:12], resp.StatusCode, msg)
		db.Model(&model.Balancer{}).Where("id = ?", id).Update("last_error", msg)
		return errors.New(msg)
	}
	cfgLog.Infof("[Balancer: %s] agent applied config %s", b.Name, hash[:12])
	balancerAppliedEndpoints.Store(id, appliedBalancerSpec{hash: hash, endpoints: endpoints})
	db.Model(&model.Balancer{}).Where("id = ?", id).Updates(map[string]any{"applied_hash": hash, "last_applied_at": time.Now().Unix(), "last_error": ""})
	_, _ = s.Refresh(id)
	return nil
}

// Metrics returns the agent's sampled traffic history newer than sinceMs, as the agent sent it. The panel stores
// nothing: history lives in the agent (one hour), which keeps the panel database free of high-frequency writes.
func (s *BalancerService) Metrics(id int, sinceMs int64) (json.RawMessage, error) {
	b, err := s.Get(id)
	if err != nil {
		return nil, err
	}
	resp, err := s.agentRequest(b, http.MethodGet, fmt.Sprintf("/api/v1/metrics?since=%d", sinceMs), nil)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	raw, err := io.ReadAll(io.LimitReader(resp.Body, 8<<20))
	if err != nil {
		return nil, err
	}
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("agent returned %d (update the agent to get traffic history)", resp.StatusCode)
	}
	return raw, nil
}

// StartSSHInstall installs the balancer agent on the balancer's server over SSH (same runner, host-key pinning and progress
// as node provisioning) and returns the task id to poll with NodeService.GetSSHProvisionTask.
func (s *BalancerService) StartSSHInstall(nodeSvc *NodeService, id int, req NodeSSHProvisionRequest) (string, error) {
	b, err := s.Get(id)
	if err != nil {
		return "", errors.New("balancer not found")
	}
	pairing := &PanelPairingService{}
	secret, err := pairing.GetSecretKey()
	if err != nil {
		return "", err
	}
	if strings.TrimSpace(req.Host) == "" {
		req.Host = b.Address
	}
	req.Role, req.AgentPort, req.SecretKey, req.NodeId = BalancerRole, BalancerInstallPort(b), secret, 0
	return nodeSvc.StartNodeSSHProvision(req)
}

// Reconcile refreshes every enabled balancer and re-applies the spec when the agent drifted from the panel
// (node or inbound changed, agent restarted without state). Failed applies of the same spec are retried at most every 30 s.
func (s *BalancerService) Reconcile() {
	var list []model.Balancer
	if err := database.GetDB().Where("enable = ?", true).Find(&list).Error; err != nil {
		return
	}
	for _, b := range list {
		s.reconcileBalancer(&b)
	}
}

func (s *BalancerService) reconcileBalancer(b *model.Balancer) {
	// Serialize the status read and cache update with Apply. A status read
	// before a newer push must never replace that push's confirmed endpoints.
	mu := balancerApplyLock(b.Id)
	if !mu.TryLock() {
		return
	}
	defer mu.Unlock()
	st, err := s.Refresh(b.Id)
	if err != nil {
		return
	}
	full, err := s.Get(b.Id)
	if err != nil {
		return
	}
	sp, endpoints := s.buildSpec(full)
	want := sp.Hash()
	if st.Hash == want {
		// Also covers panel restarts and a lost successful apply response.
		balancerAppliedEndpoints.Store(b.Id, appliedBalancerSpec{hash: want, endpoints: endpoints})
		return
	}
	balancerLiveMu.Lock()
	t := balancerTry[b.Id]
	recent := t.hash == want && time.Since(t.at) < 30*time.Second
	if !recent {
		balancerTry[b.Id] = struct {
			hash string
			at   time.Time
		}{want, time.Now()}
	}
	balancerLiveMu.Unlock()
	if recent {
		return
	}
	balancerLog(b, "config").Infof("[Balancer: %s] agent runs spec %s but the panel wants %s: re-applying", b.Name, short(st.Hash), short(want))
	if err := s.applyLocked(b.Id); err != nil {
		logger.Warningf("balancer %d (%s): apply failed: %v", b.Id, b.Name, err)
	}
}

// ---------- subscription ----------

// BalancerSubEntry is one balancer address to show in a subscription.
type BalancerSubEntry struct {
	Address string
	Port    int // 0 = the inbound's own port
	Mode    string
	Name    string
	PoolId  int
}

// SubscriptionEntries lists the balancer entries for an inbound (enabled balancer, enabled pool, subscription on).
func (s *BalancerService) SubscriptionEntries(inboundId int, inboundPort int) []BalancerSubEntry {
	db := database.GetDB()
	var pools []model.BalancerPool
	if err := db.Where("inbound_id = ? AND enable = ? AND sub_enabled = ?", inboundId, true, true).
		Order("id ASC").Find(&pools).Error; err != nil || len(pools) == 0 {
		return nil
	}
	var out []BalancerSubEntry
	for _, p := range pools {
		var b model.Balancer
		if err := db.First(&b, p.BalancerId).Error; err != nil || !b.Enable || strings.TrimSpace(b.Address) == "" {
			continue
		}
		port := p.ListenPort
		if port == inboundPort {
			port = 0
		}
		out = append(out, BalancerSubEntry{Address: b.Address, Port: port, Mode: model.NormalizeBalancerSubMode(p.SubMode), Name: b.Name, PoolId: p.Id})
	}
	return out
}

// BalancerFailoverMember is an enabled direct node of a failover-mode pool.
type BalancerFailoverMember struct {
	NodeId int
	Backup bool
}

// BalancerFailoverEntry describes a failover-mode pool: the balancer entry for the
// primary outbound and the pool's direct nodes for the reserve outbounds.
type BalancerFailoverEntry struct {
	Address string
	Port    int // resolved listen port (never 0)
	Name    string
	PoolId  int
	Members []BalancerFailoverMember
}

// FailoverEntries lists the enabled failover-mode pools for an inbound.
// Link subscriptions treat failover as replace (balancer only); the JSON
// subscription builder uses these entries to emit a single client config with
// Xray routing balancers, loopback chains and burstObservatory.
func (s *BalancerService) FailoverEntries(inboundId int, inboundPort int) []BalancerFailoverEntry {
	db := database.GetDB()
	var pools []model.BalancerPool
	if err := db.Where("inbound_id = ? AND enable = ? AND sub_enabled = ? AND LOWER(sub_mode) = ?", inboundId, true, true, model.BalancerSubFailover).
		Order("id ASC").Find(&pools).Error; err != nil || len(pools) == 0 {
		return nil
	}
	var out []BalancerFailoverEntry
	for _, p := range pools {
		entry, ok := s.failoverEntryForPool(&p, inboundPort)
		if !ok {
			continue
		}
		out = append(out, entry)
	}
	return out
}

// A change to the listener can make reserves unusable, but it must not
// expose their placement links. Resolve pool membership separately.
func (s *BalancerService) FailoverLinkMembers(poolId, inboundId int) []BalancerFailoverMember {
	p, err := selectedPool(poolId, inboundId)
	if err != nil {
		return nil
	}
	entry, _ := s.failoverPoolMembers(p, 0)
	return entry.Members
}

func selectedPool(poolId, inboundId int) (*model.BalancerPool, error) {
	var p model.BalancerPool
	err := database.GetDB().Where("inbound_id = ?", inboundId).First(&p, poolId).Error
	return &p, err
}

// FailoverEntryForPool resolves a selected pool only if it belongs to this inbound.
func (s *BalancerService) FailoverEntryForPool(poolId, inboundId, inboundPort int) (BalancerFailoverEntry, bool) {
	p, err := selectedPool(poolId, inboundId)
	if err != nil {
		return BalancerFailoverEntry{}, false
	}
	return s.failoverEntryForPool(p, inboundPort)
}

func activeFailoverPool(p *model.BalancerPool) bool {
	return p != nil && p.Enable && p.SubEnabled && model.NormalizeBalancerSubMode(p.SubMode) == model.BalancerSubFailover
}

func (s *BalancerService) failoverEntryForPool(p *model.BalancerPool, inboundPort int) (BalancerFailoverEntry, bool) {
	if !activeFailoverPool(p) {
		return BalancerFailoverEntry{}, false
	}
	// Listener settings may have changed since the pool was saved.
	var ib model.Inbound
	if err := database.GetDB().Select("id", "protocol", "stream_settings").First(&ib, p.InboundId).Error; err != nil || validateFailoverInbound(&ib) != nil {
		return BalancerFailoverEntry{}, false
	}
	return s.failoverPoolMembers(p, inboundPort)
}

func (s *BalancerService) failoverPoolMembers(p *model.BalancerPool, inboundPort int) (BalancerFailoverEntry, bool) {
	if !activeFailoverPool(p) {
		return BalancerFailoverEntry{}, false
	}
	db := database.GetDB()
	var b model.Balancer
	if err := db.First(&b, p.BalancerId).Error; err != nil || !b.Enable || strings.TrimSpace(b.Address) == "" {
		return BalancerFailoverEntry{}, false
	}
	port := p.ListenPort
	if port <= 0 {
		port = inboundPort
	}
	entry := BalancerFailoverEntry{Address: strings.TrimSpace(b.Address), Port: port, Name: b.Name, PoolId: p.Id}
	members, err := s.effectiveMembers(p, &NodeService{})
	if err != nil {
		return BalancerFailoverEntry{}, false
	}
	for _, m := range members {
		if !m.Enable || m.NodeStatus == "disabled" {
			continue
		}
		entry.Members = append(entry.Members, BalancerFailoverMember{NodeId: m.NodeId, Backup: m.Backup})
	}
	return entry, true
}

func orUnknown(s string) string {
	if s == "" {
		return "unknown"
	}
	return s
}

func short(h string) string {
	if len(h) > 12 {
		return h[:12]
	}
	if h == "" {
		return "none"
	}
	return h
}

// describeSpec renders a spec as "[pool 3 tcp :443 roundrobin -> node:443(w2), ...]" for the journal.
func describeSpec(sp spec.Spec) string {
	var parts []string
	for _, p := range sp.Pools {
		var mem []string
		for _, m := range p.Members {
			b := ""
			if m.Backup {
				b = ",backup"
			}
			mem = append(mem, fmt.Sprintf("%s:%d(w%d%s)", m.Host, m.Port, m.Weight, b))
		}
		parts = append(parts, fmt.Sprintf("[pool %d %s :%d %s -> %s]", p.ID, p.Proto, p.ListenPort, p.Algorithm, strings.Join(mem, ", ")))
	}
	return strings.Join(parts, " ")
}

// AgentLogs fetches the agent's own journal (config, engine, health, connection, system events).
func (s *BalancerService) AgentLogs(id int, q EntityLogQuery) ([]logger.Entry, string, error) {
	b, err := s.Get(id)
	if err != nil {
		return nil, "", err
	}
	v := url.Values{}
	v.Set("count", strconv.Itoa(q.Count))
	v.Set("level", q.Level)
	if q.Component != "" {
		v.Set("component", q.Component)
	}
	if q.Q != "" {
		v.Set("q", q.Q)
	}
	if q.Since > 0 {
		v.Set("since", strconv.FormatInt(q.Since, 10))
	}
	resp, err := s.agentRequest(b, http.MethodGet, "/api/v1/logs?"+v.Encode(), nil)
	if err != nil {
		return nil, "", err
	}
	defer resp.Body.Close()
	raw, err := io.ReadAll(io.LimitReader(resp.Body, 16<<20))
	if err != nil {
		return nil, "", err
	}
	if resp.StatusCode != http.StatusOK {
		return nil, "", fmt.Errorf("agent returned %d (update the agent to get its journal)", resp.StatusCode)
	}
	var out struct {
		LogLevel string         `json:"logLevel"`
		Entries  []logger.Entry `json:"entries"`
	}
	if err := json.Unmarshal(raw, &out); err != nil {
		return nil, "", err
	}
	return out.Entries, out.LogLevel, nil
}

// SetAgentLogLevel switches the agent journal between info and debug (debug adds one line per closed connection).
func (s *BalancerService) SetAgentLogLevel(id int, level string) error {
	b, err := s.Get(id)
	if err != nil {
		return err
	}
	body, _ := json.Marshal(map[string]string{"level": level})
	resp, err := s.agentRequest(b, http.MethodPost, "/api/v1/log-level", body)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("agent returned %d", resp.StatusCode)
	}
	balancerLog(b, "config").Infof("[Balancer: %s] agent journal level set to %s", b.Name, level)
	return nil
}
