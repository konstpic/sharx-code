package service

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/konstpic/sharx-code/v2/database"
	"github.com/konstpic/sharx-code/v2/database/model"
	"github.com/konstpic/sharx-code/v2/util/pairing_outbound"
)

const diagnosticTail = 100
const diagnosticBytes = 256 << 10

var (
	diagnosticTopic         = regexp.MustCompile(`(?i)(?:^|[^\pL])(?:лог(?:и|ах|ов|ам|е)?|журнал[а-я]*|ошиб[а-я]*|diagnos(?:e|tics)|log[s]?|errors?|warnings?)(?:$|[^\pL])`)
	diagnosticWorker        = regexp.MustCompile(`(?i)(?:^|[^\pL])(?:нод[а-я]*|уз(?:ел|ла|ле|лу)|воркер[а-я]*|node[s]?|worker[s]?)(?:$|[^\pL])`)
	diagnosticDifferentTask = regexp.MustCompile(`(?i)настройк|как (?:включ|настро|поменя|посмотр)|уровень лог|установи|включи|выключи|отключи|перезапуст|перезагрузи|исправь|удали|очисти|очищай|включай|назначь|создай|добавь|подключи|поменяй|обнови|logging settings|how (?:to|can)|log level|\b(?:enable|disable|install|restart|fix|clear|delete|configure|change|set|add|create|deploy)\b`)
	diagnosticTargetID      = regexp.MustCompile(`(?i)(?:нод[а-я]*|уз(?:ел|ла|ле|лу)|воркер[а-я]*|worker|node)\s*(?:[#№]|id|номер(?:ом)?)?\s*(\d+)(?:$|[^\pL\pN_-])`)
	diagnosticCoreTests     = []*regexp.Regexp{regexp.MustCompile(`(?i)\bxray\b|иксрей`), regexp.MustCompile(`(?i)\btelemt\b|телемт`), regexp.MustCompile(`(?i)\b(?:awg|amneziawg)\b|амнезия`)}
	diagnosticCores         = []string{"xray", "telemt", "amneziawg"}
	diagnosticLabels        = []string{"Xray", "Telemt", "AmneziaWG"}
)

var diagnosticSkip = regexp.MustCompile(`(?i)(?:не|не нужно|не надо)\s+(?:читай|читать|смотри|проверяй|анализируй)|(?:do not|don['’]t|never)\s+(?:read|check|inspect|analy[sz]e)|(?:балансир|balancer)`)

type diagnosticClass struct {
	ru, en  string
	pattern *regexp.Regexp
}

// Each warning/error line may match multiple signatures. Never copy matched
// text: paths, peers, users, target names and keys can all occur in a message.
var diagnosticClasses = [...]diagnosticClass{
	{"тайм-аут", "timeout", regexp.MustCompile(`(?i)\b(?:timed out|i/o timeout|context deadline exceeded|connection timeout|handshake timeout)\b`)},
	{"отказ в соединении", "connection refused", regexp.MustCompile(`(?i)\bconnection refused\b`)},
	{"сброс соединения", "connection reset", regexp.MustCompile(`(?i)\bconnection reset by peer\b`)},
	{"сбой DNS", "DNS failure", regexp.MustCompile(`(?i)\b(?:no such host|dns lookup failed|failed to (?:resolve|lookup)|temporary failure in name resolution)\b`)},
	{"сбой рукопожатия", "handshake failure", regexp.MustCompile(`(?i)\b(?:handshake (?:error|failed|failure|timeout)|failed to (?:complete )?handshake)\b`)},
	{"ошибка аутентификации", "authentication failure", regexp.MustCompile(`(?i)\b(?:authentication (?:failed|failure)|invalid credentials|unauthorized|unknown user)\b`)},
	{"ошибка конфигурации", "configuration failure", regexp.MustCompile(`(?i)\b(?:failed to (?:load|parse|apply) (?:the )?config(?:uration)?|invalid (?:config|configuration))\b`)},
	{"адрес занят", "address in use", regexp.MustCompile(`(?i)\baddress already in use\b`)},
	{"отказ в доступе", "permission denied", regexp.MustCompile(`(?i)\bpermission denied\b`)},
	{"сеть недоступна", "network unreachable", regexp.MustCompile(`(?i)\b(?:network is unreachable|no route to host)\b`)},
}

