package service

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/konstpic/sharx-code/v2/database"
	"github.com/konstpic/sharx-code/v2/database/model"
	"gorm.io/gorm"
)

func incidentNativeTool(tool string) bool {
	switch tool {
	case "inspect_connection_path", "measure_node_packets", "summarize_disconnects", "repair_measured_route", "repair_idle_policy", "repair_transfer", "repair_awg_mtu":
		return true
	}
	return false
}
func incidentMeasurementTool(tool string) bool {
	return tool == "measure_tunnel" || incidentNativeTool(tool)
}
func medianIncident(times []int64) float64 {
	slices.Sort(times)
	return (float64(times[len(times)/2]) + float64(times[(len(times)-1)/2])) / 2
}

// An interchangeable pair must publish the same inbound with default connection
// parameters. Only a named bundle's existing visible row may be replaced. The
// client's access and all other bundle rows remain intact.
func incidentCandidates(db *gorm.DB, owner int, s AssistantStep, lock bool) ([]incidentRemedy, error) {
	sql := `SELECT b.id AS bundle_id,bh.id AS row_id,h.id AS old_host,alt.id AS new_host,
 h.node_id AS old_node,alt.node_id AS new_node,i.id AS inbound_id,cb.client_id AS client_id,
 h.address AS old_address,alt.address AS new_address,n.address AS old_api,a.address AS new_api
 FROM bundles b
 JOIN client_bundles cb ON cb.bundle_id=b.id
 JOIN client_entities c ON c.id=cb.client_id AND c.enable AND c.user_id=b.user_id
 JOIN bundle_hosts bh ON bh.bundle_id=b.id AND NOT bh.hidden
 JOIN hosts h ON h.id=bh.host_id AND h.user_id=b.user_id
 JOIN hosts alt ON alt.inbound_id=h.inbound_id AND alt.node_id<>h.node_id AND alt.user_id=h.user_id
 JOIN inbounds i ON i.id=h.inbound_id AND i.enable AND i.user_id=h.user_id
 JOIN nodes n ON n.id=h.node_id AND n.enable
 JOIN nodes a ON a.id=alt.node_id AND a.enable
 JOIN inbound_node_mappings m ON m.inbound_id=i.id AND m.node_id=n.id AND m.include_in_subscription
 JOIN inbound_node_mappings am ON am.inbound_id=i.id AND am.node_id=a.id AND am.include_in_subscription
 WHERE b.user_id=? AND cb.client_id=? AND i.id=? AND n.id=? AND b.enable AND NOT b.auto AND NOT b.follow_placements
 AND h.kind='placement' AND alt.kind='placement' AND h.source='placement' AND alt.source='placement'
 AND h.enable AND alt.enable AND NOT h.customized AND NOT alt.customized
 AND lower(trim(trailing '.' from h.address))<>lower(trim(trailing '.' from alt.address))
 AND coalesce(h.subscription_security,'')='' AND coalesce(alt.subscription_security,'')=''
 AND coalesce(h.subscription_sni,'')='' AND coalesce(alt.subscription_sni,'')=''
 AND coalesce(h.subscription_http_host,'')='' AND coalesce(alt.subscription_http_host,'')=''
 AND coalesce(h.subscription_path,'')='' AND coalesce(alt.subscription_path,'')=''
 AND coalesce(h.subscription_fp,'')='' AND coalesce(alt.subscription_fp,'')=''
 AND coalesce(h.subscription_alpn,'')='' AND coalesce(alt.subscription_alpn,'')=''
 AND h.subscription_allow_insecure IS NULL AND alt.subscription_allow_insecure IS NULL
 AND (h.port=0 OR h.port=i.port) AND (alt.port=0 OR alt.port=i.port)
 AND NOT EXISTS (SELECT 1 FROM bundle_hosts other WHERE other.bundle_id=b.id AND other.host_id=alt.id)
 ORDER BY b.id,alt.id LIMIT 9`
	if lock {
		sql += " FOR NO KEY UPDATE OF b,bh,h,alt,i,n,a,cb,m,am"
	}
	// GORM's embedded model field must be exported for column mapping.
	var rows []struct {
		Incident                               incidentRemedy `gorm:"embedded"`
		OldAddress, NewAddress, OldAPI, NewAPI string
	}
	if err := db.Raw(sql, owner, s.ClientID, s.InboundID, s.NodeID).Scan(&rows).Error; err != nil {
		return nil, err
	}
	var options []incidentRemedy
	for _, r := range rows {
		if strings.EqualFold(r.OldAddress, hostNodeAddress(r.OldAPI)) && strings.EqualFold(r.NewAddress, hostNodeAddress(r.NewAPI)) {
			r.Incident.oldEndpoint = udpRegistrationFingerprint(r.OldAPI)
			r.Incident.newEndpoint = udpRegistrationFingerprint(r.NewAPI)
			options = append(options, r.Incident)
		}
	}
	return options, nil
}
func findIncidentRemedies(ctx context.Context, owner int, steps []AssistantStep) ([]incidentRemedy, error) {
	on, e := (&SettingService{}).GetBundlesEnabled()
	if !on || e != nil {
		return nil, e
	}
	covered := map[[3]int]bool{}
	for _, s := range steps {
		covered[[3]int{s.InboundID, s.ClientID, s.NodeID}] = true
	}
	var out []incidentRemedy
	for _, s := range steps {
		if s.NodeID == 0 || s.ClientID == 0 {
			continue
		}
		opts, e := incidentCandidates(database.GetDB().WithContext(ctx), owner, s, false)
		if e != nil {
			return nil, e
		}
		for _, v := range opts {
			if covered[[3]int{v.InboundID, v.ClientID, v.NewNode}] {
				out = append(out, v)
			}
		}
	}
	return out, nil
}
func incidentImpaired(o *incidentObservation) bool {
	return o != nil && o.udp.Status == "complete" && (o.udp.Unanswered >= 1 || o.udp.MeanRTTVariationMs != nil && *o.udp.MeanRTTVariationMs >= 30)
}
func incidentImproves(old, next *incidentObservation) bool {
	if !incidentImpaired(old) || next == nil || next.udp.Status != "complete" || next.udp.Received != 8 || next.udp.MeanRTTVariationMs == nil || *next.udp.MeanRTTVariationMs >= 15 || old.httpsSent != 3 || next.httpsOK != 3 || next.httpsSent != 3 {
		return false
	}
	return old.httpsOK < 3 || old.median >= next.median*1.5 && old.median-next.median >= 100
}
func executeIncidentStep(ctx context.Context, owner int, s AssistantStep, prior []AssistantResult) (AssistantResult, error) {
	r := AssistantResult{Tool: s.Tool}
	l := s.measurementLang
	switch s.Tool {
	case "measure_node_packets":
		u, e := measureIncidentUDP(ctx, owner, s.NodeID)
		if e != nil {
			return r, e
		}
		r.ID, r.Detail = s.NodeID, u.Report(l)
		return r, nil
	case "repair_awg_mtu":
		return executeAWGRepair(ctx, owner, s)
	case "inspect_connection_path":
		o, detail, e := inspectIncidentPath(ctx, owner, s)
		r.ID, r.Detail, r.observation = s.InboundID, detail, o
		return r, e
	}
	observations := map[[3]int]*incidentObservation{}
	var lines []string
	for _, result := range prior {
		o := result.observation
		if o == nil {
			continue
		}
		observations[[3]int{o.inbound, o.client, o.node}] = o
		for _, finding := range o.findings {
			lines = append(lines, fmt.Sprintf(assistantText(l, "Подключение #%d: %s", "Connection #%d: %s"), o.inbound, finding))
		}
		if o.httpsSent > o.httpsOK {
			lines = append(lines, fmt.Sprintf(assistantText(l, "Подключение #%d: ожидаемый ответ HTTPS 204 получили %d из %d контрольных запросов.", "Connection #%d: %d of %d control requests returned the expected HTTPS 204."), o.inbound, o.httpsOK, o.httpsSent))
		}
		if incidentImpaired(o) {
			lines = append(lines, fmt.Sprintf(assistantText(l, "На пути от панели до ноды #%d связь нестабильна. %s", "The link from the panel to worker #%d was unstable. %s"), o.node, incidentUDPBrief(o.udp, l)))
		}
	}
	if len(lines) == 0 {
		lines = append(lines, assistantText(l, "По завершённым сетевым проверкам обрыв не подтверждён. Если он повторится, сообщите название подключения, время и сеть клиента (например, мобильная или домашняя).", "The completed network checks did not confirm a disconnect. If it recurs, provide the connection name, time and the client’s access network (for example mobile or home broadband)."))
	}
	r.Detail = strings.Join(lines, "\n")
	if s.Tool == "repair_transfer" {
		return repairActiveTransfer(ctx, owner, s, prior, r.Detail)
	}
	if s.Tool == "repair_idle_policy" {
		return repairIdlePolicyStep(ctx, owner, s, prior, r.Detail)
	}
	if s.Tool != "repair_measured_route" {
		if s.incidentRepairRequested && !(s.offerAWGRepair && awgRepairEvidence(prior) != nil) {
			r.Detail += "\n" + assistantText(l, "Подходящего проверяемого изменения для этого подключения пока нет. Настройки сохранены. Для следующей проверки сообщите, возникает ли обрыв после простоя или во время передачи данных.", "This connection has no verified adjustment available. Settings were kept. For the next check, tell me whether the disconnect happens while idle or during traffic.")
		}
		return r, nil
	}
	var options []incidentRemedy
	for _, v := range s.incidentRemedies {
		old := observations[[3]int{v.InboundID, v.ClientID, v.OldNode}]
		next := observations[[3]int{v.InboundID, v.ClientID, v.NewNode}]
		if incidentImproves(old, next) && time.Since(old.at) < 5*time.Minute && time.Since(next.at) < 5*time.Minute {
			options = append(options, v)
		}
	}
	if len(options) != 1 {
		r.Detail += "\n" + assistantText(l, "Настройки сохранены в прежнем виде. Для переключения нужен однозначный резерв с лучшими результатами и по UDP, и по клиентскому HTTPS.", "Settings were kept. A switch requires one unambiguous alternative that improves both UDP and client HTTPS results.")
		return r, nil
	}
	v := options[0]
	old := observations[[3]int{v.InboundID, v.ClientID, v.OldNode}]
	base := AssistantStep{InboundID: v.InboundID, ClientID: v.ClientID, NodeID: v.OldNode, measurementLang: l}
	candidate := base
	candidate.NodeID = v.NewNode
	var again *incidentObservation
	enabled, e := (&SettingService{}).GetBundlesEnabled()
	if e != nil || !enabled {
		return r, errors.New("bundle mode unavailable")
	}
	e = database.GetDB().WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		opts, e := incidentCandidates(tx, owner, base, true)
		if e != nil {
			return e
		}
		if !slices.Contains(opts, v) {
			return errors.New("bundle placement changed; run a fresh investigation")
		}
		change := tx.Model(&model.BundleHost{}).Where("id=? AND bundle_id=? AND host_id=? AND NOT hidden", v.RowID, v.BundleID, v.OldHost).Update("host_id", v.NewHost)
		if change.Error != nil {
			return change.Error
		}
		if change.RowsAffected != 1 {
			return errors.New("bundle changed; retry investigation")
		}
		again, _, e = inspectIncidentPath(ctx, owner, candidate)
		if e != nil {
			return e
		}
		if !incidentImproves(old, again) || again.udp.udpPeerKey != observations[[3]int{v.InboundID, v.ClientID, v.NewNode}].udp.udpPeerKey {
			return errors.New(assistantText(l, "Повторный замер не подтвердил улучшение. Изменение пакета отменено.", "The repeat measurement did not confirm improvement. The bundle edit was rolled back."))
		}
		return nil
	})
	if e != nil {
		return r, e
	}
	timing := func(o *incidentObservation) string {
		if o.httpsOK == 0 {
			return assistantText(l, "нет успешных запросов", "no successful requests")
		}
		return fmt.Sprintf(assistantText(l, "%.0f мс", "%.0f ms"), o.median)
	}
	r.ID = v.BundleID
	r.Detail += fmt.Sprintf(assistantText(l, "\nВ пакете #%d сменил хост #%d (нода #%d) на #%d (нода #%d). После обновления подписки клиенты получат резервный маршрут.\nПовторный замер: HTTPS 204 %d/%d → %d/%d, медиана успешных запросов: %s → %s.\n%s", "\nSwitched bundle #%d from host #%d (worker #%d) to #%d (worker #%d). Clients receive the alternate path on subscription refresh.\nRepeat test: HTTPS 204 %d/%d → %d/%d, median of successful requests: %s → %s.\n%s"), v.BundleID, v.OldHost, v.OldNode, v.NewHost, v.NewNode, old.httpsOK, old.httpsSent, again.httpsOK, again.httpsSent, timing(old), timing(again), incidentUDPBrief(again.udp, l))
	return r, nil
}

// Keep the conclusion readable; the inspection steps contain each sequenced RTT.
func incidentUDPBrief(m NodeUDPMeasurement, lang string) string {
	text := fmt.Sprintf(assistantText(lang, "Ответы UDP: %d из %d.", "UDP replies: %d of %d."), m.Received, m.Sent)
	if m.LossPercent != nil {
		text += fmt.Sprintf(assistantText(lang, " Без ответа %.1f%%.", " Unanswered %.1f%%."), *m.LossPercent)
	}
	if m.MeanRTTVariationMs != nil {
		text += fmt.Sprintf(assistantText(lang, " Джиттер времени ответа %.2f мс.", " Round-trip jitter %.2f ms."), *m.MeanRTTVariationMs)
	}
	return text
}
