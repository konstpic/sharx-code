package service

import (
	"encoding/json"
	"fmt"
	"net/netip"
	"strings"

	"github.com/konstpic/sharx-code/v2/database/model"
	"github.com/xtls/xray-core/infra/conf"
)

func usesQUICListener(p model.Protocol) bool {
	p = model.NormalizeProtocol(p)
	return p == model.Hysteria2 || p == model.Masque
}

// The wizard provisions HTTP/3 only. HTTP/2 would also bind a TCP socket.
func validateInterfaceInbound(ib *model.Inbound) error {
	switch model.NormalizeProtocol(ib.Protocol) {
	case model.Masque:
		ib.Protocol = model.Masque
		if ib.Port < 1 || ib.Port > 65535 {
			return fmt.Errorf("invalid MASQUE port")
		}
		var settings conf.MasqueServerConfig
		if err := json.Unmarshal([]byte(ib.Settings), &settings); err != nil {
			return err
		}
		if len(settings.Users) > 0 || (ib.Id == 0 && len(settings.Clients) > 0) {
			return fmt.Errorf("assign MASQUE users through Clients")
		}
		if _, err := settings.Build(); err != nil {
			return err
		}
		var stream struct {
			Network, Security string
			TLSSettings       struct {
				ALPN         []string
				Certificates []struct{ CertificateFile, KeyFile string }
			}
			MasqueSettings struct{ Path string }
		}
		if err := json.Unmarshal([]byte(ib.StreamSettings), &stream); err != nil {
			return err
		}
		tls := stream.TLSSettings
		if stream.Network != "masque" || stream.Security != "tls" || len(tls.ALPN) != 1 || tls.ALPN[0] != "h3" || len(tls.Certificates) == 0 || strings.TrimSpace(tls.Certificates[0].CertificateFile) == "" || strings.TrimSpace(tls.Certificates[0].KeyFile) == "" {
			return fmt.Errorf("MASQUE requires HTTP/3, TLS certificate and key files")
		}
		if path := stream.MasqueSettings.Path; path != "" && !strings.HasPrefix(path, "/") {
			return fmt.Errorf("invalid MASQUE path")
		}
	case model.Tun:
		ib.Protocol = model.Tun
		if strings.TrimSpace(ib.Tag) == "" {
			return fmt.Errorf("TUN requires a unique tag")
		}
		ib.Port = 0
		ib.Listen = ""
		ib.StreamSettings = "{}"
		var settings conf.TunConfig
		if err := json.Unmarshal([]byte(ib.Settings), &settings); err != nil {
			return err
		}
		if settings.MTU < 1280 || settings.MTU > 65535 || len(settings.Gateway) == 0 {
			return fmt.Errorf("TUN requires a gateway prefix and MTU 1280–65535")
		}
		for _, g := range settings.Gateway {
			if _, err := netip.ParsePrefix(g); err != nil {
				return fmt.Errorf("invalid TUN gateway: %w", err)
			}
		}
	}
	return nil
}
