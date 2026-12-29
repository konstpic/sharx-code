package service

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/konstpic/sharx-code/v2/database"
	"github.com/konstpic/sharx-code/v2/database/model"
	"gorm.io/gorm"
)

const maxDiagnosticPlacements = 8

var (
	tunnelSubject   = regexp.MustCompile(`(?i)(?:^|[^\pL])(?:туннел[ьяяюеийм]*|тоннел[ьяяюеийм]*|подключени[еяюий]+|инбаунд[а-я]*|inbound|tunnel|connection)(?:$|[^\pL])`)
	tunnelCheck     = regexp.MustCompile(`(?i)диагностик|продиагностир|не работ|не подключ|перестал работ|провер[ьить]+|проверь|что случилось|почему.+(?:пада|недоступ|обрыв|отвал|упал)|\b(?:diagnos(?:e|tics)|troubleshoot|check|not working|isn['’]t working|stopped working|unreachable|won['’]t connect|cannot connect|keeps failing)\b`)
	tunnelID        = regexp.MustCompile(`(?i)(?:туннел[ьяяюеийм]*|тоннел[ьяяюеийм]*|подключени[еяюий]+|инбаунд[а-я]*|inbound|tunnel|connection)\s*(?:(?:id|номер(?:ом)?)\s*)?[#№]?\s*(\d+)(?:$|[^\pL\pN_.-]|[.!?]$)`)
	tunnelAnswer    = regexp.MustCompile(`(?i)^\s*(?:id\s*)?[#№]?\s*([1-9][0-9]*)\s*[.!]?\s*$`)
	tunnelUnrelated = regexp.MustCompile(`(?i)маршрут|подписк|продли|переимен|создай|добавь|исключи|удали|выключи|включи|разверни|перезапуст|назначь|настрой(?:те)?\s|логирован|\b(?:routing|subscription|enable|disable|create|add|delete|restart|assign|deploy|configure)\b`)
	tunnelNoRead    = regexp.MustCompile(`(?i)не (?:проверяй|диагностируй|надо проверять)|(?:do not|don['’]t) (?:check|diagnose)`)
)

var tunnelRealCheck = regexp.MustCompile(`(?i)^\s*(?:проверь|проверить|test|check|verify)\s+(?:(?:реальный|real)\s+)?(?:https|трафик|traffic)`)

// Native worker status has an Xray process flag and host-wide supervisor counts
// for the sidecars. Neither field is a per-inbound handshake or port test.
type tunnelCoreStatus struct {
	Running          *bool `json:"running"`
	TelemtCount      *int  `json:"telemtCount"`
	AmneziaWGCount   *int  `json:"amneziawgCount"`
	TelemtRunning    *bool `json:"telemtRunning"`
	AmneziaWGRunning *bool `json:"amneziawgRunning"`
}

func tunnelCoreLabel(p model.Protocol) string {
	switch model.NormalizeProtocol(p) {
	case model.Telemt:
		return "Telemt"
	case model.AmneziaWG:
		return "AmneziaWG"
	default:
		return "Xray"
	}
}

func (s tunnelCoreStatus) describe(core, lang string) string {
	switch core {
	case "Xray":
		if s.Running != nil {
			if *s.Running {
				return assistantText(lang, "Xray запущен.", "Xray is running.")
			}
			return assistantText(lang, "Xray остановлен.", "Xray is stopped.")
		}
	case "Telemt", "AmneziaWG":
		count, on := s.TelemtCount, s.TelemtRunning
		if core == "AmneziaWG" {
			count, on = s.AmneziaWGCount, s.AmneziaWGRunning
		}
		if count != nil && *count >= 0 && (on == nil || *on == (*count > 0)) {
			return fmt.Sprintf(assistantText(lang, "экземпляров %s под управлением супервизора — %d.", "%s instances reported by the supervisor — %d."), core, *count)
		}
		if count == nil && on != nil {
			if *on {
				return core + assistantText(lang, " — супервизор сообщает о наличии экземпляров.", " — the supervisor reports instances.")
			}
			return core + assistantText(lang, " — супервизор сообщает об отсутствии экземпляров.", " — the supervisor reports no instances.")
		}
	}
	return core + assistantText(lang, " — статус ядра неизвестен.", " — core status unknown.")
}

