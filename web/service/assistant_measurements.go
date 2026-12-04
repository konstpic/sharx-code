package service

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/url"
	"regexp"
	"slices"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/konstpic/sharx-code/v2/database"
	"github.com/konstpic/sharx-code/v2/database/model"
	"gorm.io/gorm"
)

const measurementTable = "assistant_tunnel_measurements"

var (
	measurementNoun      = regexp.MustCompile(`(?i)(замер|измерени|измерь|измерить|baseline|remeasur|measurements?|measure\b|recheck\b|benchmark)`)
	measurementRun       = regexp.MustCompile(`(?i)(?:^|[\s,])(?:сними|снимите|сделай(?:те)?|замерь(?:те)?|измерь(?:те)?|запусти(?:те)?|проведи(?:те)?|повтори(?:те)?|проверь(?:те)?|take|run|repeat|record|measure|remeasure|check|test|recheck)(?:[\s,]|$)`)
	measurementQuality   = regexp.MustCompile(`(?i)(потер[ьяию]|скачк|скачок|задержк|латентност|джиттер|jitter|latency|packet loss|spikes?)`)
	measurementReadLead  = regexp.MustCompile(`(?i)^\s*(?:покажи|прочитай|почему|объясни|как |найди|история|результаты|проверь\s+историю|show|explain|why |how |check\s+the\s+history)`)
	measurementRead      = regexp.MustCompile(`(?i)(истори|сравн|сопостав|результат|history|compare|results)`)
	measurementBaseline  = regexp.MustCompile(`(?i)(базов|исходн|до изменени|baseline|initial)`)
	measurementNegative  = regexp.MustCompile(`(?i)(?:^|\s)(?:не\s+(?:измер|провер|запуск|запу|сним|повтор|делай|надо)|без\s+(?:запуска|новых?\s+замер)|не\s+нуж[а-я]*\s+запуск|do not|don.t|without|never)(?:[а-яa-z]*)(?:[\s.,]|$)`)
	measurementHelp      = regexp.MustCompile(`(?i)^\s*(?:как(?:\s+мне)?\s+(?:снять|сделать|провести|запустить|измерить|замерить|повторить)|how\s+(?:can|do|to))`)
	measurementInboundID = regexp.MustCompile(`(?i)(?:подключени[а-я]*|туннел[а-я]*|inbounds?|tunnels?|listeners?)\s*(?:[#№]|id|номер(?:ом)?)?\s*([0-9]+)\b`)
)

func measurementID(pattern *regexp.Regexp, goal string) int {
	id := 0
	for _, m := range pattern.FindAllStringSubmatch(goal, -1) {
		n, e := strconv.Atoi(m[1])
		if e != nil || n < 1 || id != 0 && id != n {
			return -1
		}
		id = n
	}
	return id
}

