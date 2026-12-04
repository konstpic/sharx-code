package service

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"time"

	"github.com/konstpic/sharx-code/v2/database"
	"github.com/konstpic/sharx-code/v2/database/model"
	"github.com/konstpic/sharx-code/v2/node/amneziawg"
	workerxray "github.com/konstpic/sharx-code/v2/node/xray"
)

type wgIncidentPeer struct {
	Name, ClientName, PanelName, Email, ClientEmail, PanelEmail string
	AllowedIPs                                                  []string
}

func (p wgIncidentPeer) matches(name string) bool {
	for _, v := range []string{p.Name, p.ClientName, p.PanelName, p.Email, p.ClientEmail, p.PanelEmail} {
		if strings.TrimSpace(v) != "" {
			return strings.EqualFold(strings.TrimSpace(v), name)
		}
	}
	return false
}

func inspectWGIncident(ctx context.Context, owner int, s AssistantStep, ib *model.Inbound) string {
	l := s.measurementLang
	if ib == nil || owner <= 0 || owner != ib.UserId || s.InboundID != ib.Id || (ib.Protocol != model.WireGuard && ib.Protocol != model.AmneziaWG) {
		return ""
	}
	var cfg struct {
		MTU                  int
		Peers                []wgIncidentPeer
		PanelWgInactivePeers []wgIncidentPeer
	}
	if json.Unmarshal([]byte(ib.Settings), &cfg) != nil {
		return assistantText(l, "Не удалось прочитать параметры пиров подключения.", "The inbound peer settings could not be read.")
	}
	proto := "WireGuard"
	if ib.Protocol == model.AmneziaWG {
		proto = "AmneziaWG"
	}
	lines := []string{fmt.Sprintf(assistantText(l, "%s: в настройках подключения %d пиров в рабочем списке, %d в списке неактивных.", "%s: the saved inbound has %d peers in its active list and %d in its inactive list."), proto, len(cfg.Peers), len(cfg.PanelWgInactivePeers))}
	if cfg.MTU > 0 {
		lines = append(lines, fmt.Sprintf(assistantText(l, "Настроенный MTU интерфейса — %d байт.", "Configured interface MTU: %d bytes."), cfg.MTU))
	}
	var n model.Node
	multi, modeErr := (&SettingService{}).GetMultiNodeMode()
	db := database.GetDB().WithContext(ctx)
	if modeErr == nil && multi && s.NodeID > 0 {
		_ = db.Table("nodes n").Joins("JOIN inbound_node_mappings m ON m.node_id=n.id").Where("n.id=? AND n.enable AND m.inbound_id=?", s.NodeID, ib.Id).Select("n.id,n.address,n.auth_mode,n.use_tls").Take(&n).Error
	}
	if ib.Protocol == model.WireGuard && n.Id > 0 {
		var series workerxray.WGCounterSeries
		raw, err := readDiagnosticWorkerResource(ctx, &n, workerDiagnosticWGCounters, ib.Tag)
		if err == nil && json.Unmarshal(raw, &series) == nil && len(series.Samples) == 2 {
			a, b := series.Samples[0], series.Samples[1]
			lines = append(lines, fmt.Sprintf(assistantText(l, "Счётчики Xray по всему подключению за два чтения с интервалом %d мс: uplink %d → %d, downlink %d → %d байт. Штатный сбор статистики может сбрасывать эти счётчики.", "Two Xray readings for the whole inbound, %d ms apart: uplink %d → %d, downlink %d → %d bytes. The regular accounting poller can reset these counters."), series.IntervalMS, a.Up, b.Up, a.Down, b.Down))
		} else {
			lines = append(lines, assistantText(l, "Счётчики Xray этого подключения недоступны.", "Xray counters for this inbound are unavailable."))
		}
	}
	if s.ClientID == 0 {
		return strings.Join(append(lines, assistantText(l, "Клиент для проверки пира не выбран.", "No client was selected for peer inspection.")), "\n")
	}
	var client model.ClientEntity
	err := db.Table("client_entities c").Joins("JOIN client_inbound_mappings m ON m.client_id=c.id").Where("c.id=? AND c.user_id=? AND m.inbound_id=?", s.ClientID, owner, ib.Id).Select("c.name,c.enable,c.status").Take(&client).Error
	if err != nil {
		return strings.Join(append(lines, assistantText(l, "Назначение клиента этому подключению не подтверждено.", "The client's assignment to this inbound could not be verified.")), "\n")
	}
	if !isWireGuardClientActive(&client) {
		lines = append(lines, assistantText(l, "Доступ клиента в панели отключён или исчерпан.", "The client's access is disabled or exhausted in the panel."))
	}
	active, inactive, prefixes := 0, 0, 0
	for _, p := range cfg.Peers {
		if p.matches(client.Name) {
			active++
			prefixes += len(p.AllowedIPs)
		}
	}
	for _, p := range cfg.PanelWgInactivePeers {
		if p.matches(client.Name) {
			inactive++
		}
	}
	lines = append(lines, fmt.Sprintf(assistantText(l, "Клиент #%d: совпадений по имени среди рабочих пиров %d, среди неактивных %d. Назначенных сетевых префиксов у совпавших рабочих пиров: %d.", "Client #%d: %d matching active peer records and %d inactive. Allowed network prefixes on the matched active peers: %d."), s.ClientID, active, inactive, prefixes))
	if ib.Protocol == model.WireGuard {
		lines = append(lines, assistantText(l, "WireGuard обслуживает Xray. Штатный API Xray не сообщает время последнего handshake этого пира. Доставка клиентского пакета в этой проверке не измерялась.", "Xray serves WireGuard. Its native API does not expose this peer’s last handshake. Client packet delivery was not measured in this check."))
		return strings.Join(lines, "\n")
	}
	if active != 1 || inactive != 0 {
		return strings.Join(append(lines, assistantText(l, "Для измерения нужен один однозначно назначенный рабочий пир.", "A single unambiguous active peer assignment is required for measurement.")), "\n")
	}
	var observation amneziawg.PeerStatus
	if n.Id > 0 {
		raw, err := readDiagnosticPeerResource(ctx, &n, workerDiagnosticAWGPeer, ib.Tag, amneziawg.ClientSelector(client.Name))
		if err == nil {
			_ = json.Unmarshal(raw, &observation)
		}
	} else if modeErr == nil && !multi && s.NodeID == 0 {
		panelAmneziaWgMu.Lock()
		manager := panelAmneziaWg
		panelAmneziaWgMu.Unlock()
		observation = manager.PeerStatus(ctx, ib.Tag, amneziawg.ClientSelector(client.Name))
	}
	return strings.Join(append(lines, describeWGPeer(observation, l)), "\n")
}

