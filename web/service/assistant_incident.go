package service

import (
	"context"
	"encoding/json"
	"fmt"
	"regexp"
	"strings"
	"time"

	"github.com/konstpic/sharx-code/v2/database"
	"github.com/konstpic/sharx-code/v2/database/model"
)

var (
	incidentExplain  = regexp.MustCompile(`(?i)^\s*(?:(?:ну |так |а |и )*(?:стало ли лучше|стало лучше|что (?:в итоге|изменилось|наш[её]л)|в ч[её]м (?:была )?(?:проблема|причина)|что (?:с|со) связью|объясни (?:проще|простыми словами)|подведи итог)|(?:did it improve|what (?:changed|did you find)|explain (?:it )?simply))[?!. ]*$`)
	incidentFollowup = regexp.MustCompile(`(?i)^(?:тогда |да[, ]+|теперь )?(?:почини|исправь|устрани)(?: это| проблему| сбой| разрывы)?[.! ]*$|^(?:fix|repair) (?:it|this)[.! ]*$`)
	incidentNoTests  = regexp.MustCompile(`(?i)не (?:надо |нужно )?(?:проверя|запуск|измеря)|do not (?:probe|measure|test)|without probes`)
	incidentSubject  = regexp.MustCompile(`(?i)клиент|пользовател|подключени|соединени|связь|интернет|пользоват|юзер|customers?|clients?|connections?|users?`)
	incidentSymptom  = regexp.MustCompile(`(?i)разр(?:ы|оы?)в|обрыв|отвал|обрыва|разрыва|рв[её]т|не докач|зависа|stall|interrupt|вылета|отключают|дисконнект|нестабильн|disconnect|drop(?:s|ped|ping)?|unstable`)
	incidentWrite    = regexp.MustCompile(`(?i)(?:^|[^\pL])(?:исправь(?:те)?|почини(?:те)?|устрани(?:те)?|переключи(?:те)?|fix|repair|remediate)(?:$|[^\pL])`)
	incidentReadOnly = regexp.MustCompile(`(?i)как (?:мне |нам )?(?:исправ|почин)|остав[а-я]* (?:настройки |вс[её] )?как есть|ничего не|не (?:надо|нужно|исправ|почин|меня|измен|переключ|трог|делай|примен)|без изменени|только (?:анализ|диагностик|проверь)|do not|don.t|leave (?:the )?settings|how (?:can|do|to)|read.only|without chang`)
	incidentTransfer = regexp.MustCompile(`(?i)(?:во время|в процессе|при|посреди|середине)\s+(?:активн[а-я]+\s+|больш[а-я]+\s+)?(?:передач|загруз|скачив|закач|отправк)|(?:скачив|загруз)[а-я]*\s+(?:файл[а-я]*\s+)?(?:не заверша|обрыва|зависа)|файл[а-я]*\s+(?:не докач|обрыва|зависа)|(?:during|while|mid)[ -](?:a |the )?(?:file |data |large )?(?:transfer|download|upload)|download stalls`)
	incidentPacket   = regexp.MustCompile(`(?i)джиттер|джитер|jitter|потер[а-я]* (?:udp[- ]?)?пакет|packet loss`)
)

type incidentObservation struct {
	awg                   *awgIncidentEvidence
	transfer              *assistantTransferMeasurement
	idle                  *incidentIdleEvidence
	findings              []string
	node, inbound, client int
	udp                   NodeUDPMeasurement
	httpsOK, httpsSent    int
	median                float64
	at                    time.Time
}
type incidentRoute struct {
	InboundID, ClientID, NodeID int
	Name, NodeName              string
}
type incidentRemedy struct {
	BundleID, RowID, OldHost, NewHost, OldNode, NewNode, InboundID, ClientID int
	oldEndpoint, newEndpoint                                                 string
}