func (a *Assistant) tunnelMeasurementRequest(ctx context.Context, actor, owner int, state assistantConversation, lang string) (AssistantReply, bool, error) {
	goal := state.goal
	if !(measurementNoun.MatchString(goal) || measurementQuality.MatchString(goal)) || !regexpMeasurementResource.MatchString(goal) {
		return AssistantReply{}, false, nil
	}
	read := measurementRead.MatchString(goal) || measurementReadLead.MatchString(goal)
	run := measurementRun.MatchString(goal) && !measurementNegative.MatchString(goal) && !measurementHelp.MatchString(goal) && !measurementReadLead.MatchString(goal)
	if !run && !read {
		return AssistantReply{Text: assistantText(lang, "Для новой серии отправьте «Сними базовый замер подключения #ID для клиента #ID» или «Повтори замер подключения #ID для клиента #ID». В режиме нод добавьте «на ноде #ID». Для чтения — «Покажи историю замеров» с теми же ID.", "To record a series ask “Record a baseline measurement for inbound #ID for client #ID” or “Repeat the measurement for inbound #ID for client #ID”. In worker mode add “on node #ID”. To read saved data use “Show measurement history” with the same IDs.")}, true, nil
	}
	count, interval, err := assistantMeasurementWindow(goal)
	if err != nil {
		return AssistantReply{Text: assistantText(lang, "Укажите от 2 до 8 попыток и интервал от 0 до 2 секунд.", "Specify 2–8 attempts and an interval of 0–2 seconds.")}, true, nil
	}
	targetID := func(re *regexp.Regexp) int {
		if n := measurementID(re, state.answer("measurementTarget")); n != 0 {
			return n
		}
		return measurementID(re, goal)
	}
	step := AssistantStep{Tool: "measure_tunnel", InboundID: targetID(measurementInboundID), ClientID: targetID(assistantReferenceNames["clients"]), NodeID: targetID(assistantReferenceNames["nodes"]), AttemptCount: count, IntervalMs: int(interval.Milliseconds())}
	if step.InboundID > 0 && step.ClientID == 0 && run {
		ids, e := measurementEligibleClients(ctx, owner, step.InboundID)
		if e != nil {
			return AssistantReply{}, true, e
		}
		switch len(ids) {
		case 0:
			return AssistantReply{Text: assistantText(lang, "Для подключения не найден назначенный клиент с доступным сроком, лимитом и учётными данными для HTTPS-проверки панели.", "No assigned client with usable access and credentials for the panel HTTPS check was found for this inbound.")}, true, nil
		case 1:
			step.ClientID = ids[0]
		default:
			return askAssistant("measurementTarget", fmt.Sprintf(assistantText(lang, "Уточните клиента для подключения #%d. Доступные ID (до 5): %v. Ответьте «клиент #ID».", "Choose a client for inbound #%d. Available IDs (up to 5): %v. Reply “client #ID”."), step.InboundID, ids)), true, nil
		}
	}
	if step.InboundID <= 0 || step.ClientID <= 0 || step.NodeID < 0 {
		return askAssistant("measurementTarget", assistantText(lang, "Укажите одно подключение и назначенного ему клиента, например «подключение #4, клиент #1, нода #2».", "Specify one inbound and its assigned client, for example “inbound #4, client #1, node #2”.")), true, nil
	}
	if run {
		step.MeasurementPurpose = "recheck"
		if measurementBaseline.MatchString(goal) {
			step.MeasurementPurpose = "baseline"
		}
		return a.tunnelCheckPlan(ctx, actor, owner, step, lang)
	}
	multi, e := (&SettingService{}).GetMultiNodeMode()
	if e != nil {
		return AssistantReply{}, true, e
	}
	if multi && step.NodeID == 0 {
		return askAssistant("measurementTarget", assistantText(lang, "Укажите подключение, клиента и ноду с их ID для чтения истории.", "Specify the inbound, client and worker IDs for the history.")), true, nil
	}
	key, e := measurementTargetKey(ctx, owner, step)
	if errors.Is(e, errMeasurementTarget) {
		return AssistantReply{Text: assistantText(lang, "Этот маршрут измерений недоступен в текущей конфигурации.", "This measurement path is unavailable in the current configuration.")}, true, nil
	}
	if e != nil {
		return AssistantReply{}, true, e
	}
	step.measurementTarget = key
	r, e := measurementHistory(ctx, owner, step, lang, goal)
	return AssistantReply{Text: r}, true, e
}

func measurementEligibleClients(ctx context.Context, owner, ib int) ([]int, error) {
	q := database.GetDB().WithContext(ctx).Table("client_inbound_mappings m").Joins("JOIN inbounds i ON i.id=m.inbound_id").Joins("JOIN client_entities c ON c.id=m.client_id").
		Where("m.inbound_id=? AND i.user_id=?", ib, owner).
		Where("(i.protocol=? AND c.uuid<>'') OR (i.protocol=? AND c.password<>'')", model.VLESS, model.Shadowsocks)
	var ids []int
	e := eligibleTunnelClient(q, owner).Order("c.id").Limit(5).Pluck("c.id", &ids).Error
	return ids, e
}