func (s tunnelCoreStatus) telemtActive() bool {
	if s.TelemtCount != nil {
		return *s.TelemtCount > 0 && (s.TelemtRunning == nil || *s.TelemtRunning)
	}
	return s.TelemtRunning != nil && *s.TelemtRunning
}

func tunnelLocalStatus(core string) tunnelCoreStatus {
	var s tunnelCoreStatus
	switch core {
	case "Telemt":
		n := LocalTelemtSidecarCount()
		s.TelemtCount = &n
	case "AmneziaWG":
		n := 0
		panelAmneziaWgMu.Lock()
		if panelAmneziaWg != nil {
			n = panelAmneziaWg.RunningCount()
		}
		panelAmneziaWgMu.Unlock()
		s.AmneziaWGCount = &n
	default:
		on := (&XrayService{}).IsXrayRunning()
		s.Running = &on
	}
	return s
}

func tunnelRecordFacts(ib model.Inbound, checked time.Time, lang string) []string {
	protocol := model.NormalizeProtocol(ib.Protocol)
	allowed := []model.Protocol{model.VMESS, model.VLESS, model.Tunnel, model.HTTP, model.Trojan, model.Shadowsocks, model.Mixed, model.WireGuard, model.Hysteria, model.Hysteria2, model.Telemt, model.AmneziaWG, "socks", "dokodemo-door"}
	protocolLabel := assistantText(lang, "неизвестен", "unknown")
	if slices.Contains(allowed, protocol) {
		protocolLabel = string(protocol)
	}
	flag := assistantText(lang, "отключено", "disabled")
	if ib.Enable {
		flag = assistantText(lang, "включено", "enabled")
	}
	lines := []string{fmt.Sprintf(assistantText(lang, "Подключение #%d · %s · %s. Порт в конфигурации — %d.", "Inbound #%d · %s · %s. Configured port — %d."), ib.Id, protocolLabel, flag, ib.Port)}
	expiry := assistantText(lang, "без ограничения срока.", "no expiration.")
	if ib.ExpiryTime > 0 {
		until := time.UnixMilli(ib.ExpiryTime).UTC()
		expiry = until.Format(time.RFC3339) + "."
		if !until.After(checked) {
			expiry += " " + assistantText(lang, "Срок истёк.", "The expiration time has passed.")
		}
	} else if ib.ExpiryTime < 0 {
		expiry = assistantText(lang, "абсолютная дата окончания не задана.", "no absolute expiration date is set.")
	}
	lines = append(lines, assistantText(lang, "Срок действия — ", "Expiration — ")+expiry)
	if ib.Up < 0 || ib.Down < 0 || ib.Total < 0 {
		return append(lines, assistantText(lang, "Лимит или счётчики трафика имеют некорректное значение; исчерпание не проверено.", "The quota or traffic counters are invalid; exhaustion could not be determined."))
	}
	// Both counters are nonnegative int64. Their sum need not fit in int64.
	used := uint64(ib.Up) + uint64(ib.Down)
	usage := fmt.Sprintf(assistantText(lang, "Трафик по счётчикам панели — %d байт", "Panel traffic counters — %d bytes"), used)
	if ib.Total == 0 {
		usage += assistantText(lang, ", лимит не задан.", ", no quota set.")
	} else {
		usage += fmt.Sprintf(assistantText(lang, " из %d байт.", " out of %d bytes."), ib.Total)
		if used >= uint64(ib.Total) {
			usage += " " + assistantText(lang, "Лимит исчерпан.", "The quota is exhausted.")
		}
	}
	return append(lines, usage)
}

