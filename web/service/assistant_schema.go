package service

import (
	"slices"
	"strings"
)

// Small local models also receive a decoding grammar when the provider supports JSON Schema.
func assistantSchema() map[string]any { return assistantSchemaFor(nil) }

func assistantSchemaFor(only []string, allowPrepared ...bool) map[string]any {
	str := map[string]any{"type": "string"}
	num := map[string]any{"type": "integer", "minimum": 0}
	names := func(values ...string) map[string]any { return map[string]any{"type": "string", "enum": values} }
	array := func(items any) map[string]any { return map[string]any{"type": "array", "items": items} }
	obj := func(fields map[string]any, required ...string) map[string]any {
		return map[string]any{"type": "object", "properties": fields, "required": required, "additionalProperties": false}
	}
	toolNames := slices.Clone(only)
	if only == nil {
		for name := range assistantTools {
			toolNames = append(toolNames, name)
		}
	}
	slices.Sort(toolNames)
	resource := names("nodes", "hosts", "balancers", "pools", "inbounds", "clients", "bundles", "groups", "geofiles", "profiles", "outbounds")
	columns := map[string]any{"outboundId": num, "geoId": num, "poolId": num, "hostId": num, "groupId": num, "profileId": num, "core": names("xray", "telemt", "amneziawg"), "action": names("stop", "restart"), "setting": str, "value": str, "before": str, "name": str, "protocol": names("vless", "shadowsocks"), "port": num, "address": str, "inboundId": num, "nodeId": num, "hostIds": array(num), "balancerId": num, "clientId": num, "bundleId": num}
	required := map[string][]string{
		"set_core_parameter": {"inboundId", "setting", "value"},
		"rename_node":        {"nodeId", "name"},
		"rename_outbound":    {"outboundId", "name"}, "apply_geo_revision": {"geoId"},
		"set_pool_subscription": {"poolId", "subEnabled"},
		"register_worker":       {"name"},
		"show_subscription":     {"clientId"},
		"add_routing_rule":      {"routingScope", "position"},
		"set_client_hwid_limit": {"clientId", "value"}, "set_client_ip_limit": {"clientId", "value"}, "set_client_enabled": {"clientId", "value"}, "set_client_expiry": {"clientId", "value"}, "rename_bundle": {"bundleId", "name"}, "add_bundle_host": {"bundleId", "hostId"}, "remove_bundle_host": {"bundleId", "hostId"},
		"set_subpage_qr": {"value"}, "set_mesh_interval": {"value"}, "set_setting": {"setting", "value"}, "create_empty_org": {"name"}, "create_empty_role": {"name"}, "set_group_description": {"groupId", "value"}, "create_group": {"name"}, "assign_group": {"clientId", "groupId"}, "clone_profile": {"profileId", "name"}, "assign_profile_node": {"nodeId", "profileId"}, "manage_node_core": {"nodeId", "core", "action"},
		"create_inbound": {"name", "protocol", "port"}, "create_client": {"name"}, "create_host": {"name", "address", "inboundId"}, "create_bundle": {"name", "hostIds"},
		"assign_bundle": {"clientId", "bundleId"}, "create_pool": {"balancerId", "inboundId"}, "apply_balancer": {"balancerId"}, "check_node": {"nodeId"}, "check_balancer": {"balancerId"}, "verify_proxy": {"inboundId", "clientId"},
	}
	var alternatives []any
	columns["algorithm"], columns["weightMode"], columns["subMode"] = names("roundrobin", "leastconn", "source"), names("manual", "load", "ping"), names("prepend", "append", "replace", "failover")
	columns["subEnabled"] = map[string]string{"type": "boolean"}
	columns["proxyProtocol"], columns["healthCheck"] = map[string]string{"type": "boolean"}, map[string]string{"type": "boolean"}
	columns["security"], columns["serverName"] = names("reality"), str
	columns["routingScope"] = names("template", "profile")
	columns["position"] = map[string]any{"type": "integer", "minimum": 1}
	columns["domains"], columns["ips"], columns["protocols"] = array(str), array(str), array(names("http", "tls", "quic", "bittorrent"))
	columns["outboundTag"], columns["balancerTag"] = str, str
	columns["apply"] = map[string]any{"type": "boolean"}
	for _, name := range toolNames {
		// Measurement traffic requires an explicit operator request with pinned resources.
		if name == "measure_tunnel" { continue }
		if name == "register_worker" && (len(allowPrepared) == 0 || !allowPrepared[0]) {
			continue
		}
		fields := map[string]any{"tool": names(name)}
		for _, k := range strings.Fields(assistantTools[name].fields) {
			if name == "create_inbound" && k == "address" {
				continue
			}
			fields[k] = columns[k]
		}
		alternatives = append(alternatives, obj(fields, append([]string{"tool"}, required[name]...)...))
	}
	step := map[string]any{"anyOf": alternatives}
	read := obj(map[string]any{"resource": resource, "balancerId": num, "id": num, "search": str, "live": map[string]string{"type": "boolean"}}, "resource")
	if only != nil {
		read = obj(map[string]any{"resource": names("nodes", "clients", "inbounds", "hosts", "bundles"), "id": num, "search": str}, "resource")
		return obj(map[string]any{"kind": names("plan", "clarify", "lookup", "outside"), "steps": array(step), "field": names("target", "address", "name", "protocol", "port", "enrollment"), "reads": array(read)}, "kind")
	}
	return obj(map[string]any{"dashboard": dashboardCommandSchema(), "kind": names("investigate_connectivity", "dashboard", "routing_report", "routing_lookup", "section_report", "logging", "theme", "report", "guide", "lookup", "clarify", "plan", "settings", "navigate", "manual", "screen", "inspect_page", "find_control", "read_controls", "finish", "control", "impact"), "page": str, "query": str, "controls": array(num), "setting": str, "keys": array(str), "control": num, "value": str, "field": names("target", "address", "name", "protocol", "port", "unsupported", "enrollment", "expiry", "routing"), "steps": array(step), "resource": resource, "id": num, "position": num, "reads": array(read), "topics": array(resource)}, "kind")
}

func assistantRoutingDecisionSchema() map[string]any {
	schema := assistantSchemaFor([]string{"add_routing_rule"})
	props := schema["properties"].(map[string]any)
	props["kind"] = map[string]any{"type": "string", "enum": []string{"plan", "clarify", "outside"}}
	props["field"] = map[string]any{"type": "string", "enum": []string{"routing"}}
	delete(props, "reads")
	return schema
}
