package sub

import (
	_ "embed"
	"encoding/json"
	"fmt"
	"maps"
	"strings"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/konstpic/sharx-code/v2/database"
	"github.com/konstpic/sharx-code/v2/database/model"
	"github.com/konstpic/sharx-code/v2/logger"
	"github.com/konstpic/sharx-code/v2/util/finalmask"
	"github.com/konstpic/sharx-code/v2/util/hysteria"
	"github.com/konstpic/sharx-code/v2/util/json_util"
	"github.com/konstpic/sharx-code/v2/util/random"
	"github.com/konstpic/sharx-code/v2/web/service"
	"github.com/konstpic/sharx-code/v2/xray"
)

//go:embed default.json
var defaultJson string

// SubJsonService handles JSON subscription configuration generation and management.
type SubJsonService struct {
	configJson       map[string]any
	defaultOutbounds []json_util.RawMessage
	fragment         string
	noises           string
	mux              string
	// finalMaskDefaults is the parsed "default masks" slot of the JSON
	// templates (jsonTemplates.finalMask). Nil or empty = no defaults, which
	// keeps the emitted subscription identical to the one without the slot.
	finalMaskDefaults map[string]any

	inboundService service.InboundService
	SubService     *SubService
}

// NewSubJsonService creates a new JSON subscription service with the given configuration.
func NewSubJsonService(fragment string, noises string, mux string, rules string, finalMask string, subService *SubService) *SubJsonService {
	s := &SubJsonService{SubService: subService}
	s.applyTemplates(fragment, noises, mux, rules, finalMask)
	return s
}

// applyTemplates rebuilds the inline default config from the given Xray JSON
// fragments (fragment / noises / mux / rules) and the finalmask defaults slot.
// Called on first construction and on every request so edits in the
// subscription builder apply without restarting the server.
func (s *SubJsonService) applyTemplates(fragment string, noises string, mux string, rules string, finalMask string) {
	var configJson map[string]any
	var defaultOutbounds []json_util.RawMessage
	json.Unmarshal([]byte(defaultJson), &configJson)
	if outboundSlices, ok := configJson["outbounds"].([]any); ok {
		for _, defaultOutbound := range outboundSlices {
			jsonBytes, _ := json.Marshal(defaultOutbound)
			defaultOutbounds = append(defaultOutbounds, jsonBytes)
		}
	}

	if rules != "" {
		var newRules []any
		routing, _ := configJson["routing"].(map[string]any)
		defaultRules, _ := routing["rules"].([]any)
		json.Unmarshal([]byte(rules), &newRules)
		defaultRules = append(newRules, defaultRules...)
		routing["rules"] = defaultRules
		configJson["routing"] = routing
	}

	if fragment != "" {
		defaultOutbounds = append(defaultOutbounds, json_util.RawMessage(fragment))
	}

	if noises != "" {
		defaultOutbounds = append(defaultOutbounds, json_util.RawMessage(noises))
	}

	s.configJson = configJson
	s.defaultOutbounds = defaultOutbounds
	s.fragment = fragment
	s.noises = noises
	s.mux = mux
	s.finalMaskDefaults = nil
	if fm, err := finalmask.ParseObject(finalMask); err != nil {
		logger.Warningf("JSON subscription: ignoring the default finalmask slot: %v", err)
	} else {
		s.finalMaskDefaults = fm
	}
}