type diagnosticChannels struct {
	records, warnings, failures, unclassified int
	classes                                   [len(diagnosticClasses)]int
}

type diagnosticEvidence struct {
	rows, unreadable int
	// Channels are service, access and records without a recognized channel.
	cores [3][3]diagnosticChannels
}

func summarizeDiagnosticTail(lines []string) diagnosticEvidence {
	d := diagnosticEvidence{rows: len(lines)}
	for _, line := range lines {
		var e struct{ Source, Component, Channel, Level, Msg string }
		if err := json.Unmarshal([]byte(line), &e); err != nil || e.Level == "" || e.Msg == "" {
			d.unreadable++
			continue
		}
		core := strings.ToLower(e.Component)
		if core == "" && e.Source == "xray" {
			core = "xray"
		}
		i := slices.Index(diagnosticCores, core)
		if i < 0 {
			continue
		}
		ch := 2
		switch e.Channel {
		case "service":
			ch = 0
		case "access":
			ch = 1
		}
		v := &d.cores[i][ch]
		v.records++
		switch strings.ToLower(e.Level) {
		case "warning", "warn":
			v.warnings++
		case "error":
			v.failures++
		default:
			continue
		}
		matched := false
		for j, class := range diagnosticClasses {
			if class.pattern.MatchString(e.Msg) {
				v.classes[j]++
				matched = true
			}
		}
		if !matched {
			v.unclassified++
		}
	}
	return d
}

func (d diagnosticEvidence) report(id int, want []int, lang string) string {
	var parts []string
	parts = append(parts, fmt.Sprintf(assistantText(lang, "Нода #%d. Буфер service-logs вернул %d последних записей всех компонентов (лимит %d).", "Worker #%d. Its service-logs buffer returned %d recent records across all components (limit %d)."), id, d.rows, diagnosticTail))
	for _, i := range want {
		count := 0
		for ch, v := range d.cores[i] {
			if v.records == 0 {
				continue
			}
			count += v.records
			label := []string{"service", "access", assistantText(lang, "канал не указан", "unspecified channel")}[ch]
			parts = append(parts, fmt.Sprintf(assistantText(lang, "%s · %s — записей %d, WARN %d, ERROR %d.", "%s · %s — %d records, WARN %d, ERROR %d."), diagnosticLabels[i], label, v.records, v.warnings, v.failures))
			var hits []string
			for j, n := range v.classes {
				if n != 0 {
					hits = append(hits, fmt.Sprintf("%s %d", assistantText(lang, diagnosticClasses[j].ru, diagnosticClasses[j].en), n))
				}
			}
			if v.unclassified != 0 {
				hits = append(hits, fmt.Sprintf(assistantText(lang, "без известного признака %d", "unclassified %d"), v.unclassified))
			}
			if len(hits) > 0 {
				parts = append(parts, assistantText(lang, "Признаки в WARN/ERROR — ", "Signatures in WARN/ERROR — ")+strings.Join(hits, ", ")+".")
			}
		}
		if count == 0 {
			parts = append(parts, diagnosticLabels[i]+assistantText(lang, " — записей компонента в этой выборке нет.", " — no component records in this sample."))
		}
	}
	if slices.Contains(want, 0) && d.cores[0][1].records > 0 {
		parts = append(parts, assistantText(lang, "В буфере ноды канал Xray access включает вывод процесса; отдельный файл error log здесь не читался.", "The worker's Xray access channel includes process output; the separate error log file was not read."))
	}
	if d.unreadable > 0 {
		parts = append(parts, fmt.Sprintf(assistantText(lang, "Строк без распознаваемой структуры — %d.", "Records without recognizable structure — %d."), d.unreadable))
	}
	parts = append(parts, assistantText(lang, "Уровни указаны так, как их записала нода. Выборка ограничена буфером; состояние процесса и доступность подключения отдельно не проверялись.", "Levels are those recorded by the worker. This sample covers its buffer; process status and connectivity were not tested."))
	return strings.Join(parts, "\n")
}