func assistantTunnelDiagnostics(ctx context.Context, owner int, state assistantConversation, lang string) (AssistantReply, bool, error) {
	goal := state.goal
	if tunnelRealCheck.MatchString(goal) {
		return AssistantReply{}, false, nil
	}
	if !tunnelSubject.MatchString(goal) || !tunnelCheck.MatchString(goal) || tunnelUnrelated.MatchString(goal) || tunnelNoRead.MatchString(goal) {
		return AssistantReply{}, false, nil
	}
	var literal string
	if a := state.answer("tunnelInbound"); a != "" {
		if m := tunnelAnswer.FindStringSubmatch(a); m != nil {
			literal = m[1]
		}
	} else if matches := tunnelID.FindAllStringSubmatch(goal, 2); len(matches) == 1 {
		literal = matches[0][1]
	}
	id, err := strconv.Atoi(literal)
	if err != nil || id < 1 {
		return askAssistant("tunnelInbound", assistantText(lang, "Какой ID подключения из этой панели проверить?", "Which inbound ID from this panel should I check?")), true, nil
	}
	db := database.GetDB().WithContext(ctx)
	var ib model.Inbound
	err = db.Select("id,tag,protocol,port,enable,expiry_time,total,up,down").Where("id=? AND user_id=?", id, owner).Take(&ib).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return AssistantReply{Text: fmt.Sprintf(assistantText(lang, "Подключение #%d недоступно в этой панели.", "Inbound #%d is unavailable in this panel."), id)}, true, nil
	}
	if err != nil {
		return AssistantReply{}, true, err
	}
	lines := tunnelRecordFacts(ib, time.Now(), lang)
	multi, err := (&SettingService{}).GetMultiNodeMode()
	if err != nil {
		return AssistantReply{}, true, err
	}
	core := tunnelCoreLabel(ib.Protocol)
	probeNode := -1
	if !multi {
		local := tunnelLocalStatus(core)
		lines = append(lines, assistantText(lang, "Размещение — локальная панель. Супервизор сообщает: ", "Placement — local panel. Supervisor reports: ")+local.describe(core, lang))
		if ib.Enable && core == "Telemt" && local.telemtActive() {
			if dc := assistantTunnelTelemtDC(ctx, nil, id, lang); dc != "" {
				lines = append(lines, dc)
			}
		}
		if local.Running != nil && *local.Running {
			probeNode = 0
		}
	} else {
		placement, n, e := tunnelWorkerStates(ctx, ib, owner, core, lang)
		if e != nil {
			return AssistantReply{}, true, e
		}
		lines = append(lines, placement...)
		probeNode = n
	}
	if ib.Enable && (ib.ExpiryTime <= 0 || ib.ExpiryTime > time.Now().UnixMilli()) && ib.Up >= 0 && ib.Down >= 0 && (ib.Total == 0 || ib.Total > 0 && uint64(ib.Up)+uint64(ib.Down) < uint64(ib.Total)) {
		suggestion, e := tunnelProbeSuggestion(ctx, owner, ib, probeNode, lang)
		if e != nil {
			return AssistantReply{}, true, e
		}
		if suggestion != "" {
			lines = append(lines, suggestion)
		}
	}
	lines = append(lines, assistantText(lang, "Статус ядра относится к машине в целом. Клиентский трафик не проверялся.", "Core status applies to the host as a whole. Client traffic was not tested."))
	return AssistantReply{Text: strings.Join(lines, "\n")}, true, nil
}

