package service

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/konstpic/sharx-code/v2/database"
	"github.com/konstpic/sharx-code/v2/database/model"
	"gorm.io/gorm"
)

// A pool's access scope follows its inbound, even though balancers themselves are global.
func assistantOwnedPool(db *gorm.DB, owner, id int) *gorm.DB {
	return db.Model(&model.BalancerPool{}).Where("id = ? AND inbound_id IN (?)", id, db.Model(&model.Inbound{}).Select("id").Where("user_id = ?", owner))
}

func assistantExists(owner int, kind string, id int) error {
	spec, ok := assistantResources[kind]
	if !ok || id <= 0 {
		return fmt.Errorf("Invalid reference: %s #%d", kind, id)
	}
	q := database.GetDB().Model(spec.model).Where("id = ?", id)
	if spec.owned {
		q = q.Where("user_id = ?", owner)
	}
	var n int64
	if err := q.Count(&n).Error; err != nil {
		return err
	}
	if n != 1 {
		return fmt.Errorf("%s #%d does not exist", kind, id)
	}
	return nil
}
func assistantInspect(owner int, kind string, id int) (any, error) {
	if err := assistantExists(owner, kind, id); err != nil {
		return nil, err
	}
	switch kind {
	case "nodes":
		n, e := (&NodeService{}).GetNode(id)
		if e != nil {
			return nil, e
		}
		health, err := (&NodeService{}).GetNodePublicHealth(n)
		if err != nil {
			return nil, errors.New("Node health check unavailable")
		}
		if health.Service == "" && health.XrayVersion == "" {
			return map[string]any{"status": health.Status}, nil
		}
		return health, nil
	case "balancers":
		v, e := (&BalancerService{}).Refresh(id)
		if e != nil {
			return nil, e
		}
		if v == nil {
			return nil, errors.New("No agent response")
		}
		pools := make([]map[string]any, 0, len(v.Pools))
		for _, p := range v.Pools {
			pools = append(pools, map[string]any{"id": p.ID, "port": p.Port, "listening": p.Listening, "members": len(p.Members)})
		}
		return map[string]any{"running": v.Running, "engine": v.Engine, "pools": pools}, nil
	case "bundles":
		b, e := (&BundleService{}).Get(id)
		if e != nil {
			return nil, e
		}
		var ids []int
		for _, h := range b.Hosts {
			ids = append(ids, h.HostId)
		}
		return map[string]any{"hostIds": ids}, nil
	case "hosts":
		h, e := (&HostService{}).GetHost(id)
		if e != nil {
			return nil, e
		}
		ids := h.InboundIds
		if h.InboundId != nil {
			ids = []int{*h.InboundId}
		}
		return map[string]any{"inboundIds": ids, "address": h.Address, "port": h.Port}, nil
	case "inbounds":
		return assistantInboundEvidence(owner, id)
	case "clients":
		ids, e := (&ClientService{}).GetInboundIdsForClient(id)
		if e != nil {
			return nil, e
		}
		var client model.ClientEntity
		if err := database.GetDB().Select("group_id", "enable", "expiry_time", "up", "down", "all_time", "total_gb", "hwid_enabled", "max_hwid", "ip_limit_enabled", "max_ips").Where("user_id = ? AND id = ?", owner, id).Take(&client).Error; err != nil {
			return nil, err
		}
		return map[string]any{"uploadBytes": client.Up, "downloadBytes": client.Down, "allTimeBytes": client.AllTime, "trafficLimitGB": client.TotalGB, "hwidEnabled": client.HWIDEnabled, "maxHwid": client.MaxHWID, "ipLimitEnabled": client.IPLimitEnabled, "maxIPs": client.MaxIPs, "inboundIds": ids, "groupId": client.GroupId, "enabled": client.Enable, "expiry": formatClientExpiration(client.ExpiryTime)}, nil
	case "groups":
		g, err := (&ClientGroupService{}).GetGroup(id, owner)
		if err != nil {
			return nil, err
		}
		return map[string]any{"clientCount": g.ClientCount}, nil
	case "profiles":
		p, err := (&XrayCoreConfigProfileService{}).GetProfile(id)
		if err != nil {
			return nil, err
		}
		out := map[string]any{"default": p.IsDefault}
		on, err := (&SettingService{}).GetMultiNodeMode()
		if err != nil {
			return nil, err
		}
		if on {
			out["nodeIds"] = p.NodeIds
		}
		return out, nil
	case "geofiles":
		var file model.GeofileAsset
		err := database.GetDB().Select("size_bytes", "is_active", "sha256", "file_type").Where("user_id = ? AND id = ?", owner, id).Take(&file).Error
		return map[string]any{"sizeBytes": file.SizeBytes, "active": file.IsActive, "fileType": file.FileType, "storedSha256": file.Sha256}, err
	case "outbounds":
		var out model.Outbound
		err := database.GetDB().Select("enable", "core_config_profile_id", "tag", "protocol").Where("user_id = ? AND id = ?", owner, id).Take(&out).Error
		return map[string]any{"enabled": out.Enable, "profileId": out.CoreConfigProfileId, "outboundTag": out.Tag, "protocol": out.Protocol}, err
	case "pools":
		var p model.BalancerPool
		if e := database.GetDB().First(&p, id).Error; e != nil {
			return nil, e
		}
		return map[string]any{"balancerId": p.BalancerId, "inboundId": p.InboundId, "automaticMembers": p.AutoMembers, "port": p.ListenPort, "algorithm": p.Algorithm, "weightMode": p.WeightMode, "subMode": p.SubMode, "subEnabled": p.SubEnabled, "healthCheck": p.HealthCheck, "proxyProtocol": p.ProxyProtocol, "enabled": p.Enable}, nil
	}
	return nil, errors.New("Unsupported inspection")
}