// GetJson generates a JSON subscription configuration for the given subscription ID and host.
// If gin.Context is provided, it will also register HWID from HTTP headers.
func (s *SubJsonService) GetJson(subId string, host string, c *gin.Context) (string, string, error) {
	// Register HWID from headers if context is provided
	if c != nil {
		// Try to find client by subId
		db := database.GetDB()
		var clientEntity *model.ClientEntity
		err := db.Where("sub_id = ? AND enable = ?", subId, true).First(&clientEntity).Error
		if err == nil && clientEntity != nil {
			sb := service.ClientSessionBlockService{}
			if err := sb.CheckSessionIPAllowed(clientEntity.Id, c.ClientIP()); err != nil {
				return "", "", err
			}
			err := s.SubService.registerHWIDFromRequest(c, clientEntity)
			if err != nil {
				subCfg, _ := (service.SubscriptionPageConfigService{}).GetActiveV2Config()
				if service.ShowCustomRemarksEnabled(subCfg) {
					merged := service.EffectiveCustomRemarks(subCfg)
					if remarks := hwidBlockedRemarks(err, merged); len(remarks) > 0 {
						body := jsonSubscriptionNoticeBody(remarks)
						header := "upload=0; download=0; total=0; expire=0"
						if clientEntity != nil {
							tr := trafficFromClientEntity(clientEntity)
							header = fmt.Sprintf("upload=%d; download=%d; total=%d; expire=%d", tr.Up, tr.Down, tr.Total, tr.ExpiryTime/1000)
						}
						return body, header, nil
					}
				}
				return "", "", hwidBlockedError(err)
			}
		}
	}

	inbounds, err := s.SubService.getInboundsBySubId(subId)
	if err != nil || len(inbounds) == 0 {
		return "", "", err
	}

	var header string
	var traffic xray.ClientTraffic
	var clientTraffics []xray.ClientTraffic
	var configArray []json_util.RawMessage

	// Default-mask warnings are deduplicated by inbound id: one line per
	// inbound per request, not one per (inbound × client).
	warnedFinalmask := map[int]struct{}{}

	// Prepare Inbounds
	for _, inbound := range inbounds {
		clients, err := s.inboundService.GetClients(inbound)
		if err != nil {
			logger.Error("SubJsonService - GetClients: Unable to get clients from inbound")
		}
		if clients == nil {
			continue
		}
		if len(inbound.Listen) > 0 && inbound.Listen[0] == '@' {
			listen, port, streamSettings, err := s.SubService.getFallbackMaster(inbound.Listen, inbound.StreamSettings)
			if err == nil {
				inbound.Listen = listen
				inbound.Port = port
				inbound.StreamSettings = streamSettings
			}
		}

		for _, client := range clients {
			if client.Enable && client.SubID == subId {
				clientTraffics = append(clientTraffics, s.SubService.getClientTraffics(inbound.ClientStats, client.Email))
				newConfigs := s.getConfig(inbound, client, host, warnedFinalmask)
				configArray = append(configArray, newConfigs...)
			}
		}
	}

	if len(configArray) == 0 {
		return "", "", nil
	}

	// Prepare statistics
	for index, clientTraffic := range clientTraffics {
		if index == 0 {
			traffic.Up = clientTraffic.Up
			traffic.Down = clientTraffic.Down
			traffic.Total = clientTraffic.Total
			if clientTraffic.ExpiryTime > 0 {
				traffic.ExpiryTime = clientTraffic.ExpiryTime
			}
		} else {
			traffic.Up += clientTraffic.Up
			traffic.Down += clientTraffic.Down
			if traffic.Total == 0 || clientTraffic.Total == 0 {
				traffic.Total = 0
			} else {
				traffic.Total += clientTraffic.Total
			}
			if clientTraffic.ExpiryTime != traffic.ExpiryTime {
				traffic.ExpiryTime = 0
			}
		}
	}

	// Combile outbounds
	var finalJson []byte
	if len(configArray) == 1 {
		finalJson, _ = json.MarshalIndent(configArray[0], "", "  ")
	} else {
		finalJson, _ = json.MarshalIndent(configArray, "", "  ")
	}

	header = fmt.Sprintf("upload=%d; download=%d; total=%d; expire=%d", traffic.Up, traffic.Down, traffic.Total, traffic.ExpiryTime/1000)
	return string(finalJson), header, nil
}