var regexpMeasurementResource = regexp.MustCompile(`(?i)(?:подключени[а-я]*|туннел[а-я]*|inbound|tunnel)`)
var errMeasurementTarget = errors.New("measurement target unavailable or changed; request a fresh plan")

// Select only identity/placement columns. Neither secrets nor the worker URL leave this function.
func measurementTargetKey(ctx context.Context, owner int, s AssistantStep) (string, error) {
	db := database.GetDB().WithContext(ctx)
	var ib model.Inbound
	q := db.Table("inbounds i").Joins("JOIN client_inbound_mappings m ON m.inbound_id=i.id").Joins("JOIN client_entities c ON c.id=m.client_id").
		Where("i.id=? AND c.id=? AND i.user_id=? AND c.user_id=?", s.InboundID, s.ClientID, owner, owner).Select("i.listen,i.port,i.protocol").Limit(1).Scan(&ib)
	if q.Error != nil {
		return "", q.Error
	}
	if q.RowsAffected != 1 {
		return "", errMeasurementTarget
	}
	multi, e := (&SettingService{}).GetMultiNodeMode()
	if e != nil {
		return "", e
	}
	if multi != (s.NodeID > 0) {
		return "", errMeasurementTarget
	}
	host := ib.Listen
	if multi {
		var address string
		q = db.Table("nodes n").Joins("JOIN inbound_node_mappings m ON m.node_id=n.id").Where("n.id=? AND m.inbound_id=?", s.NodeID, s.InboundID).Select("n.address").Limit(1).Scan(&address)
		if q.Error != nil {
			return "", q.Error
		}
		if q.RowsAffected != 1 {
			return "", errMeasurementTarget
		}
		u, e := url.Parse(address)
		if e != nil || u.Hostname() == "" {
			return "", errMeasurementTarget
		}
		host = u.Hostname()
	} else if host == "" || host == "0.0.0.0" || host == "::" {
		host = "127.0.0.1"
	}
	// Version the sampler and destination. Endpoint identities are opaque at rest.
	return fmt.Sprintf("%x", sha256.Sum256([]byte("https-v1:gstatic/generate_204|"+string(ib.Protocol)+"|"+net.JoinHostPort(strings.ToLower(host), strconv.Itoa(ib.Port))))), nil
}

func validMeasurementStep(s AssistantStep) bool {
	return s.InboundID > 0 && s.ClientID > 0 && s.NodeID >= 0 && (s.MeasurementPurpose == "baseline" || s.MeasurementPurpose == "recheck") && s.AttemptCount >= 2 && s.AttemptCount <= 8 && s.IntervalMs >= 0 && s.IntervalMs <= 2000 && uuid.Validate(s.measurementKey) == nil && len(s.measurementTarget) == 64
}

func prepareMeasurement(ctx context.Context, owner int, s *AssistantStep, lang string) error {
	key, e := measurementTargetKey(ctx, owner, *s)
	if e != nil {
		return e
	}
	s.measurementTarget, s.measurementKey, s.measurementLang = key, uuid.NewString(), lang
	return nil
}

func measurementPreview(s AssistantStep, lang string) string {
	purpose := assistantText(lang, "Повторный замер", "Repeat measurement")
	if s.MeasurementPurpose == "baseline" {
		purpose = assistantText(lang, "Базовый замер", "Baseline measurement")
	}
	node := assistantText(lang, "локально", "local")
	if s.NodeID > 0 {
		node = fmt.Sprintf(assistantText(lang, "нода #%d", "worker #%d"), s.NodeID)
	}
	return fmt.Sprintf(assistantText(lang, "%s · подключение #%d · клиент #%d · %s. После подтверждения — %d HTTPS-запросов к www.gstatic.com/generate_204, пауза %g с между попытками. Сохраняются длительности и результаты HTTPS. Потери IP-пакетов и сетевой jitter этим способом не измеряются.", "%s · inbound #%d · client #%d · %s. On confirmation, send %d HTTPS requests to www.gstatic.com/generate_204 with %g s between attempts. HTTPS outcomes and durations are saved. IP packet loss and network jitter are not measured."), purpose, s.InboundID, s.ClientID, node, s.AttemptCount, float64(s.IntervalMs)/1000)
}

