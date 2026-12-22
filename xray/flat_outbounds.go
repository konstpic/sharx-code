package xray

import (
	"encoding/json"
	"fmt"
)

// FlattenLegacyOutbounds adapts saved profiles at runtime for Xray 26.12.22.
// Keep the stored templates intact so older nodes and editors can still read them.
func FlattenLegacyOutbounds(cfg *Config) error {
	if len(cfg.OutboundConfigs) == 0 {
		return nil
	}
	var list []map[string]json.RawMessage
	if err := json.Unmarshal(cfg.OutboundConfigs, &list); err != nil {
		return err
	}
	changed := false
	for i, ob := range list {
		var protocol string
		if err := json.Unmarshal(ob["protocol"], &protocol); err != nil {
			continue
		}
		var key string
		switch protocol {
		case "vmess", "vless":
			key = "vnext"
		case "trojan", "shadowsocks", "http", "socks":
			key = "servers"
		default:
			continue
		}
		var settings map[string]json.RawMessage
		if err := json.Unmarshal(ob["settings"], &settings); err != nil || settings[key] == nil {
			continue
		}
		var servers []map[string]json.RawMessage
		if err := json.Unmarshal(settings[key], &servers); err != nil || len(servers) != 1 || servers[0] == nil {
			return fmt.Errorf("outbound %d: Xray requires one %s endpoint", i, protocol)
		}
		delete(settings, key)
		server := servers[0]
		if raw, ok := server["users"]; ok {
			var users []map[string]json.RawMessage
			if err := json.Unmarshal(raw, &users); err != nil || len(users) > 1 {
				return fmt.Errorf("outbound %d: Xray supports one user per endpoint", i)
			}
			delete(server, "users")
			if len(users) == 1 {
				for k, v := range users[0] {
					server[k] = v
				}
			}
		}
		for k, v := range server {
			settings[k] = v
		}
		flat, err := json.Marshal(settings)
		if err != nil {
			return err
		}
		ob["settings"] = flat
		changed = true
	}
	if changed {
		raw, err := json.Marshal(list)
		if err != nil {
			return err
		}
		cfg.OutboundConfigs = raw
	}
	return nil
}