func (s *SubJsonService) getConfig(inbound *model.Inbound, client model.Client, host string, warned map[int]struct{}) []json_util.RawMessage {
	if inbound == nil {
		return nil
	}
	// GetJson reuses the same inbound pointer for every client sharing the SubID.
	// Work on a per-client copy: the endpoint loop below mutates Listen/Port, and a
	// previous client's last endpoint must not become the next client's origPort
	// (failover reserves default to the inbound port).
	perClient := *inbound
	inbound = &perClient
	var newJsonArray []json_util.RawMessage
	// origPort is the inbound's own port; the endpoint loop below reuses
	// inbound.Listen/Port, so failover lookups must not depend on the mutated values.
	origPort := inbound.Port
	stream := s.streamData(inbound.StreamSettings)
	// Panel-only key: the hysteria2 multi-port range is carried by the share
	// link (authority "host:min-max"). Xray's outbound has a single integer
	// port and the JSON subscription is an Xray config, so the key is dropped
	// instead of leaking an unknown field into the client config.
	delete(stream, hysteria.MultiPortKey)
	// The inbound's own (already normalized) mask set is the base for every
	// external proxy. The default masks slot is layered on inside the loop,
	// because forceTls can change the effective transport (security/ALPN) and
	// therefore which mask sides are legal.
	ownFM, _ := stream["finalmask"].(map[string]any)
	var notes []string
	seenNotes := map[string]struct{}{}
	addNotes := func(in []string) {
		for _, n := range in {
			if _, dup := seenNotes[n]; dup {
				continue
			}
			seenNotes[n] = struct{}{}
			notes = append(notes, n)
		}
	}

	externalProxies, ok := stream["externalProxy"].([]any)
	if !ok || len(externalProxies) == 0 {
		// Multi-node aware default. The previous fallback hardcoded the
		// panel host into a synthetic externalProxy, which produced wrong
		// addresses for hysteria/hysteria2 (and any protocol relying on
		// the panel-derived host) when nodes were configured. We now seed
		// the per-iteration list from getAddressesForInbound so the loop
		// below mirrors how genVlessLink/genTrojanLink iterate node rows.
		var nodeAddrs []AddressPort
		if s.SubService != nil {
			nodeAddrs, _ = s.SubService.getAddressesForInbound(inbound)
		}
		if len(nodeAddrs) == 0 {
			nodeAddrs = []AddressPort{{Address: host, Port: inbound.Port}}
		}
		seeds := make([]any, 0, len(nodeAddrs))
		for _, ap := range nodeAddrs {
			addr := strings.TrimSpace(ap.Address)
			if addr == "" {
				continue
			}
			port := ap.Port
			if port <= 0 {
				port = inbound.Port
			}
			seed := map[string]any{
				"forceTls": "same",
				"dest":     addr,
				"port":     float64(port),
				"remark":   strings.TrimSpace(ap.RemarkSuffix),
			}
			// A balancer pool row of the client's plan expands into a failover
			// profile in place (see the loop below).
			if ap.Src.Kind == model.HostKindPool && ap.Src.PoolId > 0 {
				seed["poolId"] = ap.Src.PoolId
			}
			seeds = append(seeds, seed)
		}
		if len(seeds) == 0 {
			// Last-resort: keep prior behaviour rather than emitting nothing.
			seeds = []any{
				map[string]any{
					"forceTls": "same",
					"dest":     host,
					"port":     float64(inbound.Port),
					"remark":   "",
				},
			}
		}
		externalProxies = seeds
	}

	delete(stream, "externalProxy")

	// The failover builder needs a pristine stream map: the endpoint loop below
	// mutates stream (forceTls, default masks). Built on first use only.
	var failoverBase map[string]any
	var failoverOwnFM map[string]any
	failoverStream := func() (map[string]any, map[string]any) {
		if failoverBase == nil {
			failoverBase = s.streamData(inbound.StreamSettings)
			delete(failoverBase, hysteria.MultiPortKey)
			delete(failoverBase, "externalProxy")
			failoverOwnFM, _ = failoverBase["finalmask"].(map[string]any)
		}
		return failoverBase, failoverOwnFM
	}

	for _, ep := range externalProxies {
		extPrxy := ep.(map[string]any)
		// A failover pool row of the client's subscription plan expands in place:
		// the balancer stays the primary outbound and the pool's visible direct
		// nodes become reserve outbounds. Every other row (custom host, other
		// pools, direct nodes) keeps its own config and relative order.
		if poolId, _ := extPrxy["poolId"].(int); poolId > 0 && s.SubService != nil {
			entry, ok := s.SubService.balancerService.FailoverEntryForPool(poolId, origPort)
			if ok {
				if dest, ok := extPrxy["dest"].(string); ok && strings.TrimSpace(dest) != "" {
					entry.Address = strings.TrimSpace(dest)
				}
				if port := intFromAny(extPrxy["port"]); port > 0 {
					entry.Port = port
				}
				base, fm := failoverStream()
				remark := s.SubService.genRemark(inbound, client.Email, extPrxy["remark"].(string), nil)
				reserves := s.failoverReserveRows(inbound, origPort, entry)
				if rawCfg := s.buildFailoverConfig(inbound, client, entry, reserves, base, fm, remark, warned); len(rawCfg) > 0 {
					newJsonArray = append(newJsonArray, rawCfg)
					continue
				}
			}
		}
		inbound.Listen = extPrxy["dest"].(string)
		inbound.Port = int(extPrxy["port"].(float64))
		newStream := stream
		switch extPrxy["forceTls"].(string) {
		case "tls":
			if newStream["security"] != "tls" {
				newStream["security"] = "tls"
				newStream["tlsSettings"] = map[string]any{}
			}
		case "none":
			if newStream["security"] != "none" {
				newStream["security"] = "none"
				delete(newStream, "tlsSettings")
			}
		}
		addNotes(s.applyFinalmaskDefaults(newStream, inbound, ownFM))
		streamSettings, _ := json.MarshalIndent(newStream, "", "  ")

		var newOutbounds []json_util.RawMessage

		if ob := s.genProtocolOutbound(inbound, streamSettings, newStream, client); len(ob) > 0 {
			newOutbounds = append(newOutbounds, ob)
		}

		if len(newOutbounds) == 0 {
			continue
		}

		newOutbounds = append(newOutbounds, s.defaultOutbounds...)
		newConfigJson := make(map[string]any)
		maps.Copy(newConfigJson, s.configJson)

		newConfigJson["outbounds"] = newOutbounds
		newConfigJson["remarks"] = s.SubService.genRemark(inbound, client.Email, extPrxy["remark"].(string), nil)

		newConfig, _ := json.MarshalIndent(newConfigJson, "", "  ")
		newJsonArray = append(newJsonArray, newConfig)
	}

	// One aggregated warning per inbound per request (not per inbound×client).
	if len(notes) > 0 {
		if _, seen := warned[inbound.Id]; !seen {
			warned[inbound.Id] = struct{}{}
			logger.Warningf("JSON subscription: inbound %d (%s): %s", inbound.Id, inbound.Tag, strings.Join(notes, "; "))
		}
	}

	return newJsonArray
}

// genProtocolOutbound builds the protocol-specific Xray outbound for one endpoint.
// The caller is responsible for setting inbound.Listen/Port to the endpoint address/port;
// the returned outbound always has tag "proxy" (use retagJSONOutbound for reserve outbounds).
func (s *SubJsonService) genProtocolOutbound(inbound *model.Inbound, streamSettings json_util.RawMessage, newStream map[string]any, client model.Client) json_util.RawMessage {
	switch string(model.NormalizeProtocol(inbound.Protocol)) {
	case string(model.VMESS):
		return s.genVnext(inbound, streamSettings, client)
	case string(model.VLESS):
		return s.genVless(inbound, streamSettings, client)
	case string(model.Trojan), string(model.Shadowsocks):
		return s.genServer(inbound, streamSettings, client)
	case string(model.Masque):
		return s.genMasque(inbound, newStream, client)
	case string(model.Mixed):
		return s.genMixed(inbound, streamSettings, client)
	case string(model.Hysteria), string(model.Hysteria2):
		return s.genHy(inbound, newStream, client)
	}
	return nil
}