// A reference of zero means the last object of that type created by this plan.
var assistantTools = map[string]struct{ fields, creates string }{
	"add_routing_rule":      {"routingScope profileId position domains ips protocols outboundTag balancerTag apply", ""},
	"set_client_enabled":    {"clientId value", ""},
	"set_client_hwid_limit": {"clientId value", ""},
	"set_client_ip_limit":   {"clientId value", ""},
	"set_client_expiry":     {"clientId value", ""},
	"rename_bundle":         {"bundleId name", ""},
	"add_bundle_host":       {"bundleId hostId", ""},
	"remove_bundle_host":    {"bundleId hostId", ""},
	"set_subpage_qr":        {"value before", ""},
	"set_mesh_interval":     {"before value", ""},
	"set_setting":           {"setting value before", ""},
	"create_empty_org":      {"name", ""},
	"create_empty_role":     {"name", ""},
	"set_group_description": {"groupId value", ""},
	"create_group":          {"name", "groups"},
	"assign_group":          {"clientId groupId", ""},
	"clone_profile":         {"profileId name", "profiles"},
	"assign_profile_node":   {"profileId nodeId", ""},
	"rename_node":           {"nodeId name before", ""},
	"manage_node_core":      {"nodeId core action", ""},
	"register_worker":       {"name", "nodes"},
	"create_inbound":        {"name protocol port nodeId security serverName address", "inbounds"},
	"create_client":         {"name inboundId bundleId", "clients"},
	"create_host":           {"name address inboundId port", "hosts"},
	"create_bundle":         {"name hostIds", "bundles"},
	"assign_bundle":         {"bundleId clientId", ""},
	"convert_bundles":       {"", ""},
	"set_core_parameter":    {"inboundId setting value before", ""},
	"rename_outbound":       {"outboundId name", ""},
	"apply_geo_revision":    {"geoId", ""},
	"set_pool_subscription": {"poolId subEnabled", ""},
	"create_pool":           {"balancerId inboundId port algorithm weightMode subMode proxyProtocol healthCheck subEnabled", "pools"},
	"apply_balancer":        {"balancerId", ""},
	"check_node":            {"nodeId", ""},
	"check_balancer":        {"balancerId", ""},
	"verify_proxy":          {"inboundId clientId nodeId", ""},
	"measure_tunnel":        {"inboundId clientId nodeId purpose attemptCount intervalMs", ""},
	"show_subscription":     {"clientId", ""},
}

var assistantClientName = regexp.MustCompile(`^[a-zA-Z0-9][a-zA-Z0-9_.@-]{0,62}$`)
var assistantDomain = regexp.MustCompile(`^[A-Za-z0-9](?:[A-Za-z0-9-]{0,61}[A-Za-z0-9])?(?:\.[A-Za-z0-9](?:[A-Za-z0-9-]{0,61}[A-Za-z0-9])?)*$`)