type measurementPoint struct {
	At      time.Time `json:"at"`
	MS      int64     `json:"ms"`
	Outcome string    `json:"outcome"`
	HTTP    int       `json:"http,omitempty"`
	Phase   string    `json:"phase,omitempty"`
}

type measurementRunRow struct {
	ID                       int64
	StartedAt                time.Time
	Baseline                 bool
	AttemptCount, IntervalMs int
	Samples                  string
	Interruption             string
}

type measurementSampler func(context.Context, int, AssistantStep, int, time.Duration) ([]assistantProbeSample, error)

func measurementScope(ctx context.Context, owner int, s AssistantStep) *gorm.DB {
	return database.GetDB().WithContext(ctx).Table(measurementTable).Where("owner_id=? AND inbound_id=? AND client_id=? AND node_id IS NOT DISTINCT FROM NULLIF(?,0) AND target_key=?", owner, s.InboundID, s.ClientID, s.NodeID, s.measurementTarget)
}

func executeTunnelMeasurement(ctx context.Context, owner int, s AssistantStep, sample measurementSampler) (int, string, error) {
	if !validMeasurementStep(s) {
		return 0, "", errMeasurementTarget
	}
	key, e := measurementTargetKey(ctx, owner, s)
	if e != nil {
		return 0, "", e
	}
	if key != s.measurementTarget {
		return 0, "", errMeasurementTarget
	}
	var row measurementRunRow
	q := measurementScope(ctx, owner, s).Where("run_key=?", s.measurementKey).Limit(1).Scan(&row)
	if q.Error != nil {
		return 0, "", q.Error
	}
	if q.RowsAffected == 1 {
		report, e := measurementReport(ctx, owner, s, row, s.measurementLang)
		return s.InboundID, report, e
	}
	started := time.Now().UTC()
	samples, probeErr := sample(ctx, owner, s, s.AttemptCount, time.Duration(s.IntervalMs)*time.Millisecond)
	points := make([]measurementPoint, 0, len(samples))
	for _, p := range samples {
		if len(points) >= s.AttemptCount || p.Elapsed < 0 || p.StartedAt.IsZero() || !slices.Contains([]string{"ok", "timeout", "tls", "http_status", "network", "canceled"}, p.Outcome) || p.Outcome == "ok" && p.HTTPStatus != 204 {
			return 0, "", errors.New("invalid measurement sample")
		}
		point := measurementPoint{At: p.StartedAt.UTC(), MS: p.Elapsed.Milliseconds(), Outcome: p.Outcome}
		if p.HTTPStatus >= 100 && p.HTTPStatus <= 599 {
			point.HTTP = p.HTTPStatus
		}
		if p.Outcome != "ok" && slices.Contains([]string{"proxy_connect", "destination_tls", "response_headers"}, p.Phase) {
			point.Phase = p.Phase
		}
		points = append(points, point)
	}
	if len(points) > 0 {
		started = points[0].At
	}
	interruption := ""
	if probeErr != nil {
		code, _, _ := strings.Cut(probeErr.Error(), ":")
		if !slices.Contains([]string{"probe_node", "probe_assignment", "probe_config", "probe_config_file", "probe_local_listener", "probe_process_start", "probe_process_exit", "probe_canceled", "probe_timeout"}, code) {
			code = "probe_unavailable"
		}
		interruption = code
	} else if len(points) != s.AttemptCount {
		interruption = "probe_incomplete"
	}
	data, e := json.Marshal(points)
	if e != nil {
		return 0, "", e
	}
	// A browser disconnect cancels further traffic. Preserve already observed attempts.
	save, done := context.WithTimeout(context.WithoutCancel(ctx), 3*time.Second)
	defer done()
	key, e = measurementTargetKey(save, owner, s)
	if e != nil {
		return 0, "", e
	}
	if key != s.measurementTarget {
		return 0, "", errMeasurementTarget
	}
	db := database.GetDB().WithContext(save)
	e = db.Exec("INSERT INTO assistant_tunnel_measurements (run_key,owner_id,inbound_id,client_id,node_id,target_key,baseline,started_at,attempt_count,interval_ms,samples,interruption) VALUES (?,?,?,?,NULLIF(?,0),?,?,?,?,?,?::jsonb,?) ON CONFLICT (run_key) DO NOTHING", s.measurementKey, owner, s.InboundID, s.ClientID, s.NodeID, s.measurementTarget, s.MeasurementPurpose == "baseline", started, s.AttemptCount, s.IntervalMs, string(data), interruption).Error
	if e != nil {
		return 0, "", e
	}
	if e := measurementScope(save, owner, s).Where("run_key=?", s.measurementKey).Take(&row).Error; e != nil {
		return 0, "", e
	}
	report, e := measurementReport(save, owner, s, row, s.measurementLang)
	return s.InboundID, report, e
}