// retagJSONOutbound rewrites the top-level tag of a generated outbound.
func retagJSONOutbound(raw json_util.RawMessage, tag string) json_util.RawMessage {
	if len(raw) == 0 {
		return raw
	}
	var m map[string]any
	if err := json.Unmarshal(raw, &m); err != nil {
		return raw
	}
	m["tag"] = tag
	out, err := json.MarshalIndent(m, "", "  ")
	if err != nil {
		return raw
	}
	return out
}

// cloneJSONMap makes a deep copy of a decoded JSON object so a per-config change
// (routing rules/balancers, stream settings) never mutates the shared template.
func cloneJSONMap(in map[string]any) map[string]any {
	if in == nil {
		return map[string]any{}
	}
	b, err := json.Marshal(in)
	if err != nil {
		return map[string]any{}
	}
	var out map[string]any
	if err := json.Unmarshal(b, &out); err != nil || out == nil {
		return map[string]any{}
	}
	return out
}

// failoverReserveRows resolves the direct subscription addresses for the pool's
// enabled members, restricted to nodes the client can already see in the active
// subscription mode (so a reserve never exposes an address that is hidden from
// the same client's subscription):
//
//   - bundle scheme (inbound.SubHostsSet): only members whose placement host is
//     part of the client's plan (inbound.SubHosts) qualify, using that host's
//     address and port (it may be a published address or a custom one);
//   - legacy assembly: only members whose InboundNodeMapping for this inbound has
//     IncludeInSubscription set. Hidden nodes (include_in_subscription = false)
//     are never published as reserves.
//
// Members without a node binding for the inbound cannot be resolved to a
// published address and are skipped with a warning. A pool with no eligible
// reserves yields an empty list: the failover config then carries only the
// balancer as the primary outbound (no reserve chain, no observatory).
func (s *SubJsonService) failoverReserveRows(inbound *model.Inbound, inboundPort int, entry service.BalancerFailoverEntry) []AddressPort {
	if s.SubService == nil || inbound == nil || len(entry.Members) == 0 {
		return nil
	}
	if inboundPort <= 0 {
		inboundPort = inbound.Port
	}
	byNode := make(map[int]AddressPort, len(entry.Members))
	if inbound.SubHostsSet {
		for i := range inbound.SubHosts {
			h := &inbound.SubHosts[i]
			if h.Kind != model.HostKindPlacement || h.NodeId == nil || !h.Enable {
				continue
			}
			addr := strings.TrimSpace(h.Address)
			if addr == "" {
				continue
			}
			port := h.Port
			if port <= 0 {
				port = inboundPort
			}
			byNode[*h.NodeId] = AddressPort{
				Address: addr,
				Port:    port,
				Src:     AddrSource{Kind: model.HostKindPlacement, NodeId: *h.NodeId},
			}
		}
	} else {
		rows, err := s.SubService.nodeService.GetInboundNodeSubscriptionRows(inbound.Id)
		if err != nil || len(rows) == 0 {
			return nil
		}
		bound := make(map[int]struct{}, len(rows))
		for _, row := range rows {
			bound[row.Node.Id] = struct{}{}
			if !row.Mapping.IncludeInSubscription {
				// A hidden node is never a reserve: publishing it here would leak
				// the address the operator explicitly removed from the subscription.
				continue
			}
			addr := strings.TrimSpace(row.Mapping.PublishedAddress)
			if addr == "" {
				addr = s.SubService.extractNodeHost(row.Node.Address)
			}
			if addr == "" {
				continue
			}
			port := row.Mapping.PublishedPort
			if port <= 0 {
				port = inboundPort
			}
			byNode[row.Node.Id] = AddressPort{
				Address: addr,
				Port:    port,
				Src:     AddrSource{Kind: model.HostKindPlacement, NodeId: row.Node.Id},
			}
		}
		for _, m := range entry.Members {
			if _, ok := bound[m.NodeId]; !ok {
				logger.Warningf("JSON subscription: failover pool %d: node %d has no node binding for inbound %d, reserve address skipped", entry.PoolId, m.NodeId, inbound.Id)
			}
		}
	}
	out := make([]AddressPort, 0, len(entry.Members))
	seen := make(map[int]struct{}, len(entry.Members))
	for _, m := range entry.Members {
		if _, dup := seen[m.NodeId]; dup {
			continue
		}
		seen[m.NodeId] = struct{}{}
		if ap, ok := byNode[m.NodeId]; ok && ap.Address != "" {
			out = append(out, ap)
		}
	}
	return out
}

// failoverObservatoryInterval is the probe cadence of the generated burstObservatory.
// These defaults match the common Xray failover template. Operators can override
// the destination and interval through the subJsonFailover* settings
// (GetSubJsonFailoverProbe).
const (
	failoverObservatoryInterval = "60s"
	failoverObservatoryTimeout  = "10s"
	failoverProbeDestination    = "https://www.gstatic.com/generate_204"
)

// failoverProbeDuration returns v when it is a valid Go/Xray duration (a number
// with a unit, e.g. "60s"), otherwise the built-in fallback. Xray parses the
// observatory interval and timeout with time.ParseDuration; a bare number would
// make the generated config unloadable.
func failoverProbeDuration(v, fallback string) string {
	if v == "" {
		return fallback
	}
	if _, err := time.ParseDuration(v); err != nil {
		return fallback
	}
	return v
}