// A newly provisioned connection always includes a traffic check in the proposed actions.
func withAssistantChecks(steps []AssistantStep) []AssistantStep {
	var out []AssistantStep
	newInbound := false
	for index, s := range steps {
		out = append(out, s)
		if s.Tool == "create_inbound" {
			newInbound = true
		}
		if s.Tool == "create_client" && s.InboundID == 0 && s.BundleID == 0 && newInbound {
			found := false
			for _, later := range steps[index+1:] {
				if later.Tool == "create_inbound" || later.Tool == "create_client" {
					break
				}
				if later.Tool == "verify_proxy" && later.ClientID == 0 && later.InboundID == 0 {
					found = true
					break
				}
			}
			if !found {
				out = append(out, AssistantStep{Tool: "verify_proxy"})
			}
		}
	}
	return out
}

func validateAssistantPlan(owner int, snap assistantInventory, steps []AssistantStep) error {
	if len(steps) < 1 || len(steps) > 12 {
		return errors.New("A plan must contain 1–12 actions")
	}
	created := map[string]bool{}
	ref := func(kind string, id int) error {
		if id == 0 && created[kind] {
			return nil
		}
		return assistantExists(owner, kind, id)
	}
	routingPreviews := map[int]string{}
	for i, s := range steps {
		tool, ok := assistantTools[s.Tool]
		if !ok {
			return fmt.Errorf("Unsupported action %q", s.Tool)
		}
		data, _ := json.Marshal(s)
		var fields map[string]any
		_ = json.Unmarshal(data, &fields)
		for k := range fields {
			if k != "tool" && !slices.Contains(strings.Fields(tool.fields), k) {
				return fmt.Errorf("Unexpected %s for %s", k, s.Tool)
			}
		}
		if strings.Contains(tool.fields, "name") && (strings.TrimSpace(s.Name) == "" || len(s.Name) > 100 || strings.ContainsAny(s.Name, "\r\n\t")) {
			return errors.New("Provide a short name")
		}
		if s.Port < 0 || s.Port > 65535 {
			return errors.New("Port is outside 1–65535")
		}
		if !snap.Multi && assistantNeedsWorkers(s) {
			return errAssistantNodeMode
		}
		var err error
		switch s.Tool {
		case "register_worker":
			if !s.preparedWorker {
				return errors.New("Registration requires an explicitly selected prepared worker")
			}
		case "show_subscription":
			err = ref("clients", s.ClientID)
		case "add_routing_rule":
			routingPreviews[s.ProfileID], err = previewAssistantRouting(owner, snap.Multi, &steps[i], routingPreviews[s.ProfileID])
		case "set_client_hwid_limit", "set_client_ip_limit":
			if _, e := assistantClientLimit(s.Value); e != nil {
				return e
			}
			err = ref("clients", s.ClientID)
		case "set_client_enabled", "set_client_expiry":
			if _, err := clientAccessValue(s); err != nil {
				return err
			}
			err = ref("clients", s.ClientID)
		case "rename_bundle", "add_bundle_host", "remove_bundle_host":
			if !snap.Bundles {
				return errors.New("Packages are disabled")
			}
			if err = ref("bundles", s.BundleID); err == nil && s.Tool != "rename_bundle" {
				err = ref("hosts", s.HostID)
			}
		case "assign_group":
			if err = ref("clients", s.ClientID); err == nil {
				err = ref("groups", s.GroupID)
			}
		case "clone_profile":
			err = ref("profiles", s.ProfileID)
		case "assign_profile_node":
			if err = ref("profiles", s.ProfileID); err == nil {
				err = ref("nodes", s.NodeID)
			}
		case "rename_node":
			err = prepareAssistantNodeName(&steps[i])
		case "manage_node_core":
			if _, ok := assistantWorkerCores[s.Core]; !ok || (s.Action != "stop" && s.Action != "restart") {
				return errors.New("Choose Xray, Telemt or AmneziaWG and a stop or restart action")
			}
			err = ref("nodes", s.NodeID)
		case "set_subpage_qr":
			err = prepareSubpageQR(&steps[i])
		case "set_mesh_interval":
			if _, err = meshInterval(s.Value); err == nil {
				var cfg MeshSettings
				cfg, err = MeshConfig()
				steps[i].Before = fmt.Sprint(cfg.Interval)
			}
		case "set_setting":
			spec, ok := panelSettings[s.Setting]
			if !ok || !spec.valid(s.Value) {
				return errors.New("Invalid setting or value")
			}
			if s.Setting == "multiNodeMode" {
				snap.Multi = s.Value == "true"
			}
		case "create_empty_org":
			_, err = cleanName(s.Name, 100, "organization name")
		case "create_empty_role":
			_, _, _, err = (&RBACService{}).normalizeRole(RoleInput{Name: s.Name})
		case "set_group_description":
			err = previewAssistantGroupDescription(owner, &steps[i])
		case "create_group":
			if len(s.Name) > 30 {
				return errors.New("Group name exceeds 30 characters")
			}
		case "create_inbound":
			if err := validateAssistantInboundTransport(s); err != nil {
				return err
			}
			if snap.Multi {
				err = ref("nodes", s.NodeID)
			} else if s.NodeID != 0 {
				return errors.New("This panel runs in standalone mode; remote deployment requires multi-node mode")
			}
			if s.Address != "" && !s.preparedWorker {
				return errors.New("Unverified published worker address")
			}
			if err == nil && !(s.NodeID == 0 && created["nodes"]) {
				err = assistantPort(s)
			}
		case "create_client":
			if !assistantClientName.MatchString(SuggestClientName(s.Name)) {
				return errors.New("Use a client name that can be represented as a panel username")
			}
			if s.BundleID != 0 || (created["bundles"] && s.InboundID == 0) {
				if s.InboundID != 0 || !snap.Bundles {
					return errors.New("Choose one bundle on a panel with bundles enabled")
				}
				err = ref("bundles", s.BundleID)
			} else {
				err = ref("inbounds", s.InboundID)
			}
		case "create_host":
			if len(s.Address) > 253 || (net.ParseIP(s.Address) == nil && !assistantDomain.MatchString(s.Address)) {
				return errors.New("Provide a valid host address")
			}
			err = ref("inbounds", s.InboundID)
		case "convert_bundles":
			if snap.Bundles {
				return errors.New("The package scheme is already enabled")
			}
			snap.Bundles = true
		case "create_bundle":
			if !snap.Bundles {
				return errors.New("Enable packages in panel settings first")
			}
			if len(s.HostIDs) == 0 || len(s.HostIDs) > 24 {
				return errors.New("Choose 1–24 hosts")
			}
			for _, id := range s.HostIDs {
				if err = ref("hosts", id); err != nil {
					break
				}
			}
		case "check_node":
			err = ref("nodes", s.NodeID)
		case "check_balancer", "apply_balancer":
			err = ref("balancers", s.BalancerID)
		case "assign_bundle":
			if !snap.Bundles {
				return errors.New("Packages are disabled")
			}
			if err = ref("bundles", s.BundleID); err == nil {
				err = ref("clients", s.ClientID)
			}
		case "set_core_parameter":
			err = assistantCoreFieldPreview(context.Background(), owner, &steps[i])
		case "rename_outbound":
			err = assistantExists(owner, "outbounds", s.OutboundID)
		case "apply_geo_revision":
			err = assistantExists(owner, "geofiles", s.GeoID)
		case "set_pool_subscription":
			if s.SubEnabled == nil || s.PoolID <= 0 {
				return errors.New("Choose an existing pool and its subscription state")
			}
			var n int64
			if err = assistantOwnedPool(database.GetDB(), owner, s.PoolID).Count(&n).Error; err == nil && n != 1 {
				err = errors.New("Pool does not exist for this administrator")
			}
		case "create_pool":
			if (s.Algorithm != "" && s.Algorithm != normalizePoolAlgo(s.Algorithm)) ||
				(s.WeightMode != "" && s.WeightMode != normalizeWeightMode(s.WeightMode)) ||
				(s.SubMode != "" && s.SubMode != model.NormalizeBalancerSubMode(s.SubMode)) {
				return errors.New("Unknown pool algorithm, weight mode or subscription mode")
			}
			if err = ref("balancers", s.BalancerID); err == nil {
				err = ref("inbounds", s.InboundID)
			}
		case "measure_tunnel", "verify_proxy":
			if s.Tool == "measure_tunnel" && !validMeasurementStep(s) {
				return errors.New("Choose a tunnel measurement series through the panel")
			}
			if err = ref("inbounds", s.InboundID); err == nil {
				err = ref("clients", s.ClientID)
			}
			if err == nil && s.NodeID != 0 {
				err = ref("nodes", s.NodeID)
			}
		}
		if err != nil {
			return err
		}
		if tool.creates != "" {
			created[tool.creates] = true
		}
	}
	return nil
}
func assistantPort(s AssistantStep) error {
	if s.NodeID > 0 {
		node, err := (&NodeService{}).GetNode(s.NodeID)
		if err != nil {
			return err
		}
		if !node.Enable {
			return errors.New("Choose an enabled worker for this inbound")
		}
		return (&NodeService{}).CheckInboundPortConflictOnNodes(s.Port, "0.0.0.0", s.Protocol, []int{s.NodeID}, 0)
	}
	used, err := (&InboundService{}).checkPortExist("0.0.0.0", s.Port, model.Protocol(s.Protocol), 0)
	if err != nil {
		return err
	}
	if used {
		return fmt.Errorf("Port %d is already configured", s.Port)
	}
	l, err := net.Listen("tcp4", fmt.Sprintf("0.0.0.0:%d", s.Port))
	if err != nil {
		return fmt.Errorf("Cannot bind TCP port %d", s.Port)
	}
	return l.Close()
}