func (a *Assistant) incidentRequest(ctx context.Context, actor, owner int, state assistantConversation, previous, lang string) (AssistantReply, bool, error) {
	g := state.goal
	if previous != "" && incidentExplain.MatchString(g) {
		a.mu.Lock()
		p := a.plans[previous]
		var detail string
		if p != nil && p.actor == actor && p.owner == owner && time.Now().Before(p.expires) && len(p.Results) > 0 {
			last := p.Results[len(p.Results)-1]
			if last.Tool == "repair_awg_mtu" || last.Tool == "repair_transfer" || last.Tool == "repair_idle_policy" || last.Tool == "repair_measured_route" || last.Tool == "summarize_disconnects" {
				detail = last.Detail
			}
		}
		a.mu.Unlock()
		if detail != "" {
			return AssistantReply{Text: detail}, true, nil
		}
	}
	// A short follow-up may refer only to a completed investigation owned by
	// this operator. Generate a fresh plan from the same inspected resources.
	if previous != "" && incidentFollowup.MatchString(strings.TrimSpace(g)) {
		a.mu.Lock()
		p := a.plans[previous]
		var inspected []AssistantStep
		if p != nil && p.actor == actor && p.owner == owner && time.Now().Before(p.expires) &&
			len(p.Steps) > 0 && len(p.Steps) == len(p.Results) && p.Steps[len(p.Steps)-1].Tool == "summarize_disconnects" {
			inspected = append(inspected, p.Steps[:len(p.Steps)-1]...)
		}
		a.mu.Unlock()
		if len(inspected) > 0 {
			return a.incidentPlan(ctx, actor, owner, inspected, true, true, lang)
		}
	}
	scope := incidentProtocolScope(g)
	named := len(scope.protocols) > 0 || scope.xhttp
	complaint := (named && (incidentProtocolCheck.MatchString(g) || scope.asksForPeerStats(g)) && !incidentCreate.MatchString(g)) || (named || incidentSubject.MatchString(g) || incidentTransfer.MatchString(g)) && incidentSymptom.MatchString(g)
	packets := incidentPacket.MatchString(g) && diagnosticWorker.MatchString(g) && !regexpMeasurementResource.MatchString(g)
	if !complaint && !packets {
		return AssistantReply{}, false, nil
	}
	return a.planConnectionInvestigation(ctx, actor, owner, state, lang, complaint, packets)
}

