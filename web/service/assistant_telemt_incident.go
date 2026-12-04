package service

import (
	"context"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"net"
	"strconv"
	"strings"
	"time"

	"github.com/konstpic/sharx-code/v2/database"
	"github.com/konstpic/sharx-code/v2/database/model"
	"github.com/konstpic/sharx-code/v2/node/telemt"
)

func inspectTelemtIncident(ctx context.Context, owner int, s AssistantStep, ib *model.Inbound) string {
	l := s.measurementLang
	say := func(ru, en string) string { return assistantText(l, ru, en) }
	if ib == nil || ib.UserId != owner || ib.Id != s.InboundID || model.NormalizeProtocol(ib.Protocol) != model.Telemt {
		return say("Подключение Telemt недоступно.", "Telemt inbound unavailable.")
	}
	db := database.GetDB().WithContext(ctx)
	multi, err := (&SettingService{}).GetMultiNodeMode()
	if err != nil || multi != (s.NodeID > 0) {
		return say("Место запуска Telemt не подтверждено.", "The Telemt deployment could not be verified.")
	}
	var node *model.Node
	host, port := ib.Listen, ib.Port
	if multi {
		var target model.Node
		var binding model.InboundNodeMapping
		if db.Where("inbound_id=? AND node_id=?", ib.Id, s.NodeID).Take(&binding).Error != nil || db.Where("id=? AND enable", s.NodeID).Take(&target).Error != nil {
			return say("Назначение на включённую ноду не подтверждено.", "No active worker assignment was verified.")
		}
		node = &target
		host = hostNodeAddress(node.Address)
		if binding.PublishedAddress != "" {
			host = binding.PublishedAddress
		}
		if binding.PublishedPort > 0 {
			port = binding.PublishedPort
		}
	} else {
		switch host {
		case "", "0.0.0.0":
			host = "127.0.0.1"
		case "::":
			host = "::1"
		}
		if !idleFeedLocalIP(host) {
			host = ""
		}
	}
	lines := []string{telemtIncidentRoutes(ctx, node, ib.Id, l)}
	finish := func(detail string) string { return strings.Join(append(lines, detail), "\n") }
	var cl model.ClientEntity
	if s.ClientID <= 0 || db.Where("id=? AND user_id=?", s.ClientID, owner).Take(&cl).Error != nil {
		return finish(say("Назначенный клиент не найден.", "Assigned client unavailable."))
	}
	var cm model.ClientInboundMapping
	if db.Where("inbound_id=? AND client_id=?", ib.Id, cl.Id).Take(&cm).Error != nil {
		return finish(say("Клиент не назначен этому подключению.", "The client is not assigned to this inbound."))
	}
	lines = append(lines, fmt.Sprintf(say("Клиент #%d назначен. Счётчики клиента в панели по всем подключениям: отправлено %d Б, принято %d Б.", "Client #%d is assigned. Panel totals across the client’s inbounds: %d B uploaded and %d B downloaded."), cl.Id, cl.Up, cl.Down))
	if !ib.Enable || !cl.Enable {
		return finish(say("Подключение или клиент выключены. Активная проверка пропущена.", "Inbound or client disabled. Active check skipped."))
	}
	now := time.Now().UnixMilli()
	if cl.Status == "expired_time" || cl.ExpiryTime > 0 && cl.ExpiryTime <= now || ib.ExpiryTime > 0 && ib.ExpiryTime <= now {
		return finish(say("Срок доступа истёк. Активная проверка пропущена.", "Access expired. Active check skipped."))
	}
	if cl.Status == "expired_traffic" || cl.TotalGB > 0 && float64(cl.Up)+float64(cl.Down) >= cl.TotalGB*1073741824 || ib.Total > 0 && float64(ib.Up)+float64(ib.Down) >= float64(ib.Total) {
		return finish(say("Квота трафика исчерпана. Активная проверка пропущена.", "Traffic quota exhausted. Active check skipped."))
	}
	secret, err := hex.DecodeString(strings.TrimSpace(cm.TelemtSecret))
	if err != nil || len(secret) != 16 {
		return finish(say("Для этого назначения нет действительного MTProxy-секрета.", "The assignment has no valid MTProxy secret."))
	}
	cfg := parseTelemtSettings(ib.Settings)
	if cfg.Web != nil && cfg.Web.Enabled != nil && *cfg.Web.Enabled {
		return finish(say("У подключения включён WEB-транспорт. Для подтверждения передачи нужен сеанс Telegram Desktop через опубликованный WEB-хост.", "WEB transport is enabled. Verify delivery with a Telegram Desktop session through the published WEB host."))
	}
	if host == "" || port < 1 || port > 65535 {
		return finish(say("Адрес для активной проверки не подтверждён.", "The endpoint for the active check could not be verified."))
	}
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	start := time.Now()
	conn, err := (&net.Dialer{}).DialContext(ctx, "tcp", net.JoinHostPort(host, strconv.Itoa(port)))
	if err != nil {
		return finish(say("Панель не установила TCP-соединение с закреплённым портом Telemt.", "The panel could not establish TCP to the assigned Telemt port."))
	}
	defer conn.Close()
	stop := context.AfterFunc(ctx, func() { conn.Close() })
	defer stop()
	deadline, _ := ctx.Deadline()
	conn.SetDeadline(deadline)
	lines = append(lines, fmt.Sprintf(say("Панель установила TCP-соединение с портом Telemt за %d мс.", "TCP from the panel to the Telemt port connected in %d ms."), time.Since(start).Milliseconds()))
	if cfg.Modes == nil || !cfg.Modes.Classic && !cfg.Modes.Secure {
		return finish(say("Для настроенного режима нет пробы MTProto. Авторизацию и доставку через Telegram следует проверить клиентом в этом режиме.", "No MTProto exchange was exercised for the configured mode. Verify authorization and delivery with a client in that mode."))
	}
	if !telemtPQProbe(conn, secret, cfg.Modes.Secure) {
		return finish(say("Корректный ответ MTProto resPQ от маршрута к DC 2 не получен. TCP доступен; этап отказа между Telemt и DC не установлен.", "No valid MTProto resPQ from the DC 2 route. TCP connected; the failing stage between Telemt and the DC is unknown."))
	}
	return finish(fmt.Sprintf(say("Через MTProxy с секретом назначенного клиента получен resPQ с совпавшим nonce (DC 2, %d мс). Это одна короткая проверка с панели. Длительность пользовательской сессии и доставка сообщений не измерены.", "The assigned client’s MTProxy secret yielded a matching resPQ nonce on the DC 2 route in %d ms. This was one short exchange from the panel. User session duration and message delivery were not measured."), time.Since(start).Milliseconds()))
}