func (a *Assistant) Step(ctx context.Context, actor int, id string, index int) (AssistantResult, bool, error) {
	ctx, done, err := a.beginWork(ctx, true, actor, id, index)
	if err != nil {
		return AssistantResult{}, false, err
	}
	defer done()
	a.mu.Lock()
	p := a.plans[id]
	a.mu.Unlock()
	if p == nil || p.actor != actor || time.Now().After(p.expires) {
		return AssistantResult{}, false, errors.New("Plan expired or unavailable")
	}
	if index < 0 || index >= len(p.Steps) || index > len(p.Results) {
		return AssistantResult{}, false, errors.New("Invalid step index")
	}
	if index < len(p.Results) {
		return p.Results[index], false, nil
	}
	if index > 0 && p.Results[index-1].Error {
		return AssistantResult{}, false, errors.New("Previous step failed")
	}
	s := p.Steps[index]
	last := func(kind string, id int) int {
		if id != 0 {
			return id
		}
		for i := index - 1; i >= 0; i-- {
			if assistantTools[p.Steps[i].Tool].creates == kind {
				return p.Results[i].ID
			}
		}
		return 0
	}
	if (s.Tool == "create_client" && s.InboundID == 0) || s.Tool == "assign_bundle" || s.Tool == "rename_bundle" || s.Tool == "add_bundle_host" || s.Tool == "remove_bundle_host" {
		s.BundleID = last("bundles", s.BundleID)
	}
	if s.BundleID == 0 {
		s.InboundID = last("inbounds", s.InboundID)
	}
	if s.Tool == "verify_proxy" || s.Tool == "create_inbound" || s.Tool == "check_node" {
		s.NodeID = last("nodes", s.NodeID)
	}
	s.ClientID = last("clients", s.ClientID)
	if s.Tool == "assign_group" {
		s.GroupID = last("groups", s.GroupID)
	}
	if s.Tool == "clone_profile" || s.Tool == "assign_profile_node" {
		s.ProfileID = last("profiles", s.ProfileID)
	}
	if s.Tool == "add_bundle_host" || s.Tool == "remove_bundle_host" {
		s.HostID = last("hosts", s.HostID)
	}
	s.HostIDs = slices.Clone(s.HostIDs)
	for i, id := range s.HostIDs {
		s.HostIDs[i] = last("hosts", id)
	}
	result := AssistantResult{Tool: s.Tool}
	if incidentNativeTool(s.Tool) {
		result, err = executeIncidentStep(ctx, p.owner, s, p.Results)
		if err == nil && s.Tool == "summarize_disconnects" && s.offerAWGRepair {
			err = a.offerAWGRepair(ctx, p, s, &result)
		}
	} else if s.Tool == "create_empty_role" || s.Tool == "create_empty_org" {
		result.ID, result.Detail, err = createAssistantAccessObject(ctx, actor, s)
	} else if s.Tool == "add_routing_rule" {
		var principal *Principal
		principal, err = (&RBACService{}).GetPrincipal(actor)
		if err == nil {
			result.ID, result.Detail, err = executeAssistantRoutingAs(ctx, p.owner, s, Actor{Principal: principal})
		}
	} else {
		if s.Tool == "set_setting" || s.Tool == "set_grafana_endpoint" {
			// The operator approving the plan can differ from its resource owner.
			ctx = context.WithValue(ctx, assistantSettingsOperatorKey{}, actor)
		}
		result.ID, result.Detail, err = assistantExecute(ctx, p.owner, s)
	}
	if err != nil {
		result.Error = true
		result.Detail = err.Error()
	}
	a.mu.Lock()
	p.Results = append(p.Results, result)
	a.mu.Unlock()
	return result, true, nil
}

