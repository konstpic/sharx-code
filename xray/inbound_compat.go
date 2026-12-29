package xray

import (
	"fmt"
	"strings"

	"github.com/konstpic/sharx-code/v2/util/xraycore"

	"github.com/xtls/xray-core/app/proxyman"
	"github.com/xtls/xray-core/common/serial"
	"golang.org/x/mod/semver"
)

// Xray 26.12.22 renamed TCP to RAW and SplitHTTP to XHTTP on the
// HandlerService wire. JSON aliases alone do not change protobuf type URLs.
func inboundReceiverForVersion(receiver *serial.TypedMessage, version string) (*serial.TypedMessage, error) {
	base, _, _ := strings.Cut(strings.TrimSpace(version), xraycore.ForkTagMarker)
	v := "v" + strings.TrimPrefix(base, "v")
	if !semver.IsValid(v) || semver.Compare(v, "v26.12.22") >= 0 {
		return receiver, nil
	}
	message, err := receiver.GetInstance()
	if err != nil {
		return nil, fmt.Errorf("read inbound receiver: %w", err)
	}
	settings, ok := message.(*proxyman.ReceiverConfig)
	if !ok || settings.StreamSettings == nil {
		return receiver, nil
	}
	stream := settings.StreamSettings
	stream.ProtocolName = legacyTransportName(stream.ProtocolName)
	for _, transport := range stream.TransportSettings {
		transport.ProtocolName = legacyTransportName(transport.ProtocolName)
		// The TCP and RAW messages have identical fields. SplitHTTP's type never changed.
		if transport.Settings.GetType() == "xray.transport.internet.raw.Config" {
			transport.Settings.Type = "xray.transport.internet.tcp.Config"
		}
	}
	return serial.ToTypedMessage(settings), nil
}

func legacyTransportName(name string) string {
	switch name {
	case "raw":
		return "tcp"
	case "xhttp":
		return "splithttp"
	default:
		return name
	}
}