func (a *Assistant) planConnectionInvestigation(ctx context.Context, actor, owner int, state assistantConversation, lang string, complaint, packets bool) (AssistantReply, bool, error) {
	g := state.goal
	if incidentNoTests.MatchString(g) {
		return AssistantReply{Text: assistantText(lang, "Активные замеры отключены для этого запроса.", "Active tests are disabled for this request.")}, true, nil
	}
	db := database.GetDB().WithContext(ctx)
	multi, err := (&SettingService{}).GetMultiNodeMode()
	if err != nil {
		return AssistantReply{}, true, err
	}
	node := measurementID(diagnosticTargetID, g)
	inbound := measurementID(measurementInboundID, g)
	client := measurementID(assistantReferenceNames["clients"], g)
	if node < 0 || inbound < 0 || client < 0 {
		return AssistantReply{Text: assistantText(lang, "Уточните один участок сети для проверки.", "Choose one network segment to check.")}, true, nil
	}
	var steps []AssistantStep
	if packets && !complaint {
		if !multi {
			return assistantNodeModeReply(lang), true, nil
		}
		var ns []model.Node
		q := db.Model(&model.Node{}).Where("enable")
		if v := strings.TrimSpace(state.answer("incidentScope")); v != "" {
			q = q.Where("lower(name)=lower(?) OR id::text=?", v, strings.TrimPrefix(v, "#"))
		}
		if node > 0 {
			q = q.Where("id=?", node)
		}
		if err = q.Select("id,name").Order("id").Limit(9).Find(&ns).Error; err != nil {
			return AssistantReply{}, true, err
		}
		if len(ns) > 8 {
			return askAssistant("incidentScope", assistantText(lang, "На какой ноде проверить связь? Введите её имя.", "Which worker should I check? Enter its name.")), true, nil
		}
		if measurementRead.MatchString(g) || measurementReadLead.MatchString(g) && !measurementRun.MatchString(g) {
			var reports []string
			for _, n := range ns {
				report, e := incidentUDPHistory(ctx, owner, n.Id, lang)
				if e != nil {
					return AssistantReply{}, true, e
				}
				reports = append(reports, report)
			}
			if len(reports) > 0 {
				return AssistantReply{Text: strings.Join(reports, "\n\n")}, true, nil
			}
		}
		for _, n := range ns {
			steps = append(steps, AssistantStep{Tool: "measure_node_packets", NodeID: n.Id, measurementLang: lang})
		}
	} else {
		q := incidentProtocolScope(g).restrict(db.Table("inbounds i").Where("i.user_id=?", owner))
		nodeColumn := "0 AS node_id, '' AS node_name"
		if multi {
			nodeColumn = "coalesce(m.node_id,0) AS node_id, coalesce(n.name,'') AS node_name"
			q = q.Joins("LEFT JOIN inbound_node_mappings m ON m.inbound_id=i.id").Joins("LEFT JOIN nodes n ON n.id=m.node_id")
		}
		q = q.Select(`i.id AS inbound_id, i.remark AS name, coalesce((
			SELECT c.id FROM client_entities c JOIN client_inbound_mappings cm ON cm.client_id=c.id
			WHERE cm.inbound_id=i.id AND c.user_id=i.user_id AND (?=0 OR c.id=?)
			ORDER BY c.enable DESC, (coalesce(c.status,'') NOT IN ('expired_time','expired_traffic')) DESC, c.id LIMIT 1
		),0) AS client_id, `+nodeColumn, client, client)
		if node > 0 {
			if !multi {
				return assistantNodeModeReply(lang), true, nil
			}
			q = q.Where("m.node_id=?", node)
		}
		if inbound > 0 {
			q = q.Where("i.id=?", inbound)
		}
		if client > 0 {
			q = q.Where("EXISTS (SELECT 1 FROM client_inbound_mappings cm WHERE cm.inbound_id=i.id AND cm.client_id=?)", client)
		}
		if v := strings.TrimSpace(state.answer("incidentScope")); v != "" {
			q = q.Where("lower(i.remark)=lower(?) OR i.id::text=?", v, strings.TrimPrefix(v, "#"))
		}
		if v := strings.TrimSpace(state.answer("incidentWorker")); v != "" && multi {
			q = q.Where("lower(n.name)=lower(?) OR n.id::text=?", v, strings.TrimPrefix(v, "#"))
		}
		var routes []incidentRoute
		if err = q.Order("i.enable DESC,i.id,node_id").Limit(9).Scan(&routes).Error; err != nil {
			return AssistantReply{}, true, err
		}
		if len(routes) > 8 {
			var names []string
			for _, r := range routes {
				if len(names) == 0 || names[len(names)-1] != r.Name {
					names = append(names, r.Name)
				}
			}
			if multi && len(names) == 1 {
				var nodes []string
				for _, r := range routes {
					nodes = append(nodes, r.NodeName)
				}
				return askAssistant("incidentWorker", assistantText(lang, "С какого сервера начать проверку? Например: ", "Which server should I start with? For example: ")+strings.Join(nodes, ", ")), true, nil
			}
			return askAssistant("incidentScope", assistantText(lang, "Каким подключением пользуются те, у кого обрывается связь? Например: ", "Which connection do the affected users use? For example: ")+strings.Join(names, ", ")), true, nil
		}
		for _, r := range routes {
			steps = append(steps, AssistantStep{Tool: "inspect_connection_path", activeTransfer: incidentTransfer.MatchString(g), probeAWG: incidentSymptom.MatchString(g), offerAWGRepair: !incidentReadOnly.MatchString(g), InboundID: r.InboundID, NodeID: r.NodeID, ClientID: r.ClientID, measurementLang: lang})
		}
	}
	if len(steps) == 0 {
		return AssistantReply{Text: assistantText(lang, "Подходящих объектов в панели не найдено. Проверьте название подключения или выбранную ноду.", "No matching objects in the panel. Check the connection name or selected worker.")}, true, nil
	}
	return a.incidentPlan(ctx, actor, owner, steps, complaint, multi && incidentWrite.MatchString(g) && !incidentReadOnly.MatchString(g), lang)
}