func describeWGPeer(p amneziawg.PeerStatus, l string) string {
	switch p.Status {
	case "not_running":
		return assistantText(l, "Диспетчер не нашёл запущенный и настроенный интерфейс этого подключения.", "The manager found no running, configured interface for this inbound.")
	case "unmapped":
		return assistantText(l, "У работающего интерфейса нет соответствия между клиентом и пиром.", "The running interface has no peer mapping for this client.")
	case "observed":
		hs := assistantText(l, "На интерфейсе ещё не зарегистрирован handshake этого пира.", "The interface has recorded no handshake for this peer.")
		if p.Handshake > 0 {
			hs = fmt.Sprintf(assistantText(l, "Последний handshake этого пира: %s UTC.", "Last handshake for this peer: %s UTC."), time.Unix(p.Handshake, 0).UTC().Format("2006-01-02 15:04:05"))
		}
		return fmt.Sprintf(assistantText(l, "%s Счётчики интерфейса: принято от пира %d байт, отправлено пиру %d байт. Это накопленные объёмы. Доставка конкретного клиентского пакета не проверялась.", "%s Interface counters: %d bytes received from the peer, %d bytes sent to it. These are cumulative totals. Delivery of a specific client packet was not tested."), hs, p.RX, p.TX)
	default:
		return assistantText(l, "Сведения о handshake и счётчиках выбранного пира недоступны на этом интерфейсе.", "Handshake and byte counters for this peer are unavailable on this interface.")
	}
}