// Do not initialize or normalize pairing material during a diagnostic read. A
// missing or obsolete key is the operator's enrollment issue, not a reason to
// create a shared secret while answering a question about a log.
func diagnosticNodeJWT(ctx context.Context) (string, error) {
	var row model.PanelPairing
	if err := database.GetDB().WithContext(ctx).Select("auth_secret", "secret_key").First(&row, 1).Error; err != nil {
		return "", errors.New("auth")
	}
	for _, stored := range []string{row.AuthSecret, row.SecretKey} {
		key := pairing_outbound.ExtractAuthSecretFromStored(stored)
		if key != "" && !pairing_outbound.IsLegacyCertBundle(key) {
			return signNodeJWTWithSecret(key)
		}
	}
	return "", errors.New("auth")
}

type diagnosticWorkerResource uint8

const (
	workerDiagnosticLogs diagnosticWorkerResource = iota
	workerDiagnosticStatus
	workerDiagnosticTelemtDC
	workerDiagnosticListener
	workerDiagnosticAWGPeer
	workerDiagnosticWGCounters
)

// Only the listed native read-only routes may be called on a stored worker.
func readDiagnosticWorker(ctx context.Context, node *model.Node, resource diagnosticWorkerResource) ([]byte, error) {
	return readDiagnosticWorkerResource(ctx, node, resource, "")
}

func readDiagnosticWorkerResource(ctx context.Context, node *model.Node, resource diagnosticWorkerResource, inboundTag string) ([]byte, error) {
	return readDiagnosticPeerResource(ctx, node, resource, inboundTag, "")
}

func readDiagnosticPeerResource(ctx context.Context, node *model.Node, resource diagnosticWorkerResource, inboundTag, peer string) ([]byte, error) {
	var path string
	switch resource {
	case workerDiagnosticLogs:
		path = fmt.Sprintf("/api/v1/service-logs?count=%d&level=debug", diagnosticTail)
	case workerDiagnosticStatus:
		path = "/api/v1/status"
	case workerDiagnosticTelemtDC:
		path = "/api/v1/telemt-dc-status"
	case workerDiagnosticAWGPeer:
		if inboundTag == "" || len(inboundTag) > 256 || len(peer) != 64 {
			return nil, errors.New("invalid peer query")
		}
		path = "/api/v1/amneziawg-peer-status?" + url.Values{"tag": {inboundTag}, "peer": {peer}}.Encode()
	case workerDiagnosticWGCounters:
		if inboundTag == "" || len(inboundTag) > 256 {
			return nil, errors.New("invalid listener tag")
		}
		path = "/api/v1/wireguard-inbound-counters?" + url.Values{"tag": {inboundTag}}.Encode()
	case workerDiagnosticListener:
		if inboundTag == "" || len(inboundTag) > 256 {
			return nil, errors.New("invalid listener tag")
		}
		path = "/api/v1/inbound-listener?" + url.Values{"tag": {inboundTag}}.Encode()
	default:
		return nil, errors.New("resource")
	}
	s := NodeService{}
	client, err := s.createHTTPClient(node, 4*time.Second)
	if err != nil {
		return nil, errors.New("client")
	}
	client.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	base := nodeRequestBaseURL(node)
	u, err := url.Parse(base)
	if err != nil || u.Host == "" || (u.Scheme != "http" && u.Scheme != "https") || u.User != nil || u.RawQuery != "" || u.Fragment != "" {
		return nil, errors.New("invalid worker API address")
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, base+path, nil)
	if err != nil {
		return nil, errors.New("invalid worker API address")
	}
	token, err := diagnosticNodeJWT(ctx)
	if err != nil {
		return nil, errors.New("pairing unavailable")
	}
	req.Header.Set("Authorization", "Bearer "+token)
	resp, err := client.Do(req)
	if err != nil {
		return nil, errors.New("connection")
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("HTTP %d", resp.StatusCode)
	}
	limited, err := io.ReadAll(io.LimitReader(resp.Body, diagnosticBytes+1))
	if err != nil || len(limited) > diagnosticBytes {
		return nil, errors.New("size")
	}
	return limited, nil
}

func diagnosticWorkerTail(ctx context.Context, node *model.Node) ([]string, error) {
	limited, err := readDiagnosticWorker(ctx, node, workerDiagnosticLogs)
	if err != nil {
		return nil, err
	}
	var response struct {
		Logs json.RawMessage `json:"logs"`
	}
	if json.Unmarshal(limited, &response) != nil || len(response.Logs) == 0 {
		return nil, errors.New("format")
	}
	// GetLogs may return nil, encoded as null, for a genuinely empty buffer.
	var lines []string
	if json.Unmarshal(response.Logs, &lines) != nil || len(lines) > diagnosticTail {
		return nil, errors.New("format")
	}
	return lines, nil
}