func (a *Assistant) incidentPlan(ctx context.Context, actor, owner int, steps []AssistantStep, complaint, repair bool, lang string) (AssistantReply, bool, error) {
	if complaint {
		final := AssistantStep{Tool: "summarize_disconnects", measurementLang: lang, incidentRepairRequested: repair}
		if repair {
			remedies, e := findIncidentRemedies(ctx, owner, steps)
			if e != nil {
				return AssistantReply{}, true, e
			}
			if len(remedies) > 0 {
				final.Tool = "repair_measured_route"
				final.incidentRemedies = remedies
			}
		}
		if len(steps) == 1 && steps[0].activeTransfer && len(final.incidentRemedies) == 0 {
			sole, err := onlyIdlePlacement(ctx, steps[0])
			if err != nil {
				return AssistantReply{}, true, err
			}
			if sole && repair {
				candidate, err := discoverMSSSetting(ctx, owner, steps[0])
				if err != nil {
					return AssistantReply{}, true, err
				}
				if candidate != nil {
					final.Tool = "repair_transfer"
					final.mssSetting = candidate
				}
			}
		} else if len(final.incidentRemedies) == 0 {
			var candidate *assistantIdlePolicyCandidate
			ambiguous := false
			for i := range steps {
				if steps[i].activeTransfer {
					continue
				}
				if e := attachIdlePolicy(ctx, owner, &steps[i]); e != nil {
					return AssistantReply{}, true, e
				}
				if p := steps[i].idlePolicy; p != nil {
					if candidate == nil {
						candidate = p
					} else if candidate.ProfileID != p.ProfileID {
						ambiguous = true
					}
				}
			}
			if repair && candidate != nil && !ambiguous {
				final.Tool = "repair_idle_policy"
				final.idlePolicy = candidate
			}
		}
		if final.Tool == "summarize_disconnects" {
			for _, path := range steps {
				if path.probeAWG && path.offerAWGRepair {
					final.offerAWGRepair = true
					break
				}
			}
		}
		steps = append(steps, final)
	}
	r, e := a.proposal(ctx, actor, owner, lang, steps)
	r.Text = assistantText(lang, "Проверю фактические назначения, доступ клиента, статус ядра и ошибки. На включённых нодах измерю доставку UDP и разброс времени ответа; затем проверю туннель средствами его протокола.", "I’ll check assignments, client access, core status and errors. I’ll measure UDP delivery and round-trip variation on enabled workers and run the checks available for the tunnel protocol.")
	for _, v := range steps[len(steps)-1].incidentRemedies {
		r.Text += fmt.Sprintf(assistantText(lang, "\nЕсли проверка подтвердит сбой и исправный резерв, могу сменить хост #%d на #%d в пакете #%d. Это изменит подписки участников пакета после обновления.", "\nIf testing confirms impairment and a working alternative, I may replace host #%d with #%d in bundle #%d. This changes member subscriptions on refresh."), v.OldHost, v.NewHost, v.BundleID)
	}
	if last := steps[len(steps)-1]; last.Tool == "repair_idle_policy" {
		p := last.idlePolicy
		r.Text += fmt.Sprintf(assistantText(lang, "\nЕсли две сессии из обычной подписки оборвутся после простоя, изменю connIdle профиля #%d на ноде #%d с %d до %d с для всех соединений уровня 0. Применение профиля может прервать текущие соединения. Повторю проверку по той же подписке; если улучшение не подтвердится, верну прежнее значение.", "\nIf two ordinary-subscription connections close after sitting idle, change connIdle in profile #%d on worker #%d from %d to %d s for all level-0 connections. Applying the profile can interrupt active connections. Verify the same subscription and revert if the improvement is not confirmed."), p.ProfileID, p.NodeID, p.Before, p.After)
	}
	if last := steps[len(steps)-1]; last.Tool == "repair_transfer" {
		r.Text += fmt.Sprintf(assistantText(lang, "\nЧерез обычную подписку проверю маленький и большой файлы. Если повторные загрузки подтвердят зависимость от размера TCP-сегмента, изменю TCP MSS подключения #%d на ноде #%d. Применение может прервать текущие соединения. Проверю большой файл целиком с исходными настройками клиента. При неудаче верну прежнюю настройку.", "\nI’ll fetch a small and a large file through the ordinary subscription. If repeated transfers confirm TCP segment size matters, I’ll change TCP MSS on inbound #%d, worker #%d. Applying it can interrupt connections. I’ll verify the full file with the original client settings and revert on failure."), last.mssSetting.InboundID, last.mssSetting.NodeID)
	}
	if !complaint {
		r.Text = assistantText(lang, "Проверю доставку восьми UDP-пакетов между панелью и каждой выбранной нодой.", "I’ll measure delivery of eight UDP packets between the panel and each selected worker.")
	}
	return r, true, e
}