// buildFailoverConfig renders the single Xray JSON config for one failover pool entry.
// The config contains the balancer as outbound "proxy", the pool's eligible direct
// nodes as "reserve-N-end" outbounds (the "-end" terminator keeps Xray's prefix
// selector matching unambiguous: "reserve-1-end" must not match "reserve-10-end"),
// loopback outbounds "chain-2".."chain-(N+1)", routing.balancers chaining
// "proxy -> reserve-1-end -> ..." and a burstObservatory probing all of them.
// Link subscriptions still contain only the balancer entry (see applyBalancerEntries).
func (s *SubJsonService) buildFailoverConfig(inbound *model.Inbound, client model.Client, entry service.BalancerFailoverEntry, reserves []AddressPort, baseStream map[string]any, ownFM map[string]any, remark string, warned map[int]struct{}) json_util.RawMessage {
	if inbound == nil || strings.TrimSpace(entry.Address) == "" {
		return nil
	}
	streamCopy := cloneJSONMap(baseStream)
	if notes := s.applyFinalmaskDefaults(streamCopy, inbound, ownFM); len(notes) > 0 && warned != nil {
		if _, seen := warned[inbound.Id]; !seen {
			warned[inbound.Id] = struct{}{}
			logger.Warningf("JSON subscription: inbound %d (%s): %s", inbound.Id, inbound.Tag, strings.Join(notes, "; "))
		}
	}
	streamSettings, _ := json.MarshalIndent(streamCopy, "", "  ")

	primary := *inbound
	primary.Listen = entry.Address
	primary.Port = entry.Port
	proxyRaw := s.genProtocolOutbound(&primary, streamSettings, cloneJSONMap(streamCopy), client)
	if len(proxyRaw) == 0 {
		return nil
	}
	proxyRaw = retagJSONOutbound(proxyRaw, "proxy")
	outbounds := []json_util.RawMessage{proxyRaw}

	reserveTags := make([]string, 0, len(reserves))
	for _, r := range reserves {
		ib := *inbound
		ib.Listen = r.Address
		ib.Port = r.Port
		raw := s.genProtocolOutbound(&ib, streamSettings, cloneJSONMap(streamCopy), client)
		if len(raw) == 0 {
			continue
		}
		tag := fmt.Sprintf("reserve-%d-end", len(reserveTags)+1)
		outbounds = append(outbounds, retagJSONOutbound(raw, tag))
		reserveTags = append(reserveTags, tag)
	}

	var loopbacks []json_util.RawMessage
	var balancers []any
	var chainRules []any
	if len(reserveTags) > 0 {
		for i, tag := range reserveTags {
			chainTag := fmt.Sprintf("chain-%d", i+2)
			inboundTag := chainTag + "-in"
			lb, _ := json.Marshal(map[string]any{
				"tag":      chainTag,
				"protocol": "loopback",
				"settings": map[string]any{"inboundTag": inboundTag},
			})
			loopbacks = append(loopbacks, lb)
			balTag := fmt.Sprintf("se-chain-%d", i+2)
			bal := map[string]any{
				"tag":      balTag,
				"selector": []string{tag},
				"strategy": map[string]any{"type": "random"},
			}
			if i+1 < len(reserveTags) {
				bal["fallbackTag"] = fmt.Sprintf("chain-%d", i+3)
			}
			balancers = append(balancers, bal)
			chainRules = append(chainRules, map[string]any{
				"type":        "field",
				"inboundTag":  []string{inboundTag},
				"balancerTag": balTag,
			})
		}
		balancers = append([]any{map[string]any{
			"tag":         "se-auto",
			"selector":    []string{"proxy"},
			"strategy":    map[string]any{"type": "random"},
			"fallbackTag": "chain-2",
		}}, balancers...)
	}
	outbounds = append(outbounds, loopbacks...)
	outbounds = append(outbounds, s.defaultOutbounds...)

	newConfigJson := make(map[string]any, len(s.configJson)+3)
	maps.Copy(newConfigJson, s.configJson)
	newConfigJson["outbounds"] = outbounds
	newConfigJson["remarks"] = remark

	if len(reserveTags) > 0 {
		routing := cloneJSONMap(s.asMap(newConfigJson["routing"]))
		rules := make([]any, 0, len(chainRules)+4)
		rules = append(rules, chainRules...)
		if existing, ok := routing["rules"].([]any); ok {
			for _, rr := range existing {
				if rm, ok := rr.(map[string]any); ok {
					if tag, _ := rm["outboundTag"].(string); tag == "proxy" {
						delete(rm, "outboundTag")
						rm["balancerTag"] = "se-auto"
					}
				}
				rules = append(rules, rr)
			}
		}
		routing["rules"] = rules
		routing["balancers"] = balancers
		newConfigJson["routing"] = routing

		subjects := make([]string, 0, 1+len(reserveTags))
		subjects = append(subjects, "proxy")
		subjects = append(subjects, reserveTags...)
		probeDest, probeInterval, probeTimeout := failoverProbeDestination, failoverObservatoryInterval, failoverObservatoryTimeout
		if s.SubService != nil && database.GetDB() != nil {
			if d, i, t := s.SubService.settingService.GetSubJsonFailoverProbe(); d != "" || i != "" || t != "" {
				if d != "" {
					probeDest = d
				}
				// Xray parses interval/timeout with time.ParseDuration: a stored value
				// without a unit must never reach the generated config (the settings
				// save path rejects it too, this is a last line of defense).
				probeInterval = failoverProbeDuration(i, probeInterval)
				probeTimeout = failoverProbeDuration(t, probeTimeout)
			}
		}
		newConfigJson["burstObservatory"] = map[string]any{
			"subjectSelector": subjects,
			"pingConfig": map[string]any{
				"destination": probeDest,
				"httpMethod":  "HEAD",
				"interval":    probeInterval,
				"sampling":    1,
				"timeout":     probeTimeout,
			},
		}
	}

	rawCfg, err := json.MarshalIndent(newConfigJson, "", "  ")
	if err != nil {
		return nil
	}
	return rawCfg
}