type measurementStats struct {
	attempts, success, fail, canceled int
	times                             []int64
	median, max                       float64
	points                            []measurementPoint
}

func measurementSummary(r measurementRunRow) (measurementStats, error) {
	var st measurementStats
	if err := json.Unmarshal([]byte(r.Samples), &st.points); err != nil {
		return st, err
	}
	for _, p := range st.points {
		if p.Outcome == "canceled" {
			st.canceled++
			continue
		}
		st.attempts++
		if p.Outcome == "ok" && p.HTTP == 204 {
			st.success++
			st.times = append(st.times, p.MS)
		} else {
			st.fail++
		}
	}
	sort.Slice(st.times, func(i, j int) bool { return st.times[i] < st.times[j] })
	if n := len(st.times); n > 0 {
		st.median = (float64(st.times[(n-1)/2]) + float64(st.times[n/2])) / 2
		st.max = float64(st.times[n-1])
	}
	return st, nil
}

func measurementRowText(r measurementRunRow, st measurementStats, lang string, detail bool) string {
	kind := assistantText(lang, "повторный", "repeat")
	if r.Baseline {
		kind = assistantText(lang, "базовый", "baseline")
	}
	line := fmt.Sprintf("%s · %s · HTTPS 204 %d/%d", r.StartedAt.UTC().Format("2006-01-02 15:04:05 UTC"), kind, st.success, st.attempts)
	line += fmt.Sprintf(assistantText(lang, " · окно %d × %g с", " · window %d × %g s"), r.AttemptCount, float64(r.IntervalMs)/1000)
	if st.attempts > 0 {
		line += fmt.Sprintf(assistantText(lang, " · неуспешные HTTPS %.1f%%", " · unsuccessful HTTPS %.1f%%"), 100*float64(st.fail)/float64(st.attempts))
	}
	if st.success > 0 {
		line += fmt.Sprintf(assistantText(lang, " · медиана %.1f мс · максимум %.0f мс", " · median %.1f ms · maximum %.0f ms"), st.median, st.max)
	}
	if st.canceled > 0 {
		line += fmt.Sprintf(assistantText(lang, " · отменено %d", " · canceled %d"), st.canceled)
	}
	if r.Interruption != "" {
		line += assistantText(lang, " · прервано: ", " · interrupted: ") + r.Interruption
	}
	if detail && len(st.points) > 0 {
		vals := make([]string, 0, len(st.points))
		for _, p := range st.points {
			result := p.Outcome
			if p.HTTP != 0 {
				result = strconv.Itoa(p.HTTP)
			}
			if p.Phase != "" {
				result += "@" + p.Phase
			}
			vals = append(vals, fmt.Sprintf("%s · %s · %d", p.At.UTC().Format("15:04:05.000"), result, p.MS))
		}
		line += "\n" + assistantText(lang, "Попытки (UTC · результат · мс)\n", "Attempts (UTC · result · ms)\n") + strings.Join(vals, "\n")
	}
	return line
}