func telemtIncidentRoutes(ctx context.Context, node *model.Node, id int, lang string) string {
	var instances []telemt.InstanceDCStatus
	if node == nil {
		instances = getPanelTelemt().CollectDCStatus()
	} else {
		var result struct {
			Instances []telemt.InstanceDCStatus `json:"instances"`
		}
		raw, err := readDiagnosticWorker(ctx, node, workerDiagnosticTelemtDC)
		if err != nil || json.Unmarshal(raw, &result) != nil || result.Instances == nil {
			return assistantText(lang, "Нода не вернула метрики Telemt.", "The worker did not return Telemt metrics.")
		}
		instances = result.Instances
	}
	report := assistantTelemtDCReport(instances, id, lang)
	for _, instance := range instances {
		if instance.InboundId != id {
			continue
		}
		if instance.Reason == "feature_disabled" && !instance.MEEnabled {
			report = assistantText(lang, "Middle proxy выключен. Метрики его маршрутов к DC недоступны.", "Middle proxy disabled. Its DC route metrics are unavailable.")
		}
		if q := instance.MEQuality; q != nil {
			report += fmt.Sprintf(assistantText(lang, "\nMiddle proxy, накопительно по экземпляру: переподключения %d из %d успешны, EOF %d, закрытия неактивных соединений другой стороной %d, сбросы без соединения %d, из-за закрытого канала %d, полной очереди %d.", "\nMiddle proxy instance counters: %d of %d reconnect attempts succeeded, %d reader EOFs, %d idle closures by peer, %d drops without a connection, %d closed-channel drops and %d full-queue drops."), q.ReconnectSuccess, q.ReconnectAttempts, q.ReaderEOF, q.IdleClosedByPeer, q.DropNoConn, q.DropChannelClosed, q.DropQueueFull)
		}
		break
	}
	return report
}
