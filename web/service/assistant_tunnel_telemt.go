package service

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"time"

	"github.com/konstpic/sharx-code/v2/database/model"
	"github.com/konstpic/sharx-code/v2/node/telemt"
)

// Only expose the selected inbound's numeric measurements. A native DC snapshot
// can also carry endpoint addresses, operator labels and arbitrary upstream errors.
func assistantTelemtDCReport(instances []telemt.InstanceDCStatus, id int, lang string) string {
	for _, inst := range instances {
		if inst.InboundId != id {
			continue
		}
		if !inst.Available {
			if inst.Reason == "api_disabled" {
				return assistantText(lang, "Telemt: Control API этого экземпляра выключен. Метрики маршрутов к Telegram недоступны.", "Telemt: this instance's control API is disabled. Telegram route metrics are unavailable.")
			}
			return assistantText(lang, "Telemt: для этого экземпляра нет доступного снимка маршрутов к Telegram.", "Telemt: no Telegram route snapshot is available for this instance.")
		}
		var up, degraded, down, unknown int
		for _, dc := range inst.DCs {
			switch dc.State {
			case telemt.DCStateUp:
				up++
			case telemt.DCStateDegraded:
				degraded++
			case telemt.DCStateDown:
				down++
			default:
				unknown++
			}
		}
		lines := []string{fmt.Sprintf(assistantText(lang, "DC Telegram по данным Telemt: доступны %d, деградировали %d, недоступны %d, неизвестно %d.", "Telegram DCs reported by Telemt: up %d, degraded %d, down %d, unknown %d."), up, degraded, down, unknown)}
		if inst.SnapshotAt > 0 {
			lines = append(lines, assistantText(lang, "Снимок Telemt · ", "Telemt snapshot · ")+time.Unix(inst.SnapshotAt, 0).UTC().Format(time.RFC3339))
		}
		if v := inst.Upstreams; v != nil {
			lines = append(lines, fmt.Sprintf(assistantText(lang, "Исходящие маршруты: настроено %d, исправны %d, неисправны %d. Ошибок соединения с момента запуска: %d.", "Upstreams: configured %d, healthy %d, unhealthy %d. Connect failures since startup: %d."), v.Configured, v.Healthy, v.Unhealthy, v.ConnectFail))
		}
		return strings.Join(lines, "\n")
	}
	return assistantText(lang, "Telemt: в ответе супервизора нет снимка для этого подключения.", "Telemt: the supervisor returned no snapshot for this inbound.")
}

func assistantTunnelTelemtDC(ctx context.Context, node *model.Node, id int, lang string) string {
	if node == nil {
		return assistantTelemtDCReport(getPanelTelemt().CollectDCStatus(), id, lang)
	}
	var result struct {
		Instances []telemt.InstanceDCStatus `json:"instances"`
	}
	raw, err := readDiagnosticWorker(ctx, node, workerDiagnosticTelemtDC)
	if err != nil || json.Unmarshal(raw, &result) != nil || result.Instances == nil {
		return assistantText(lang, "Telemt: нода не вернула метрики маршрутов к Telegram.", "Telemt: the worker did not return Telegram route metrics.")
	}
	return assistantTelemtDCReport(result.Instances, id, lang)
}