func measurementReport(ctx context.Context, owner int, s AssistantStep, r measurementRunRow, lang string) (string, error) {
	st, e := measurementSummary(r)
	if e != nil {
		return "", e
	}
	lines := []string{measurementRowText(r, st, lang, true)}
	if !r.Baseline {
		var base measurementRunRow
		q := measurementScope(ctx, owner, s).Where("baseline AND attempt_count=? AND interval_ms=? AND (started_at,id)<(?,?) AND jsonb_array_length(samples)>0", r.AttemptCount, r.IntervalMs, r.StartedAt, r.ID).Order("started_at DESC, id DESC").Limit(1).Scan(&base)
		if q.Error != nil {
			return "", q.Error
		}
		if q.RowsAffected == 0 {
			lines = append(lines, assistantText(lang, "Для этого маршрута и окна нет более ранней базовой серии. Снимите базовый замер для последующего сравнения.", "No earlier baseline for this route and window. Record a baseline for subsequent comparisons."))
		} else {
			bs, e := measurementSummary(base)
			if e != nil {
				return "", e
			}
			lines = append(lines, assistantText(lang, "Базовая серия — ", "Baseline series — ")+measurementRowText(base, bs, lang, false))
			if st.success > 0 && bs.success > 0 {
				lines = append(lines, fmt.Sprintf(assistantText(lang, "Изменение медианы %+.1f мс, максимума %+.1f мс.", "Median change %+.1f ms, maximum change %+.1f ms."), st.median-bs.median, st.max-bs.max))
			}
			if verdict := measurementVerdict(bs, st, r.AttemptCount, lang); verdict != "" {
				lines = append(lines, verdict)
			}
			if st.attempts > 0 && bs.attempts > 0 {
				delta := 100 * (float64(st.fail)/float64(st.attempts) - float64(bs.fail)/float64(bs.attempts))
				lines = append(lines, fmt.Sprintf(assistantText(lang, "Изменение доли неуспешных HTTPS-попыток %+.1f п.п.", "Change in unsuccessful HTTPS attempts %+.1f percentage points."), delta))
			}
		}
	}
	lines = append(lines, measurementAdvice(st, lang)...)
	lines = append(lines, assistantText(lang, "Время включает HTTPS через туннель. Потери IP-пакетов и сетевой jitter этим способом не измеряются.", "Times include HTTPS through the tunnel. This sampler does not measure IP packet loss or network jitter."))
	return strings.Join(lines, "\n"), nil
}

func measurementHistory(ctx context.Context, owner int, s AssistantStep, lang, goal string) (string, error) {
	days, err := measurementDates(goal)
	if err != nil {
		return assistantText(lang, "Укажите одну или две даты в UTC, например 2026-03-01 и 2026-03-06.", "Specify one or two UTC dates, for example 2026-03-01 and 2026-03-06."), nil
	}
	scoped := func() *gorm.DB {
		q := measurementScope(ctx, owner, s)
		if measurementCount.MatchString(goal) || measurementPauseKeyword.MatchString(goal) {
			q = q.Where("attempt_count=? AND interval_ms=?", s.AttemptCount, s.IntervalMs)
		}
		return q
	}
	if len(days) == 2 {
		return measurementDayComparison(scoped, days, lang)
	}
	q := scoped()
	if len(days) == 1 {
		q = q.Where("started_at>=? AND started_at<?", days[0], days[0].AddDate(0, 0, 1))
	}
	var rows []measurementRunRow
	q = q.Order("started_at DESC, id DESC").Limit(10).Find(&rows)
	if q.Error != nil {
		return "", q.Error
	}
	if len(rows) == 0 {
		return assistantText(lang, "Для выбранного маршрута пока нет сохранённых замеров.", "No saved measurements for this path."), nil
	}
	report, e := measurementReport(ctx, owner, s, rows[0], lang)
	if e != nil {
		return "", e
	}
	lines := []string{assistantText(lang, "Последняя серия", "Latest series"), report}
	if len(rows) > 1 {
		lines = append(lines, assistantText(lang, "Предыдущие серии (до 9)", "Previous series (up to 9)"))
		for _, r := range rows[1:] {
			st, e := measurementSummary(r)
			if e != nil {
				return "", e
			}
			lines = append(lines, measurementRowText(r, st, lang, false))
		}
	}
	return strings.Join(lines, "\n"), nil
}