func tunnelWorkerStates(ctx context.Context, ib model.Inbound, owner int, core, lang string) ([]string, int, error) {
	id := ib.Id
	probeNode := -1
	dcRequests := 0
	db := database.GetDB().WithContext(ctx)
	q := db.Table("inbound_node_mappings m").Joins("JOIN inbounds i ON i.id=m.inbound_id").Joins("LEFT JOIN nodes n ON n.id=m.node_id").Where("i.id=? AND i.user_id=?", id, owner).Session(&gorm.Session{})
	var total struct{ Assigned, Enabled int }
	if err := q.Select("count(*) AS assigned, count(*) FILTER (WHERE n.enable) AS enabled").Scan(&total).Error; err != nil {
		return nil, -1, err
	}
	lines := []string{fmt.Sprintf(assistantText(lang, "Размещение — режим нескольких нод; назначенных нод — %d, включённых — %d.", "Placement — multi-node mode; assigned workers — %d, enabled — %d."), total.Assigned, total.Enabled)}
	if total.Assigned == 0 {
		return lines, probeNode, nil
	}
	var workers []model.Node
	if err := q.Select("m.node_id AS id,n.address,n.address_ipv6,n.ip_version,n.auth_mode,n.use_tls,n.enable").Order("n.enable DESC NULLS LAST,m.node_id").Limit(maxDiagnosticPlacements).Scan(&workers).Error; err != nil {
		return nil, -1, err
	}
	// Bounded aggregate window and at most eight placements, exclusively via the
	// management status API of the selected inbound's assigned workers.
	ctx, cancel := context.WithTimeout(ctx, 6*time.Second)
	defer cancel()
	for _, n := range workers {
		var status string
		switch {
		case !n.Enable:
			status = assistantText(lang, "отключена или недоступна в учёте панели; статус ядра не запрашивался.", "disabled or absent from panel inventory; core status was not requested.")
		case ctx.Err() != nil:
			status = assistantText(lang, "время запроса истекло; статус ядра неизвестен.", "request deadline exceeded; core status unknown.")
		default:
			raw, e := readDiagnosticWorker(ctx, &n, workerDiagnosticStatus)
			var observed tunnelCoreStatus
			if e != nil {
				status = fmt.Sprintf(assistantText(lang, "ответ API статуса недоступен (%s), состояние ядра неизвестно.", "status API unavailable (%s), core state unknown."), e.Error())
			} else if json.Unmarshal(raw, &observed) != nil {
				status = assistantText(lang, "ответ API статуса недоступен; состояние ядра неизвестно.", "status API response unavailable; core state unknown.")
			} else {
				status = observed.describe(core, lang)
				if core == "Xray" && observed.Running != nil && *observed.Running && probeNode < 0 {
					probeNode = n.Id
				}
				if ib.Enable && core == "Xray" && observed.Running != nil && *observed.Running && ctx.Err() == nil {
					status += " " + assistantTunnelListener(ctx, &n, ib.Tag, lang)
				}
				if ib.Enable && core == "Telemt" && dcRequests < 2 && ctx.Err() == nil && observed.telemtActive() {
					dcRequests++
					if dc := assistantTunnelTelemtDC(ctx, &n, id, lang); dc != "" {
						status += " " + dc
					}
				}
			}
		}
		lines = append(lines, fmt.Sprintf(assistantText(lang, "Нода #%d — %s", "Worker #%d — %s"), n.Id, status))
	}
	if total.Assigned > len(workers) {
		lines = append(lines, fmt.Sprintf(assistantText(lang, "Статусы остальных назначений (%d) в этот отчёт не включены.", "Other assignments (%d) were not inspected in this report."), total.Assigned-len(workers)))
	}
	return lines, probeNode, nil
}