func diagnosticSelection(ctx context.Context, goal, answer string) ([]model.Node, error) {
	db := database.GetDB().WithContext(ctx)
	const required = "id,address,address_ipv6,ip_version,auth_mode,use_tls,enable"
	var selected []model.Node
	id := 0
	if answer != "" {
		id, _ = strconv.Atoi(strings.TrimPrefix(strings.TrimSpace(answer), "#"))
		if id <= 0 {
			err := db.Select(required).Where("lower(name)=lower(?)", strings.TrimSpace(answer)).Limit(2).Find(&selected).Error
			return selected, err
		}
	} else if m := diagnosticTargetID.FindAllStringSubmatch(goal, 2); len(m) > 0 {
		if len(m) > 1 {
			return nil, nil
		}
		id, _ = strconv.Atoi(m[0][1])
		if id <= 0 {
			return nil, nil
		}
	} else {
		// Match a full registered name in the operator's words. Keep ambiguous
		// matches as questions and never use a caller-supplied host or URL.
		var candidates []struct {
			ID   int
			Name string
		}
		if err := db.Model(&model.Node{}).Select("id,name").Where("name <> '' AND strpos(lower(?),lower(name))>0", goal).Limit(32).Find(&candidates).Error; err != nil {
			return nil, err
		}
		if len(candidates) == 32 {
			return nil, nil
		}
		for _, c := range candidates {
			if len(c.Name) > 50 {
				continue
			}
			target := regexp.MustCompile(`(?i)(?:нод[а-я]*|уз(?:ел|ла|ле|лу)|воркер[а-я]*|worker|node)\s+(?:(?:с именем|по имени|named|called)\s+)?["«„“]?` + regexp.QuoteMeta(c.Name) + `(?:$|[^\pL\pN_.@-]|[.!?]$)`)
			if target.MatchString(goal) {
				if id != 0 {
					return nil, nil
				}
				id = c.ID
			}
		}
		if id == 0 {
			return nil, nil
		}
	}
	err := db.Select(required).Where("id=?", id).Limit(1).Find(&selected).Error
	return selected, err
}

func assistantNodeDiagnostics(ctx context.Context, state assistantConversation, lang string) (AssistantReply, bool, error) {
	goal := state.goal
	if !diagnosticTopic.MatchString(goal) || !diagnosticWorker.MatchString(goal) || diagnosticDifferentTask.MatchString(goal) || diagnosticSkip.MatchString(goal) {
		return AssistantReply{}, false, nil
	}
	on, err := (&SettingService{}).GetMultiNodeMode()
	if err != nil {
		return AssistantReply{}, true, err
	}
	if !on {
		return assistantNodeModeReply(lang), true, nil
	}
	workers, err := diagnosticSelection(ctx, goal, state.answer("diagnosticNode"))
	if err != nil {
		return AssistantReply{}, true, err
	}
	if len(workers) != 1 {
		return askAssistant("diagnosticNode", assistantText(lang, "Укажите точное имя или ID одной зарегистрированной ноды для чтения её журнала.", "Give the exact name or ID of one registered worker whose journal I should read.")), true, nil
	}
	n := &workers[0]
	if !n.Enable {
		return AssistantReply{Text: fmt.Sprintf(assistantText(lang, "Нода #%d отключена в панели. Журнал не запрашивался.", "Worker #%d is disabled in the panel. Its journal was not requested."), n.Id)}, true, nil
	}
	var want []int
	for i, pattern := range diagnosticCoreTests {
		if pattern.MatchString(goal) {
			want = append(want, i)
		}
	}
	if len(want) == 0 {
		want = []int{0, 1, 2}
	}
	lines, err := diagnosticWorkerTail(ctx, n)
	if err != nil {
		return AssistantReply{Text: fmt.Sprintf(assistantText(lang, "Нода #%d. Не удалось прочитать буфер service-logs (%s); количество ошибок неизвестно.", "Worker #%d. Could not read the service-logs buffer (%s); error counts are unknown."), n.Id, err.Error())}, true, nil
	}
	return AssistantReply{Text: summarizeDiagnosticTail(lines).report(n.Id, want, lang)}, true, nil
}