func inspectIncidentPath(ctx context.Context, owner int, s AssistantStep) (*incidentObservation, string, error) {
	l := s.measurementLang
	db := database.GetDB().WithContext(ctx)
	var ib model.Inbound
	if err := db.Where("id=? AND user_id=?", s.InboundID, owner).Take(&ib).Error; err != nil {
		return nil, "", err
	}
	o := &incidentObservation{node: s.NodeID, inbound: s.InboundID, client: s.ClientID, at: time.Now()}
	lines := tunnelRecordFacts(ib, time.Now(), l)
	core := tunnelCoreLabel(ib.Protocol)
	if !ib.Enable {
		o.findings = append(o.findings, assistantText(l, "Подключение отключено в панели.", "The connection is disabled in the panel."))
	}
	if ib.ExpiryTime > 0 && ib.ExpiryTime <= time.Now().UnixMilli() {
		o.findings = append(o.findings, assistantText(l, "Срок подключения истёк.", "The inbound expired."))
	}
	if ib.Total > 0 && ib.Up >= 0 && ib.Down >= 0 && uint64(ib.Up)+uint64(ib.Down) >= uint64(ib.Total) {
		o.findings = append(o.findings, assistantText(l, "Лимит трафика подключения исчерпан.", "The inbound traffic quota was exhausted."))
	}
	multi, e := (&SettingService{}).GetMultiNodeMode()
	if e != nil {
		return nil, "", e
	}
	if s.NodeID > 0 {
		if !multi {
			return nil, "", errAssistantNodeMode
		}
		var n model.Node
		if err := db.Table("nodes n").Joins("JOIN inbound_node_mappings m ON m.node_id=n.id").Where("n.id=? AND m.inbound_id=?", s.NodeID, ib.Id).Select("n.*").Take(&n).Error; err != nil {
			return nil, "", err
		}
		if !n.Enable {
			o.findings = append(o.findings, assistantText(l, "Назначенная нода отключена.", "The assigned worker is disabled."))
			return o, strings.Join(append(lines, o.findings...), "\n"), nil
		}
		raw, e := readDiagnosticWorker(ctx, &n, workerDiagnosticStatus)
		var st tunnelCoreStatus
		if e == nil && json.Unmarshal(raw, &st) == nil {
			lines = append(lines, st.describe(core, l))
			if core == "Xray" && st.Running != nil && !*st.Running {
				o.findings = append(o.findings, st.describe(core, l))
			}
			if core == "Xray" && st.Running != nil && *st.Running {
				lines = append(lines, assistantTunnelListener(ctx, &n, ib.Tag, l))
			}
		} else {
			lines = append(lines, assistantText(l, "Статус ядра недоступен.", "Core status unavailable."))
		}
		tail, e := diagnosticWorkerTail(ctx, &n)
		if e == nil {
			idx := 0
			if core == "Telemt" {
				idx = 1
			} else if core == "AmneziaWG" {
				idx = 2
			}
			ev := summarizeDiagnosticTail(tail)
			lines = append(lines, ev.report(n.Id, []int{idx}, l))
			var signatures []string
			for i, kind := range diagnosticClasses {
				total := 0
				for _, channel := range ev.cores[idx] {
					total += channel.classes[i]
				}
				if total > 0 {
					signatures = append(signatures, fmt.Sprintf("%s × %d", assistantText(l, kind.ru, kind.en), total))
				}
			}
			if len(signatures) > 0 {
				o.findings = append(o.findings, assistantText(l, "В недавнем журнале ядра есть признаки: ", "Recent core log signatures: ")+strings.Join(signatures, ", ")+assistantText(l, ". Связь со временем жалобы ещё нужно сверить.", ". Correlation with the reported incident time is unverified."))
			}
		} else {
			lines = append(lines, assistantText(l, "Буфер журнала недоступен.", "Worker log buffer unavailable."))
		}
		o.udp, e = measureIncidentUDP(ctx, owner, s.NodeID)
		if o.udp.Sent > 0 {
			lines = append(lines, o.udp.Report(l))
			if e != nil {
				lines = append(lines, e.Error())
			}
		} else {
			lines = append(lines, assistantText(l, "UDP-замер недоступен: ", "UDP measurement unavailable: ")+e.Error())
		}
	} else if multi {
		o.findings = append(o.findings, assistantText(l, "У подключения нет назначенной ноды.", "No worker is assigned to this inbound."))
		return o, strings.Join(append(lines, o.findings...), "\n"), nil
	} else {
		lines = append(lines, tunnelLocalStatus(core).describe(core, l))
	}
	if ib.Enable {
		var native string
		switch ib.Protocol {
		case model.WireGuard, model.AmneziaWG:
			native = inspectWGIncident(ctx, owner, s, &ib)
			if ib.Protocol == model.AmneziaWG && s.NodeID > 0 && s.ClientID > 0 && s.probeAWG {
				native += "\n" + inspectAWGTransfer(ctx, owner, s, o)
			}
		case model.Telemt:
			native = inspectTelemtIncident(ctx, owner, s, &ib)
		}
		if native != "" {
			o.findings = append(o.findings, native)
			return o, strings.Join(append(lines, native), "\n"), nil
		}
	}
	if s.ClientID == 0 {
		o.findings = append(o.findings, assistantText(l, "Для проверки трафика нет назначенного клиента.", "No assigned client is available for a traffic check."))
	}
	if !ib.Enable || s.ClientID == 0 {
		return o, strings.Join(append(lines, assistantText(l, "Для проверки трафика нужно включённое подключение с назначенным клиентом.", "A traffic check requires an enabled connection and an assigned client.")), "\n"), nil
	}
	if ib.Protocol == model.VLESS && xhttpStream(ib.StreamSettings) {
		lines = append(lines, inspectActiveTransfer(ctx, owner, s, o))
		return o, strings.Join(lines, "\n"), nil
	}
	points, e := assistantProbeSeries(ctx, owner, s, 3, 200*time.Millisecond)
	var times []int64
	for _, p := range points {
		if p.Outcome != "canceled" {
			o.httpsSent++
		}
		if p.Outcome == "ok" {
			o.httpsOK++
			times = append(times, p.Elapsed.Milliseconds())
		}
	}
	if len(times) > 0 {
		o.median = medianIncident(times)
	}
	lines = append(lines, fmt.Sprintf(assistantText(l, "HTTPS через туннель: ответ 204 в %d из %d попыток.", "HTTPS through the tunnel: 204 in %d of %d attempts."), o.httpsOK, o.httpsSent))
	if len(times) > 0 {
		lines = append(lines, fmt.Sprintf(assistantText(l, "Медиана HTTPS %.0f мс.", "Median HTTPS %.0f ms."), o.median))
	}
	if e != nil {
		lines = append(lines, e.Error())
		if strings.HasPrefix(e.Error(), "probe_assignment:") {
			o.findings = append(o.findings, assistantText(l, "У назначенного клиента не подтверждён действующий доступ. Проверьте включение, срок и остаток трафика.", "The assigned client has no verified active access. Check enablement, expiration and remaining quota."))
		}
	}
	if s.activeTransfer && ib.Protocol == model.VLESS {
		lines = append(lines, inspectActiveTransfer(ctx, owner, s, o))
	}
	if s.idlePolicy != nil {
		lines = append(lines, inspectIdlePolicy(ctx, owner, s, o))
	}
	return o, strings.Join(lines, "\n"), nil
}