func assistantExecute(ctx context.Context, owner int, s AssistantStep) (int, string, error) {
	ibSvc := InboundService{}
	cs := ClientService{}
	xs := XrayService{}
	if assistantNeedsWorkers(s) {
		on, err := (&SettingService{}).GetMultiNodeMode()
		if err != nil {
			return 0, "", err
		}
		if !on {
			return 0, "", errAssistantNodeMode
		}
	}
	switch s.Tool {
	case "show_subscription":
		enabled, err := (&SettingService{}).GetSubEnable()
		if err != nil {
			return 0, "", err
		}
		if !enabled {
			return 0, "", errAssistantSubDisabled
		}
		// Only return the client ID. The browser reads the private feed from the native client card.
		var available int64
		err = database.GetDB().WithContext(ctx).Model(&model.ClientEntity{}).
			Where("id = ? AND user_id = ? AND sub_id <> ''", s.ClientID, owner).Count(&available).Error
		if err != nil {
			return 0, "", err
		}
		if available != 1 {
			return 0, "", errors.New("Client subscription unavailable")
		}
		return s.ClientID, "", nil
	case "add_routing_rule":
		return executeAssistantRouting(ctx, owner, s)
	case "set_client_hwid_limit", "set_client_ip_limit":
		return setAssistantClientLimit(ctx, owner, s)
	case "set_client_enabled", "set_client_expiry":
		return assistantChangeClientAccess(ctx, owner, s)
	case "rename_bundle", "add_bundle_host", "remove_bundle_host":
		return assistantChangeBundle(ctx, owner, s)
	case "assign_group":
		return assistantAssignGroup(ctx, owner, s)
	case "clone_profile":
		return assistantCloneProfile(owner, s)
	case "assign_profile_node":
		return assistantAssignProfile(owner, s)
	case "rename_node":
		return applyAssistantNodeName(ctx, s)
	case "manage_node_core":
		return assistantManageCore(s)
	case "register_worker":
		if !s.preparedWorker {
			return 0, "", errors.New("Worker registration is unavailable")
		}
		return registerAssistantPreparedWorker(ctx, s.Name)
	case "set_grafana_endpoint":
		return applyGrafanaDraft(ctx, s)
	case "set_subpage_qr":
		return applySubpageQR(ctx, s)
	case "set_mesh_interval":
		return applyAssistantMeshInterval(s)
	case "set_setting":
		return applyAssistantSetting(ctx, s)
	case "set_group_description":
		return applyAssistantGroupDescription(ctx, owner, s)
	case "create_group":
		group := &model.ClientGroup{Name: s.Name}
		svc := ClientGroupService{}
		if err := svc.AddGroup(owner, group); err != nil {
			return 0, "", err
		}
		g, err := svc.GetGroup(group.Id, owner)
		if err != nil {
			return group.Id, "", err
		}
		return g.Id, g.Name, nil
	case "create_inbound":
		mode, e := (&SettingService{}).GetMultiNodeMode()
		if e != nil {
			return 0, "", e
		}
		if mode != (s.NodeID > 0) {
			return 0, "", errors.New("Deployment mode changed. Request a new plan")
		}
		if err := assistantPort(s); err != nil {
			return 0, "", err
		}
		ib, e := assistantNewInbound(owner, s)
		if e != nil {
			return 0, "", e
		}
		ib, restart, e := ibSvc.AddInbound(ib)
		if e != nil {
			return 0, "", e
		}
		if s.NodeID != 0 {
			binding := InboundNodeBindingInput{NodeId: s.NodeID, PublishedAddress: s.Address, PublishedPort: s.publishedPort}
			if e = (&NodeService{}).AssignInboundToNodesWithBindings(ib.Id, []InboundNodeBindingInput{binding}); e != nil {
				_, rollback := ibSvc.DelInbound(ib.Id)
				return ib.Id, "", errors.Join(e, rollback)
			}
			restart = true
		}
		if restart {
			if e = xs.syncWorkerXrayForInbounds([]int{ib.Id}); e != nil {
				return ib.Id, "", fmt.Errorf("Inbound #%d saved; core apply failed: %w", ib.Id, e)
			}
		}
		TriggerHostSync()
		return ib.Id, "saved", nil
	case "create_client":
		c := &model.ClientEntity{Name: SuggestClientName(s.Name), Enable: true}
		if c.Name != s.Name {
			c.Comment = s.Name
		}
		if s.BundleID == 0 {
			if e := assistantExists(owner, "inbounds", s.InboundID); e != nil {
				return 0, "", e
			}
			c.InboundIds = []int{s.InboundID}
		} else if e := assistantExists(owner, "bundles", s.BundleID); e != nil {
			return 0, "", e
		}
		restart, e := cs.AddClient(owner, c)
		if e != nil {
			return 0, "", e
		}
		if s.BundleID > 0 {
			diff, e := (&BundleService{}).SetClientNamedBundles(c.Id, []int{s.BundleID})
			if e != nil {
				return c.Id, "", e
			}
			c.InboundIds = diff.Order
			restart = true
		}
		if restart && len(c.InboundIds) > 0 {
			if e = xs.syncWorkerXrayForInbounds(c.InboundIds); e != nil {
				return c.Id, "", e
			}
		}
		return c.Id, "saved", nil
	case "create_host":
		if e := assistantExists(owner, "inbounds", s.InboundID); e != nil {
			return 0, "", e
		}
		on, e := (&SettingService{}).GetBundlesEnabled()
		if e != nil {
			return 0, "", e
		}
		if on {
			h, e := (&BundleService{}).CreateAddressHost(owner, s.InboundID, HostInput{Name: s.Name, Address: s.Address, Port: s.Port, Enable: true})
			if e != nil {
				return 0, "", e
			}
			return h.Id, "saved", nil
		}
		h := &model.Host{Name: s.Name, Address: s.Address, Port: s.Port, Enable: true, InboundIds: []int{s.InboundID}}
		if e := (&HostService{}).AddHost(owner, h); e != nil {
			return 0, "", e
		}
		return h.Id, "saved", nil
	case "create_bundle":
		on, e := (&SettingService{}).GetBundlesEnabled()
		if e != nil {
			return 0, "", e
		}
		if !on {
			return 0, "", errors.New("Packages are disabled")
		}
		var refs []BundleHostRef
		for _, id := range s.HostIDs {
			refs = append(refs, BundleHostRef{HostId: id})
		}
		b, e := (&BundleService{}).Create(owner, &model.Bundle{Name: s.Name, Enable: true}, refs)
		if e != nil {
			return 0, "", e
		}
		return b.Id, "saved", nil
	case "assign_bundle":
		if on, e := (&SettingService{}).GetBundlesEnabled(); e != nil || !on {
			return 0, "", errors.New("Packages are disabled")
		}
		if e := assistantExists(owner, "clients", s.ClientID); e != nil {
			return 0, "", e
		}
		if e := assistantExists(owner, "bundles", s.BundleID); e != nil {
			return 0, "", e
		}
		diffs, e := (&BundleService{}).AddClients(s.BundleID, []int{s.ClientID})
		if e != nil {
			return 0, "", e
		}
		for _, diff := range diffs {
			if len(diff.Added) > 0 {
				if e = xs.syncWorkerXrayForInbounds(diff.Added); e != nil {
					return s.ClientID, "", e
				}
			}
		}
		return s.ClientID, "applied", nil
	case "convert_bundles":
		_, e := ConvertBundleScheme()
		if e != nil {
			return 0, "", e
		}
		on, e := (&SettingService{}).GetBundlesEnabled()
		if e != nil || !on {
			return 0, "", errors.New("Package conversion could not be verified")
		}
		return 0, "converted", nil
	case "set_core_parameter":
		return setAssistantCoreField(ctx, owner, s)
	case "rename_outbound":
		row := database.GetDB().WithContext(ctx).Model(&model.Outbound{}).Where("user_id = ? AND id = ?", owner, s.OutboundID)
		res := row.Update("remark", s.Name)
		if res.Error != nil {
			return 0, "", res.Error
		}
		if res.RowsAffected != 1 {
			return 0, "", errors.New("Outbound unavailable")
		}
		var out model.Outbound
		if err := database.GetDB().WithContext(ctx).Select("id,remark").Where("user_id = ? AND id = ?", owner, s.OutboundID).First(&out).Error; err != nil {
			return 0, "", err
		}
		if out.Remark != s.Name {
			return 0, "", errors.New("Outbound remark changed concurrently")
		}
		return out.Id, out.Remark, nil
	case "apply_geo_revision":
		result, asset, err := (&ServerService{}).ApplyGeofileAsset(owner, s.GeoID)
		if err != nil {
			return 0, "", errors.New("Stored geo revision could not be applied")
		}
		if !result.LocalOK || len(result.NodeErrors) > 0 {
			return asset.Id, "", fmt.Errorf("Geo deployment incomplete: local=%t, failed nodes=%d", result.LocalOK, len(result.NodeErrors))
		}
		var stored model.GeofileAsset
		if err := database.GetDB().WithContext(ctx).Select("id,sha256,is_active").Where("user_id = ? AND id = ?", owner, asset.Id).First(&stored).Error; err != nil {
			return 0, "", err
		}
		if !stored.IsActive || stored.Sha256 != asset.Sha256 {
			return asset.Id, "", errors.New("Active geo revision changed concurrently")
		}
		return asset.Id, asset.FileType + " · " + stored.Sha256, nil

	case "set_pool_subscription":
		if s.SubEnabled == nil {
			return 0, "", errors.New("Missing pool subscription state")
		}
		db := database.GetDB().WithContext(ctx)
		result := assistantOwnedPool(db, owner, s.PoolID).Updates(map[string]any{"sub_enabled": *s.SubEnabled, "updated_at": time.Now().Unix()})
		if result.Error != nil {
			return 0, "", result.Error
		}
		if result.RowsAffected != 1 {
			return 0, "", errors.New("Pool does not exist for this administrator")
		}
		TriggerHostSync()
		var saved model.BalancerPool
		if err := assistantOwnedPool(db, owner, s.PoolID).Select("id,sub_enabled").Take(&saved).Error; err != nil {
			return 0, "", err
		}
		if saved.SubEnabled != *s.SubEnabled {
			return 0, "", errors.New("Pool publication changed concurrently")
		}
		return saved.Id, fmt.Sprintf("subEnabled=%t", saved.SubEnabled), nil

	case "create_pool":
		if err := assistantExists(owner, "inbounds", s.InboundID); err != nil {
			return 0, "", err
		}
		nodes, e := xs.NodeIDsForInboundIDs([]int{s.InboundID})
		if e != nil {
			return 0, "", e
		}
		if len(nodes) == 0 {
			return 0, "", errors.New("Pool needs an inbound assigned to registered nodes")
		}
		p, e := (&BalancerService{}).SavePool(&model.BalancerPool{BalancerId: s.BalancerID, InboundId: s.InboundID, ListenPort: s.Port, Algorithm: s.Algorithm, WeightMode: s.WeightMode, SubMode: s.SubMode, ProxyProtocol: s.ProxyProtocol != nil && *s.ProxyProtocol, SubEnabled: s.SubEnabled == nil || *s.SubEnabled, AutoMembers: true, HealthCheck: s.HealthCheck == nil || *s.HealthCheck, Enable: true}, nil)
		if e != nil {
			return 0, "", e
		}
		return p.Id, "saved", nil
	case "apply_balancer":
		if e := (&BalancerService{}).Apply(s.BalancerID); e != nil {
			return 0, "", e
		}
		return s.BalancerID, "applied", nil
	case "check_node", "check_balancer":
		kind, id := "nodes", s.NodeID
		if s.Tool == "check_balancer" {
			kind, id = "balancers", s.BalancerID
		}
		v, e := assistantInspect(owner, kind, id)
		if e != nil {
			return id, "", e
		}
		data, _ := json.Marshal(v)
		return id, string(data), nil
	case "measure_tunnel":
		return executeTunnelMeasurement(ctx, owner, s, assistantProbeSeries)
	case "verify_proxy":
		elapsed, err := assistantProbe(ctx, owner, s)
		if err != nil {
			return s.InboundID, "", err
		}
		return s.InboundID, fmt.Sprintf("HTTPS 204 · www.gstatic.com · HTTP round-trip %d ms", elapsed.Milliseconds()), nil
	}
	return 0, "", errors.New("Unsupported action")
}

const assistantSS = "2022-blake3-aes-128-gcm"