var measurementDay = regexp.MustCompile(`\b(?:\d{4}-\d{1,2}-\d{1,2}|\d{1,2}\.\d{1,2}\.\d{4})\b`)

func measurementDates(goal string) ([]time.Time, error) {
	var out []time.Time
	for _, raw := range measurementDay.FindAllString(goal, 3) {
		layout := "2006-1-2"
		if strings.Contains(raw, ".") {
			layout = "2.1.2006"
		}
		t, err := time.Parse(layout, raw)
		if err != nil {
			return nil, err
		}
		if !slices.Contains(out, t) {
			out = append(out, t)
		}
	}
	if len(out) > 2 {
		return nil, errors.New("choose up to two dates")
	}
	slices.SortFunc(out, func(a, b time.Time) int { return a.Compare(b) })
	return out, nil
}

// Select the most recent pair with the same window on the two requested UTC days.
func measurementDayComparison(scope func() *gorm.DB, days []time.Time, lang string) (string, error) {
	var rows [2]measurementRunRow
	first := scope().Where("started_at>=? AND started_at<?", days[0], days[0].AddDate(0, 0, 1))
	second := scope().Where("started_at>=? AND started_at<?", days[1], days[1].AddDate(0, 0, 1))
	second = second.Where("(attempt_count,interval_ms) IN (?)", first.Session(&gorm.Session{}).Select("attempt_count,interval_ms"))
	q := second.Order("started_at DESC,id DESC").Limit(1).Scan(&rows[1])
	if q.Error != nil {
		return "", q.Error
	}
	if q.RowsAffected == 0 {
		return assistantText(lang, "На эти даты нет пары сохранённых серий с одинаковым маршрутом и окном.", "No pair of saved series with the same path and window on those dates."), nil
	}
	q = first.Where("attempt_count=? AND interval_ms=?", rows[1].AttemptCount, rows[1].IntervalMs).Order("started_at DESC,id DESC").Limit(1).Scan(&rows[0])
	if q.Error != nil {
		return "", q.Error
	}
	if q.RowsAffected == 0 {
		return "", gorm.ErrRecordNotFound
	}
	var stats [2]measurementStats
	out := []string{assistantText(lang, "Последние сопоставимые серии в каждую из двух дат (UTC)", "Latest comparable series on each of the two dates (UTC)")}
	for i, r := range rows {
		st, e := measurementSummary(r)
		if e != nil {
			return "", e
		}
		stats[i] = st
		out = append(out, measurementRowText(r, st, lang, true))
	}
	a, b := stats[0], stats[1]
	if a.success > 0 && b.success > 0 {
		out = append(out, fmt.Sprintf(assistantText(lang, "Изменение медианы %+.1f мс, максимума %+.1f мс.", "Median change %+.1f ms, maximum change %+.1f ms."), b.median-a.median, b.max-a.max))
	}
	if a.attempts > 0 && b.attempts > 0 {
		delta := 100 * (float64(b.fail)/float64(b.attempts) - float64(a.fail)/float64(a.attempts))
		out = append(out, fmt.Sprintf(assistantText(lang, "Изменение доли неуспешных HTTPS-попыток %+.1f п.п.", "Change in unsuccessful HTTPS attempts %+.1f percentage points."), delta))
	}
	out = append(out, assistantText(lang, "Проверьте повторяемость разницы ещё одной серией с тем же окном. Потери IP-пакетов этими HTTPS-запросами не измеряются.", "Repeat with the same window to check whether the difference persists. These HTTPS requests do not measure IP packet loss."))
	return strings.Join(out, "\n"), nil
}