// asMap returns v as a map[string]any, or nil when v is not an object.
func (s *SubJsonService) asMap(v any) map[string]any {
	if m, ok := v.(map[string]any); ok {
		return m
	}
	return nil
}

// finalMaskTemplateProtocols lists inbound protocols whose JSON-subscription
// outbound can carry streamSettings.finalmask. Mixed (socks) and sidecar
// protocols (Telemt, AmneziaWG) keep their stream settings untouched.
var finalMaskTemplateProtocols = map[model.Protocol]struct{}{
	model.VLESS:       {},
	model.VMESS:       {},
	model.Trojan:      {},
	model.Shadowsocks: {},
	model.Hysteria:    {},
	model.Hysteria2:   {},
}

// applyFinalmaskDefaults overlays the "default masks" slot under the inbound's
// own finalmask (own wins per side, quicParams deep-merge with own keys first)
// for one outbound stream. The stream carries the effective transport after
// forceTls, so the slot policy and the transport gate are evaluated against the
// settings that will actually be emitted.
//
// Only client-transparent masks are taken from the slot (fragment on tcp,
// udphop on udp; quicParams only on the xhttp h3 QUIC path), see
// finalmask.TemplateSlotView. The merge result is normalized again (legacy
// element-level password, legacy fragment ranges, quicParams sanitizing), which
// is idempotent for an already normalized inbound. The JSON subscription is a
// client config, so client-only masks are kept and ServerView is not applied.
// Returns operator notes for the caller to aggregate and log.
func (s *SubJsonService) applyFinalmaskDefaults(stream map[string]any, inbound *model.Inbound, own map[string]any) []string {
	if inbound == nil || !finalmask.HasContent(s.finalMaskDefaults) {
		return nil
	}
	protocol := model.NormalizeProtocol(inbound.Protocol)
	if _, ok := finalMaskTemplateProtocols[protocol]; !ok {
		return nil
	}
	var notes []string
	// resetOwn keeps every externalProxy iteration deterministic: the stream map
	// is reused by the loop, so a previous (different) effective transport must
	// not leave its filtered masks behind.
	resetOwn := func() {
		if finalmask.HasContent(own) {
			stream["finalmask"] = own
			return
		}
		delete(stream, "finalmask")
	}
	view, droppedTypes := finalmask.TemplateSlotView(s.finalMaskDefaults, stream)
	if len(droppedTypes) > 0 {
		notes = append(notes, "default masks not applied (the peer must speak the same mask): "+
			strings.Join(droppedTypes, ", "))
	}
	if !finalmask.HasContent(view) {
		resetOwn()
		return notes
	}
	merged := finalmask.MergeTemplate(own, view)
	merged = finalmask.NormalizeFinalmask(merged, false)
	if !finalmask.HasContent(merged) {
		resetOwn()
		return notes
	}
	filtered, droppedSides := finalmask.WithoutForbiddenSides(string(protocol), stream, merged)
	if len(droppedSides) > 0 {
		notes = append(notes, "default masks sides dropped for transport "+
			fmt.Sprintf("%q: %s", finalmask.StreamNetwork(stream), strings.Join(droppedSides, ", ")))
	}
	if !finalmask.HasContent(filtered) {
		resetOwn()
		return notes
	}
	stream["finalmask"] = filtered
	return notes
}

// effectivePassword resolves ClientEntity password or falls back to inbound settings (see SubService.passwordForSubLink).
func (s *SubJsonService) effectivePassword(inbound *model.Inbound, client model.Client) string {
	if p := strings.TrimSpace(client.Password); p != "" {
		return p
	}
	if s.SubService == nil || inbound == nil {
		return ""
	}
	return s.SubService.passwordForSubLink(inbound, &model.ClientEntity{Name: client.Email, Password: client.Password})
}

// genMixed builds an Xray SOCKS outbound to a remote Mixed inbound (HTTP+SOCKS on one port).
func (s *SubJsonService) genMixed(inbound *model.Inbound, streamSettings json_util.RawMessage, client model.Client) json_util.RawMessage {
	pass := s.effectivePassword(inbound, client)
	if pass == "" {
		return nil
	}
	user := mixedProxyUserFromEmail(client.Email)
	outbound := Outbound{
		Protocol:       "socks",
		Tag:            "proxy",
		StreamSettings: streamSettings,
		Settings:       map[string]any{"address": inbound.Listen, "port": inbound.Port, "user": user, "pass": pass, "level": 8},
	}
	if s.mux != "" {
		outbound.Mux = json_util.RawMessage(s.mux)
	}
	result, _ := json.MarshalIndent(outbound, "", "  ")
	return result
}

