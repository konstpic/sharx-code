package service

import (
	"slices"
	"strings"
)

// Small local models also receive a decoding grammar when the provider supports JSON Schema.
func assistantSchema() map[string]any {
	str := map[string]any{"type": "string"}
	num := map[string]any{"type": "integer", "minimum": 0}
	names := func(values ...string) map[string]any { return map[string]any{"type": "string", "enum": values} }
	array := func(items any) map[string]any { return map[string]any{"type": "array", "items": items} }
	obj := func(fields map[string]any, required ...string) map[string]any {
		return map[string]any{"type": "object", "properties": fields, "required": required, "additionalProperties": false}
	}
	var toolNames []string
	for name := range assistantTools {
		toolNames = append(toolNames, name)
	}
	slices.Sort(toolNames)
	resource := names("nodes", "hosts", "balancers", "pools", "inbounds", "clients", "bundles")
	columns := map[string]any{"name": str, "protocol": names("vless", "shadowsocks"), "port": num, "address": str, "inboundId": num, "nodeId": num, "hostIds": array(num), "balancerId": num, "clientId": num, "bundleId": num}
	required := map[string][]string{
		"create_inbound": {"name", "protocol", "port"}, "create_client": {"name"}, "create_host": {"name", "address", "inboundId"}, "create_bundle": {"name", "hostIds"},
		"assign_bundle": {"clientId", "bundleId"}, "create_pool": {"balancerId", "inboundId"}, "apply_balancer": {"balancerId"}, "check_node": {"nodeId"}, "check_balancer": {"balancerId"}, "verify_proxy": {"inboundId", "clientId"},
	}
	var alternatives []any
	for _, name := range toolNames {
		fields := map[string]any{"tool": names(name)}
		for _, k := range strings.Fields(assistantTools[name].fields) {
			fields[k] = columns[k]
		}
		alternatives = append(alternatives, obj(fields, append([]string{"tool"}, required[name]...)...))
	}
	step := map[string]any{"anyOf": alternatives}
	read := obj(map[string]any{"resource": resource, "balancerId": num, "id": num, "search": str, "live": map[string]string{"type": "boolean"}}, "resource")
	return obj(map[string]any{"kind": names("report", "guide", "lookup", "clarify", "plan"), "field": names("target", "address", "name", "protocol", "port", "unsupported", "enrollment"), "steps": array(step), "resource": resource, "id": num, "reads": array(read), "topics": array(resource)}, "kind")
}
