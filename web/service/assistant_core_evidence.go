package service

import (
	"encoding/json"
	"errors"
	"slices"

	"github.com/konstpic/sharx-code/v2/database"
	"github.com/konstpic/sharx-code/v2/database/model"
)

// Report selected, typed operational fields. Raw kernel settings also contain
// authentication material for every client and are never returned to the planner.
func assistantInboundEvidence(owner, id int) (map[string]any, error) {
	var ib model.Inbound
	if err := database.GetDB().Where("id = ? AND user_id = ?", id, owner).Select("id,protocol,enable,port,settings,stream_settings").Take(&ib).Error; err != nil {
		return nil, err
	}
	nodes, err := (&XrayService{}).NodeIDsForInboundIDs([]int{id})
	if err != nil {
		return nil, err
	}
	out := map[string]any{"enabled": ib.Enable, "protocol": ib.Protocol, "port": ib.Port, "nodeIds": nodes}
	switch ib.Protocol {
	case model.AmneziaWG:
		cfg, e := ParseAmneziaWGInboundSettings(ib.Settings)
		if e != nil {
			return nil, errors.New("Could not read the AmneziaWG inbound settings")
		}
		out["core"] = "AmneziaWG"
		out["mtu"] = cfg.MTU
		out["peerCount"] = len(cfg.Peers)
		out["inactivePeerCount"] = len(cfg.PanelInactivePeers)
		out["randomTrailers"] = cfg.Obfuscation.RandomTrailers
		out["disableCookies"] = cfg.Obfuscation.DisableCookies
		out["junkPackets"] = cfg.Obfuscation.Jc
		out["junkMinBytes"] = cfg.Obfuscation.Jmin
		out["junkMaxBytes"] = cfg.Obfuscation.Jmax
		if keepalive, e := AmneziaWGKeepalive(cfg.ClientPersistentKeepalive.String()); e == nil && keepalive != "" {
			out["persistentKeepalive"] = keepalive
		}
	case model.Telemt:
		if !json.Valid([]byte(ib.Settings)) {
			return nil, errors.New("Could not read the Telemt inbound settings")
		}
		cfg := parseTelemtSettings(ib.Settings)
		out["core"] = "Telemt"
		if slices.Contains([]string{"normal", "verbose", "debug", "silent"}, cfg.LogLevel) {
			out["logLevel"] = cfg.LogLevel
		}
		if cfg.Modes != nil {
			out["classic"] = cfg.Modes.Classic
			out["secure"] = cfg.Modes.Secure
			out["fakeTls"] = cfg.Modes.TLS
		}
		if cfg.UseMiddleProxy != nil {
			out["middleProxy"] = *cfg.UseMiddleProxy
		}
		if cfg.MaxConnections != nil {
			out["maxConnections"] = *cfg.MaxConnections
		}
		if cfg.MetricsPort != nil {
			out["metricsPort"] = *cfg.MetricsPort
		}
		if cfg.Web != nil {
			if cfg.Web.Enabled != nil {
				out["webEnabled"] = *cfg.Web.Enabled
			}
			if cfg.Web.FrontPort != nil {
				out["frontPort"] = *cfg.Web.FrontPort
			}
			if cfg.Web.RetryJitterEnabled != nil {
				out["retryJitterEnabled"] = *cfg.Web.RetryJitterEnabled
			}
		}
		for _, p := range TelemtParamCatalog() {
			if p.Managed || !slices.Contains([]string{"bool", "int", "float", "enum"}, p.Kind) {
				continue
			}
			raw := cfg.Params[p.ID()]
			if raw == nil {
				continue
			}
			if v, e := telemtParamValue(&p, raw); e == nil {
				out[p.ID()] = v
			}
		}
	default:
		var stream struct {
			Network, Security string
			RealitySettings   struct{ MaxTimeDiff int64 }
			TLSSettings       struct{ RejectUnknownSNI bool }
		}
		if ib.StreamSettings != "" && json.Unmarshal([]byte(ib.StreamSettings), &stream) != nil {
			return nil, errors.New("Could not read the Xray transport settings")
		}
		out["core"] = "Xray"
		if slices.Contains([]string{"tcp", "raw", "ws", "grpc", "xhttp", "kcp", "httpupgrade", "splithttp", "quic", "hysteria"}, stream.Network) {
			out["network"] = stream.Network
		}
		if slices.Contains([]string{"none", "tls", "reality"}, stream.Security) {
			out["security"] = stream.Security
		}
		if stream.Security == "reality" {
			out["maxTimeDiff"] = stream.RealitySettings.MaxTimeDiff
		}
		if stream.Security == "tls" {
			out["rejectUnknownSNI"] = stream.TLSSettings.RejectUnknownSNI
		}
	}
	return out, nil
}
