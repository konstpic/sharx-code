package xray

import (
	"bytes"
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
		var settings map[string]json.RawMessage
		if err := json.Unmarshal(ob["settings"], &settings); err != nil || settings == nil {
			continue
		}
		dirty := false
		switch protocol {
		case "freedom", "direct":
			// December gives firewall precedence. Older cores only know finalRules.
			if rules := settings["firewall"]; rules != nil && string(rules) != "null" && !bytes.Equal(rules, settings["finalRules"]) {
				settings["finalRules"] = rules
				dirty = true
			}
		case "vmess", "vless", "trojan", "shadowsocks", "http", "socks":
			key := "servers"
			supportsMux := protocol == "vmess" || protocol == "vless"
			if supportsMux {
				key = "vnext"
			}
			if settings[key] != nil {
				if err := flattenEndpoint(settings, key); err != nil {
					return fmt.Errorf("outbound %d (%s): %w", i, protocol, err)
				}
				dirty = true
			}
			if supportsMux {
				if settings["multiplex"] == nil {
					if native := NativeMultiplex(ob["mux"]); native != nil {
						settings["multiplex"] = native
						dirty = true
					}
				} else if ob["mux"] == nil {
					if legacy := legacyMux(settings["multiplex"]); legacy != nil {
						ob["mux"] = legacy
						dirty = true
					}
				}
			}
		}
		if !dirty {
			continue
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

func flattenEndpoint(settings map[string]json.RawMessage, key string) error {
	var servers []map[string]json.RawMessage
	if err := json.Unmarshal(settings[key], &servers); err != nil || len(servers) != 1 || servers[0] == nil {
		return fmt.Errorf("Xray requires a single endpoint")
	}
	delete(settings, key)
	server := servers[0]
	if raw, ok := server["users"]; ok {
		var users []map[string]json.RawMessage
		if err := json.Unmarshal(raw, &users); err != nil || len(users) > 1 {
			return fmt.Errorf("Xray supports one user per endpoint")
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

	return nil
}

type muxSettings struct {
	Enabled         bool   `json:"enabled"`
	Concurrency     int16  `json:"concurrency"`
	XudpConcurrency int16  `json:"xudpConcurrency"`
	UDP443          string `json:"xudpProxyUDP443,omitempty"`
}

type nativeMultiplex struct {
	TCP    int16  `json:"maxInnerConns"`
	UDP    int16  `json:"xudpMaxInnerConns"`
	UDP443 string `json:"xudpProxyUDP443,omitempty"`
}

// NativeMultiplex mirrors the November core's effective concurrency limits.
// Keep the original mux object for older clients and nodes.
func NativeMultiplex(raw []byte) json.RawMessage {
	var old muxSettings
	if json.Unmarshal(raw, &old) != nil || !old.Enabled {
		return nil
	}
	tcp := old.Concurrency
	if tcp >= 0 && tcp < 128 {
		tcp = 128
	}
	m := nativeMultiplex{max(tcp, 0), max(old.XudpConcurrency, 0), old.UDP443}
	if m.TCP == 0 && m.UDP == 0 {
		return nil
	}
	b, _ := json.Marshal(m)
	return b
}

func legacyMux(raw []byte) json.RawMessage {
	var m nativeMultiplex
	if json.Unmarshal(raw, &m) != nil || m.TCP < 0 || m.UDP < 0 || m.TCP == 0 && m.UDP == 0 {
		return nil
	}
	if m.TCP == 0 {
		m.TCP = -1
	}
	b, _ := json.Marshal(muxSettings{true, m.TCP, m.UDP, m.UDP443})
	return b
}
