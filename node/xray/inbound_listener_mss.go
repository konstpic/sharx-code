package xray

import (
	"encoding/json"

	core "github.com/konstpic/sharx-code/v2/xray"
)

// Return the setting loaded for exactly one VLESS/TCP listener in the running
// process. Zero denotes the kernel default; nil denotes unsupported/unknown.
// This scalar does not purport to read the negotiated MSS of an accepted socket.
func runningListenerTCPMaxSeg(cfg *core.Config, tag string) *int {
	var value *int
	for _, ib := range cfg.InboundConfigs {
		if ib.Tag != tag {
			continue
		}
		if value != nil || ib.Protocol != "vless" {
			return nil
		}
		var stream struct {
			Network string
			Sockopt struct {
				TCPMaxSeg     int               `json:"tcpMaxSeg"`
				CustomSockopt []json.RawMessage `json:"customSockopt"`
			}
		}
		if len(ib.StreamSettings) > 0 && json.Unmarshal(ib.StreamSettings, &stream) != nil {
			return nil
		}
		switch stream.Network {
		case "", "raw", "tcp":
		default:
			return nil
		}
		if stream.Sockopt.TCPMaxSeg < 0 || stream.Sockopt.TCPMaxSeg > 65535 || len(stream.Sockopt.CustomSockopt) > 0 {
			return nil
		}
		n := stream.Sockopt.TCPMaxSeg
		value = &n
	}
	return value
}
