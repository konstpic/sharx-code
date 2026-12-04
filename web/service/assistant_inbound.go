package service

import (
	"encoding/json"
	"errors"
	"net"
	"regexp"
	"strings"

	"github.com/konstpic/sharx-code/v2/database/model"
)

const assistantRealityServerName = "www.apple.com"

func assistantRealityDefaults(step *AssistantStep) {
	if step.Tool != "create_inbound" || step.Protocol != "vless" || step.Security != "reality" {
		return
	}
	if step.Port == 0 {
		step.Port = 443
	}
	if step.ServerName == "" {
		step.ServerName = assistantRealityServerName
	}
}

func validateAssistantInboundTransport(step AssistantStep) error {
	if step.Port < 1 || step.Port > 65535 {
		return errors.New("Choose a TCP port between 1 and 65535")
	}
	if step.Protocol != "shadowsocks" && step.Protocol != "vless" {
		return errors.New("Choose VLESS Encryption, VLESS REALITY or Shadowsocks 2022")
	}
	if step.Security == "" && step.ServerName == "" {
		return nil
	}
	if step.Security != "reality" || step.Protocol != "vless" {
		return errors.New("REALITY transport settings require VLESS REALITY")
	}
	domain := step.ServerName
	if len(domain) > 253 || !strings.Contains(domain, ".") || net.ParseIP(domain) != nil || !assistantDomain.MatchString(domain) {
		return errors.New("Choose a DNS hostname for the REALITY TLS target and server name")
	}
	return nil
}

func assistantNewInbound(owner int, step AssistantStep) (*model.Inbound, error) {
	if err := validateAssistantInboundTransport(step); err != nil {
		return nil, err
	}
	settings := map[string]any{"clients": []any{}}
	stream := map[string]any{"network": "tcp", "security": "none"}
	switch {
	case step.Security == "reality":
		reality, err := newRealitySettings(step.ServerName)
		if err != nil {
			return nil, err
		}
		stream["security"], stream["realitySettings"] = "reality", reality
		settings["encryption"], settings["decryption"] = "none", "none"
		// The panel stores its canonical flow on the first settings row. This
		// disabled template carries no credential and grants no client access.
		settings["clients"] = []any{map[string]any{"enable": false, "flow": "xtls-rprx-vision"}}
	case step.Protocol == "shadowsocks":
		key, err := RandomShadowsocksServerPassword(assistantSS)
		if err != nil {
			return nil, err
		}
		settings["method"], settings["password"], settings["network"] = assistantSS, key, "tcp"
	default:
		pairs, err := generateVlessEncNative()
		if err != nil {
			return nil, err
		}
		settings["decryption"], settings["encryption"] = pairs[1]["decryption"], pairs[1]["encryption"]
	}
	cfg, err := json.Marshal(settings)
	if err != nil {
		return nil, err
	}
	transport, err := json.Marshal(stream)
	if err != nil {
		return nil, err
	}
	return &model.Inbound{UserId: owner, Remark: step.Name, Enable: true, Listen: "0.0.0.0", Port: step.Port, Protocol: model.Protocol(step.Protocol), Settings: string(cfg), StreamSettings: string(transport), Sniffing: `{"enabled":false}`}, nil
}

// A listener created by this tool always uses raw TCP. If the requested
// transport belongs to a different form, the plan must not silently replace it.
var assistantOtherTransport = regexp.MustCompile(`(?i)(?:\b(?:vless|reality|relity|encryption|transport|over|via|using)\b|(?:транспорт(?:ом|е)?|через|поверх))\s*(?:(?:reality|relity|encryption|transport|с|по|через|over|via|with|type|тип)\s+|[:=+/-]\s*)*(?:websocket|ws|grpc|xhttp|splithttp|httpupgrade|mkcp|kcp|quic)\b`)

func assistantInboundSupportsRequest(message string, steps []AssistantStep) error {
	if assistantOtherTransport.MatchString(message) {
		for _, step := range steps {
			if step.Tool == "create_inbound" {
				return errors.New("The requested transport requires the native inbound form; the typed listener uses TCP")
			}
		}
	}
	return nil
}