// Inspect the same native transport constraints as verify_proxy with a blank
// client; no client's keys are loaded or used. The selection returns only an ID.
func tunnelProbeSuggestion(ctx context.Context, owner int, ib model.Inbound, nodeID int, lang string) (string, error) {
	unsupported := assistantText(lang, "Для проверки трафика нужен клиент этого протокола и транспорта.", "A client supporting this protocol and transport is needed to test traffic.")
	switch ib.Protocol {
	case model.WireGuard, model.AmneziaWG, model.Telemt:
		return fmt.Sprintf(assistantText(lang, "Для проверки этого протокола отправьте «Проверь туннель %s, подключение #%d».", "To run the protocol checks, send “Test the tunnel for %s, inbound #%d”."), ib.Protocol, ib.Id), nil
	}
	if ib.Protocol != model.VLESS && ib.Protocol != model.Shadowsocks {
		return unsupported, nil
	}
	if nodeID < 0 {
		return "", nil
	}
	db := database.GetDB().WithContext(ctx)
	var cfg model.Inbound
	if err := db.Select("id,protocol,port,settings,stream_settings").Where("id=? AND user_id=?", ib.Id, owner).Take(&cfg).Error; err != nil {
		return "", err
	}
	if ib.Protocol == model.VLESS && xhttpStream(cfg.StreamSettings) {
		return fmt.Sprintf(assistantText(lang, "Для проверки файла по подписке отправьте «Проверь XHTTP, подключение #%d».", "To test a download through the subscription, send “Test the tunnel for XHTTP, inbound #%d”."), ib.Id), nil
	}
	if _, err := assistantProbeOutbound(&cfg, &model.ClientEntity{}, ""); err != nil {
		return unsupported, nil
	}
	q := eligibleTunnelClient(db.Table("client_inbound_mappings m").Joins("JOIN client_entities c ON c.id=m.client_id").Where("m.inbound_id=?", ib.Id), owner)
	if ib.Protocol == model.VLESS {
		q = q.Where("c.uuid<>''")
	} else {
		q = q.Where("c.password<>''")
	}
	var clientID int
	if err := q.Select("c.id").Order("c.id").Limit(1).Scan(&clientID).Error; err != nil {
		return "", err
	}
	if clientID == 0 {
		return assistantText(lang, "Для штатной HTTPS-проверки панели не найден включённый назначенный клиент с доступным сроком и лимитом.", "No enabled, assigned client with usable access was found for the panel's HTTPS check."), nil
	}
	cmd := fmt.Sprintf(assistantText(lang, "Проверь HTTPS через подключение #%d для клиента #%d", "Check HTTPS through inbound #%d for client #%d"), ib.Id, clientID)
	if nodeID > 0 {
		cmd += fmt.Sprintf(assistantText(lang, " на ноде #%d", " on node #%d"), nodeID)
	}
	series := fmt.Sprintf(assistantText(lang, "Сними базовый замер подключения #%d для клиента #%d", "Record a baseline measurement for inbound #%d for client #%d"), ib.Id, clientID)
	if nodeID > 0 {
		series += fmt.Sprintf(assistantText(lang, " на ноде #%d", " on node #%d"), nodeID)
	}
	return fmt.Sprintf(assistantText(lang, "Для отдельной проверки отправьте «%s». Для проверки периодических сбоев — «%s».", "For a single traffic check, send “%s”. For intermittent failures, send “%s”."), cmd, series), nil
}

var tunnelProbeCommand = regexp.MustCompile(`(?i)^\s*(?:проверь\s+(?:реальный\s+)?(?:трафик|https(?:-запрос)?)\s+через\s+подключение|(?:check|test|verify)\s+(?:real\s+)?(?:traffic|https)\s+through\s+(?:the\s+)?inbound)\s*[#№]?\s*([1-9][0-9]*)\s+(?:для\s+клиента|for\s+(?:the\s+)?client)\s*[#№]?\s*([1-9][0-9]*)(?:\s+(?:на\s+ноде|on\s+(?:the\s+)?node)\s*[#№]?\s*([1-9][0-9]*))?[.!]?\s*$`)

// A fresh, explicit operator request may propose this separate native test.
// The diagnostic read itself never starts a probe or uses a client's credentials.
func (a *Assistant) tunnelProbeRequest(ctx context.Context, actor, owner int, goal, lang string) (AssistantReply, bool, error) {
	m := tunnelProbeCommand.FindStringSubmatch(goal)
	if m == nil {
		return AssistantReply{}, false, nil
	}
	ib, e1 := strconv.Atoi(m[1])
	cl, e2 := strconv.Atoi(m[2])
	node := 0
	var e3 error
	if m[3] != "" {
		node, e3 = strconv.Atoi(m[3])
	}
	if e1 != nil || e2 != nil || e3 != nil {
		return AssistantReply{Text: assistantText(lang, "Проверьте ID выбранных объектов.", "Check the selected object IDs.")}, true, nil
	}
	return a.tunnelCheckPlan(ctx, actor, owner, AssistantStep{Tool: "verify_proxy", InboundID: ib, ClientID: cl, NodeID: node}, lang)
}