func (s *SubJsonService) streamData(stream string) map[string]any {
	streamSettings := parseInboundStreamSettings(stream)
	security, _ := streamSettings["security"].(string)
	if security == "reality" {
		if rs, ok := streamSettings["realitySettings"].(map[string]any); ok {
			streamSettings["realitySettings"] = s.realityData(rs)
		}
	}
	delete(streamSettings, "sockopt")
	if xh, ok := streamSettings["xhttpSettings"].(map[string]any); ok {
		delete(xh, "shareHeaders")
	}

	if s.fragment != "" {
		streamSettings["sockopt"] = json_util.RawMessage(`{"dialerProxy": "fragment", "tcpKeepAliveIdle": 100, "tcpMptcp": true, "penetrate": true}`)
	}

	// remove proxy protocol
	network, _ := streamSettings["network"].(string)
	switch network {
	case "tcp":
		streamSettings["tcpSettings"] = s.removeAcceptProxy(streamSettings["tcpSettings"])
	case "ws":
		streamSettings["wsSettings"] = s.removeAcceptProxy(streamSettings["wsSettings"])
	case "httpupgrade":
		streamSettings["httpupgradeSettings"] = s.removeAcceptProxy(streamSettings["httpupgradeSettings"])
	}
	// Client-side finalmask view: legacy fragment ranges are expanded, udphop is
	// moved to the end and server-only masks (filter) are dropped.
	return service.NormalizeFinalmask(streamSettings, false)
}

func (s *SubJsonService) removeAcceptProxy(setting any) map[string]any {
	netSettings, ok := setting.(map[string]any)
	if ok {
		delete(netSettings, "acceptProxyProtocol")
	}
	return netSettings
}

func (s *SubJsonService) tlsData(tData map[string]any) map[string]any {
	if tData == nil {
		return map[string]any{}
	}
	// Copy panel inbound tlsSettings into client outbound form; Xray >= 2026-06-01 rejects allowInsecure.
	return xray.SanitizeClientTLSSettings(tData)
}

func (s *SubJsonService) realityData(rData map[string]any) map[string]any {
	rltyData := make(map[string]any, 1)
	rltyClientSettings, _ := rData["settings"].(map[string]any)

	rltyData["show"] = false
	rltyData["publicKey"] = rltyClientSettings["publicKey"]
	rltyData["fingerprint"] = rltyClientSettings["fingerprint"]
	rltyData["mldsa65Verify"] = rltyClientSettings["mldsa65Verify"]

	// Set random data
	rltyData["spiderX"] = "/" + random.Seq(15)
	shortIds, ok := rData["shortIds"].([]any)
	if ok && len(shortIds) > 0 {
		rltyData["shortId"] = shortIds[random.Num(len(shortIds))].(string)
	} else {
		rltyData["shortId"] = ""
	}
	serverNames, ok := rData["serverNames"].([]any)
	if ok && len(serverNames) > 0 {
		rltyData["serverName"] = serverNames[random.Num(len(serverNames))].(string)
	} else {
		rltyData["serverName"] = ""
	}

	return rltyData
}

func (s *SubJsonService) genVnext(inbound *model.Inbound, streamSettings json_util.RawMessage, client model.Client) json_util.RawMessage {
	outbound := Outbound{}
	outbound.Protocol = string(inbound.Protocol)
	outbound.Tag = "proxy"
	if s.mux != "" {
		outbound.Mux = json_util.RawMessage(s.mux)
	}
	outbound.StreamSettings = streamSettings
	outbound.Settings = map[string]any{
		"address": inbound.Listen, "port": inbound.Port, "id": client.ID, "email": client.Email, "security": client.Security,
	}

	if native := xray.NativeMultiplex(outbound.Mux); native != nil {
		outbound.Settings["multiplex"] = native
	}
	result, _ := json.MarshalIndent(outbound, "", "  ")
	return result
}

func (s *SubJsonService) genVless(inbound *model.Inbound, streamSettings json_util.RawMessage, client model.Client) json_util.RawMessage {
	outbound := Outbound{}
	outbound.Protocol = string(inbound.Protocol)
	outbound.Tag = "proxy"
	var stream struct{ Network string }
	_ = json.Unmarshal(streamSettings, &stream)
	if stream.Network == "xdrive" {
		var mux map[string]any
		_ = json.Unmarshal([]byte(s.mux), &mux)
		if mux == nil {
			mux = make(map[string]any)
		}
		mux["enabled"] = true
		for _, k := range []string{"concurrency", "xudpConcurrency"} {
			if v, ok := mux[k].(float64); ok && v < 0 {
				delete(mux, k)
			}
		}
		if mux["xudpProxyUDP443"] == "skip" {
			delete(mux, "xudpProxyUDP443")
		}
		outbound.Mux, _ = json.Marshal(mux)
	} else if s.mux != "" {
		outbound.Mux = json_util.RawMessage(s.mux)
	}
	outbound.StreamSettings = streamSettings
	settings := make(map[string]any)
	settings["address"] = inbound.Listen
	settings["port"] = inbound.Port
	settings["id"] = client.ID
	if flow := service.VLESSEffectiveFlow(inbound.Settings, inbound.StreamSettings, inbound.Protocol); flow != "" {
		settings["flow"] = flow
	}

	// Add encryption for VLESS outbound from inbound settings
	var inboundSettings map[string]any
	json.Unmarshal([]byte(inbound.Settings), &inboundSettings)
	if encryption, ok := inboundSettings["encryption"].(string); ok {
		settings["encryption"] = encryption
	}

	outbound.Settings = settings
	if native := xray.NativeMultiplex(outbound.Mux); native != nil {
		outbound.Settings["multiplex"] = native
	}
	result, _ := json.MarshalIndent(outbound, "", "  ")
	return result
}

