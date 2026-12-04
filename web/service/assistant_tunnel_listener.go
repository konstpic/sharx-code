package service

import (
	"context"
	"encoding/json"

	"github.com/konstpic/sharx-code/v2/database/model"
)

func assistantTunnelListener(ctx context.Context, node *model.Node, tag, lang string) string {
	raw, err := readDiagnosticWorkerResource(ctx, node, workerDiagnosticListener, tag)
	var report struct{ ConfigStatus, SocketStatus, Transport string }
	if err != nil || json.Unmarshal(raw, &report) != nil {
		return assistantText(lang, "Проверка слушателя Xray недоступна на этой ноде.", "The Xray listener check is unavailable on this worker.")
	}
	switch report.ConfigStatus {
	case "absent":
		return assistantText(lang, "В конфигурации Xray на ноде нет этого подключения. Проверьте применение конфигурации к назначенной ноде.", "The worker's Xray configuration does not contain this inbound. Check configuration delivery to the assigned worker.")
	case "present":
		var transport string
		switch report.Transport {
		case "tcp":
			transport = "TCP"
		case "udp":
			transport = "UDP"
		}
		if transport != "" {
			switch report.SocketStatus {
			case "observed":
				return assistantText(lang, "Подключение есть в конфигурации ноды. У процесса Xray найден соответствующий сокет ", "The inbound is present in the worker configuration. The Xray process owns the matching ") + transport + assistantText(lang, ". Доступ извне требует клиентской проверки.", " socket. External reachability requires a client check.")
			case "not_observed":
				return assistantText(lang, "Подключение есть в конфигурации ноды. Во время проверки у процесса Xray не найден соответствующий сокет ", "The inbound is present in the worker configuration. At the time of inspection the Xray process had no matching ") + transport + assistantText(lang, ". Проверьте ошибки запуска слушателя в журнале Xray.", " socket. Check the Xray log for listener startup errors.")
			}
		}
		return assistantText(lang, "Подключение есть в конфигурации Xray на ноде. Состояние сокета неизвестно.", "The worker's Xray configuration contains the inbound. Socket state is unknown.")
	default:
		return assistantText(lang, "Нода не подтвердила состояние конфигурации и слушателя Xray.", "The worker could not verify the Xray configuration and listener.")
	}
}