func (a *Assistant) tunnelCheckPlan(ctx context.Context, actor, owner int, step AssistantStep, lang string) (AssistantReply, bool, error) {
	ib, cl, node := step.InboundID, step.ClientID, step.NodeID
	multi, err := (&SettingService{}).GetMultiNodeMode()
	if err != nil {
		return AssistantReply{}, true, err
	}
	if !multi && node != 0 {
		return assistantNodeModeReply(lang), true, nil
	}
	db := database.GetDB().WithContext(ctx)
	const missingRU = "Для проверки требуются включённые подключение и назначенный ему клиент из этой панели с действующим сроком и доступным лимитом."
	const missingEN = "The check requires an enabled inbound and assigned client in this panel with unexpired access and remaining quota."
	q := db.Table("client_inbound_mappings m").Joins("JOIN inbounds i ON i.id=m.inbound_id").Joins("JOIN client_entities c ON c.id=m.client_id").
		Where("m.inbound_id=? AND m.client_id=? AND i.user_id=? AND i.enable AND (i.expiry_time<=0 OR i.expiry_time>?) AND (i.total=0 OR i.up::numeric + i.down::numeric < i.total)", ib, cl, owner, time.Now().UnixMilli())
	var cfg model.Inbound
	q = eligibleTunnelClient(q, owner).Where("(i.protocol=? AND c.uuid<>'') OR (i.protocol=? AND c.password<>'') OR i.protocol IN ?", model.VLESS, model.Shadowsocks, []model.Protocol{model.WireGuard, model.AmneziaWG, model.Telemt})
	res := q.Select("i.id,i.port,i.protocol,i.settings,i.stream_settings").Limit(1).Scan(&cfg)
	if res.Error != nil {
		return AssistantReply{}, true, res.Error
	}
	if res.RowsAffected != 1 {
		return AssistantReply{Text: assistantText(lang, missingRU, missingEN)}, true, nil
	}
	native := cfg.Protocol == model.WireGuard || cfg.Protocol == model.AmneziaWG || cfg.Protocol == model.Telemt || cfg.Protocol == model.VLESS && xhttpStream(cfg.StreamSettings)
	if !native {
		if _, err := assistantProbeOutbound(&cfg, &model.ClientEntity{}, ""); err != nil {
			return AssistantReply{Text: assistantText(lang, "Для этого протокола или транспорта нужен соответствующий клиент.", "This protocol or transport needs a compatible client.")}, true, nil
		}
	}
	if multi {
		placements := db.Table("inbound_node_mappings m").Joins("JOIN nodes n ON n.id=m.node_id AND n.enable").Where("m.inbound_id=?", ib)
		if node > 0 {
			placements = placements.Where("n.id=?", node)
		}
		var ids []int
		if err := placements.Limit(2).Pluck("m.node_id", &ids).Error; err != nil {
			return AssistantReply{}, true, err
		}
		if len(ids) != 1 {
			return AssistantReply{Text: assistantText(lang, "Укажите ID одной включённой ноды, назначенной этому подключению.", "Specify one enabled worker assigned to this inbound.")}, true, nil
		}
		node = ids[0]
	}
	step.NodeID = node
	if native && step.Tool == "verify_proxy" {
		step.Tool = "inspect_connection_path"
		step.measurementLang = lang
		return a.incidentPlan(ctx, actor, owner, []AssistantStep{step}, true, false, lang)
	}
	if native {
		return AssistantReply{Text: fmt.Sprintf(assistantText(lang, "Для %s доступна разовая протокольная проверка: «Проверь туннель %s, подключение #%d».", "A single protocol check is available for %s: “Test the tunnel for %s, inbound #%d”."), cfg.Protocol, cfg.Protocol, ib)}, true, nil
	}
	if step.Tool == "measure_tunnel" {
		if err := prepareMeasurement(ctx, owner, &step, lang); err != nil {
			return AssistantReply{}, true, err
		}
	}
	steps := []AssistantStep{step}
	if err := validateAssistantPlan(owner, assistantInventory{Multi: multi}, steps); err != nil {
		return AssistantReply{}, true, err
	}
	reply, err := a.proposal(ctx, actor, owner, lang, steps)
	if err == nil && step.Tool == "measure_tunnel" {
		reply.Text += "\n" + measurementPreview(step, lang)
	}
	return reply, true, err
}

func eligibleTunnelClient(q *gorm.DB, owner int) *gorm.DB {
	return q.Where("c.user_id=? AND c.enable AND coalesce(c.status,'') NOT IN ('expired_time','expired_traffic')", owner).
		Where("(c.expiry_time<=0 OR c.expiry_time>?) AND c.up>=0 AND c.down>=0 AND (c.total_gb=0 OR (c.up::numeric+c.down::numeric)<floor(c.total_gb::numeric * 1073741824))", time.Now().UnixMilli())
}