func (s *SubJsonService) genServer(inbound *model.Inbound, streamSettings json_util.RawMessage, client model.Client) json_util.RawMessage {
	outbound := Outbound{}

	secret := s.effectivePassword(inbound, client)
	outbound.Settings = map[string]any{"address": inbound.Listen, "port": inbound.Port, "level": 8, "password": secret}
	if model.NormalizeProtocol(inbound.Protocol) == model.Shadowsocks {
		var inboundSettings map[string]any
		json.Unmarshal([]byte(inbound.Settings), &inboundSettings)
		method, _ := inboundSettings["method"].(string)
		outbound.Settings["method"] = method

		// server password in multi-user 2022 protocols
		if strings.HasPrefix(method, "2022") {
			if serverPassword, ok := inboundSettings["password"].(string); ok {
				outbound.Settings["password"] = fmt.Sprintf("%s:%s", serverPassword, secret)
			}
		}
	}

	outbound.Protocol = string(model.NormalizeProtocol(inbound.Protocol))
	outbound.Tag = "proxy"
	if s.mux != "" {
		outbound.Mux = json_util.RawMessage(s.mux)
	}
	outbound.StreamSettings = streamSettings

	result, _ := json.MarshalIndent(outbound, "", "  ")
	return result
}

func (s *SubJsonService) genHy(inbound *model.Inbound, newStream map[string]any, client model.Client) json_util.RawMessage {
	outbound := Outbound{}

	// Xray outbound id is "hysteria"; version 2 comes from settings / hysteriaSettings (same as inbound GenXrayInboundConfig).
	outbound.Protocol = string(model.Hysteria)
	outbound.Tag = "proxy"

	if s.mux != "" {
		outbound.Mux = json_util.RawMessage(s.mux)
	}

	var settings map[string]any
	json.Unmarshal([]byte(inbound.Settings), &settings)
	version, _ := settings["version"].(float64)
	outbound.Settings = map[string]any{
		"version": int(version),
		"address": inbound.Listen,
		"port":    inbound.Port,
	}

	auth := s.effectivePassword(inbound, client)
	if strings.TrimSpace(client.Auth) != "" {
		auth = strings.TrimSpace(client.Auth)
	}

	hyStream, ok := newStream["hysteriaSettings"].(map[string]any)
	if !ok {
		hyStream = map[string]any{}
	}
	// finalmask lives on streamSettings root in Xray, not inside hysteriaSettings (legacy mistake read nested only).
	var preservedFinalmask map[string]any
	if fm, ok := newStream["finalmask"].(map[string]any); ok && len(fm) > 0 {
		preservedFinalmask = fm
	} else if fm, ok := hyStream["finalmask"].(map[string]any); ok && len(fm) > 0 {
		preservedFinalmask = fm
	}
	outHyStream := map[string]any{
		"version": int(version),
		"auth":    auth,
	}
	if udpIdleTimeout, ok := hyStream["udpIdleTimeout"].(float64); ok {
		outHyStream["udpIdleTimeout"] = int(udpIdleTimeout)
	}
	newStream["hysteriaSettings"] = outHyStream
	if preservedFinalmask != nil {
		newStream["finalmask"] = preservedFinalmask
	}

	newStream["network"] = "hysteria"
	newStream["security"] = "tls"
	if tls, ok := newStream["tlsSettings"].(map[string]any); ok {
		newStream["tlsSettings"] = s.tlsData(tls)
	}

	outbound.StreamSettings, _ = json.MarshalIndent(newStream, "", "  ")

	result, _ := json.MarshalIndent(outbound, "", "  ")
	return result
}

type Outbound struct {
	Protocol       string               `json:"protocol"`
	Tag            string               `json:"tag"`
	StreamSettings json_util.RawMessage `json:"streamSettings"`
	Mux            json_util.RawMessage `json:"mux,omitempty"`
	Settings       map[string]any       `json:"settings,omitempty"`
}

// Build the client transport from an allowlist. Server certificate paths,
// inline private keys and other clients must never enter a subscription.
func (s *SubJsonService) genMasque(ib *model.Inbound, stream map[string]any, c model.Client) json_util.RawMessage {
	if c.Email == "" || c.Password == "" || stream["security"] != "tls" {
		return nil
	}
	ms, _ := stream["masqueSettings"].(map[string]any)
	path, _ := ms["path"].(string)
	clientStream, _ := json.Marshal(map[string]any{
		"network": "masque", "security": "tls", "tlsSettings": map[string]any{"alpn": []string{"h3"}, "serverName": ib.Listen},
		"masqueSettings": map[string]any{"path": path, "user": c.Email, "pass": c.Password},
	})
	result, _ := json.Marshal(Outbound{Protocol: "masque", Tag: "proxy", Settings: map[string]any{"address": ib.Listen, "port": ib.Port}, StreamSettings: clientStream})
	return result
}
