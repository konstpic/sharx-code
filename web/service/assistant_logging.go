package service

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"

	"github.com/konstpic/sharx-code/v2/config"
	"github.com/konstpic/sharx-code/v2/database"
	"github.com/konstpic/sharx-code/v2/database/model"
	"github.com/konstpic/sharx-code/v2/logger"
	corelog "github.com/xtls/xray-core/app/log"
	"github.com/xtls/xray-core/infra/conf"
)

// The common direct read does not need to start a local model. Compound requests,
// edits, individual log records and general how-to questions still go to the planner.
var assistantLoggingQuestion = regexp.MustCompile(`(?i)^(?:(?:покажи(?:те)?|скажи(?:те)?|подскажи(?:те)?|какие|какой|каковы|что за)\s+)?(?:(?:у (?:нас|меня)|сейчас|текущие|текущий|действующие|действующий|наши)\s+)*(?:настройки|настройках|параметры|уровень)\s+(?:логирования|логов|журналирования)(?:\s+(?:сейчас|панели|в панели|(?:в |у |для )?(?:xray|sharx|telemt|телемт|amneziawg|amneziawg-go|awg)|у нас))?[?.! ]*$|^(?:(?:show(?: me)?|what (?:are|is))\s+)?(?:the\s+)?(?:current\s+)?(?:(?:panel|xray|telemt|amneziawg|awg)\s+)?logging (?:settings|configuration|level)[?.! ]*$`)

func logFileDisplay(lang, file string) string {
	if file == "/dev/stderr" || file == "/dev/stdout" {
		return file
	}
	// Filesystem paths may have been pasted with credentials or a signed URL.
	if filepath.Clean(file) != file || len(file) > 180 || !safeLogPath.MatchString(file) {
		return assistantText(lang, "файл (путь скрыт)", "file (path withheld)")
	}
	return file
}

var safeLogPath = regexp.MustCompile(`^(?:/?[a-zA-Z0-9._-]+/)*[a-zA-Z0-9._-]+\.log$`)

func logDestination(lang string, kind corelog.LogType, path string) string {
	switch kind {
	case corelog.LogType_None:
		return assistantText(lang, "выключен", "off")
	case corelog.LogType_File:
		return logFileDisplay(lang, path)
	default:
		return assistantText(lang, "консоль", "console")
	}
}

func loggingYes(lang string, on bool) string {
	if on {
		return assistantText(lang, "да", "yes")
	}
	return assistantText(lang, "нет", "no")
}

// Use the same defaults and severity mapping as the pinned core: an absent log section
// disables the access log, whereas an explicitly present empty section writes it to console.
func describeXrayLog(lang string, raw []byte) string {
	var v *conf.LogConfig
	if len(raw) > 0 && json.Unmarshal(raw, &v) != nil {
		return assistantText(lang, "не удалось прочитать секцию log", "could not read the log section")
	}
	cfg := conf.DefaultLogConfig()
	if v != nil {
		cfg = v.Build()
	}
	level := strings.ToLower(cfg.ErrorLogLevel.String())
	if v != nil && strings.EqualFold(v.LogLevel, "none") {
		level = "none"
	}
	mask := cfg.MaskAddress
	if mask == "" {
		mask = assistantText(lang, "выключена", "off")
	} else if !slices.Contains([]string{"quarter", "half", "full"}, mask) {
		v4, v6, err := corelog.ParseMaskAddress(mask)
		if err != nil {
			mask = assistantText(lang, "некорректная маска", "invalid mask")
		} else {
			mask = fmt.Sprintf("IPv4 /%d, IPv6 /%d", v4, v6)
		}
	}
	return fmt.Sprintf(assistantText(lang, "уровень %s. Журнал подключений — %s, журнал ошибок — %s. Запись DNS-запросов — %s, маскировка адресов — %s.", "level %s. Access log — %s, error log — %s. DNS query logging — %s, address masking — %s."), level, logDestination(lang, cfg.AccessLogType, cfg.AccessLogPath), logDestination(lang, cfg.ErrorLogType, cfg.ErrorLogPath), loggingYes(lang, cfg.EnableDnsLog), mask)
}

func savedXrayLog(lang, config string) string {
	var v struct{ Log json.RawMessage }
	if json.Unmarshal([]byte(config), &v) != nil {
		return assistantText(lang, "не удалось прочитать сохранённый JSON", "could not read the stored JSON")
	}
	return describeXrayLog(lang, v.Log)
}

func localXrayLog(lang string) string {
	if !lock.TryLock() {
		return assistantText(lang, "идёт операция с ядром, снимок недоступен", "a core operation is in progress, snapshot unavailable")
	}
	var raw []byte
	cfg := (&XrayService{}).GetConfig()
	if cfg != nil {
		raw = bytes.Clone(cfg.LogConfig)
	}
	lock.Unlock()
	if cfg == nil {
		return assistantText(lang, "на панели не запущен", "not running on the panel")
	}
	return describeXrayLog(lang, raw)
}

func rotationText(lang string, r logger.RotateConfig) string {
	return fmt.Sprintf(assistantText(lang, "%d МБ на файл, хранение до %d дней, до %d архивных файлов, gzip — %s.", "%d MB per file, up to %d days and %d rotated files, gzip — %s."), r.MaxSizeMB, r.MaxAgeDays, r.MaxBackups, loggingYes(lang, r.Compress))
}

func levelMeaning(lang, level string) string {
	ru, en := "служебные сообщения, предупреждения и ошибки", "operational messages, warnings and errors"
	switch level {
	case "debug":
		ru, en = "включены подробные отладочные записи", "verbose debugging is included"
	case "notice":
		ru, en = "значимые события, предупреждения и ошибки", "notices, warnings and errors"
	case "warning", "warn":
		ru, en = "предупреждения и ошибки", "warnings and errors"
	case "error":
		ru, en = "только ошибки", "errors only"
	}
	return assistantText(lang, ru, en)
}

func assistantLoggingReport(ctx context.Context, owner int, lang, question string) (AssistantReply, error) {
	out := AssistantReply{Page: "settings/general"}
	db := database.GetDB().WithContext(ctx)
	coreLines, focused, err := assistantInboundLogging(ctx, owner, lang, question)
	if err != nil {
		return out, err
	}
	if focused {
		out.Page = "inbounds"
		out.Text = strings.Join(coreLines, "\n\n")
		return out, nil
	}
	keys := []string{"panelLogLevel", "grafanaEnable", "logRotateMaxSizeMB", "logRotateMaxAgeDays", "logRotateMaxBackups", "logRotateCompress"}
	vals := map[string]string{}
	for _, k := range keys {
		vals[k] = defaultValueMap[k]
	}
	var settings []model.Setting
	if err := db.Select("key,value").Where("key IN ?", keys).Find(&settings).Error; err != nil {
		return out, err
	}
	for _, s := range settings {
		vals[s.Key] = s.Value
	}
	var lokiSet bool
	if err := db.Model(&model.Setting{}).Select("count(*) > 0").Where("key = ? AND trim(value) <> ''", "grafanaLokiUrl").Scan(&lokiSet).Error; err != nil {
		return out, err
	}
	level := strings.ToLower(strings.TrimSpace(vals["panelLogLevel"]))
	if !slices.Contains([]string{"debug", "info", "notice", "warn", "warning", "error"}, level) {
		level = assistantText(lang, "не задан", "unset")
	}
	num := func(key string, min, max, fallback int) int {
		n, _ := strconv.Atoi(vals[key])
		return clampInt(n, min, max, fallback)
	}
	savedBool := func(key string) bool {
		value := vals[key]
		if value == "" {
			value = defaultValueMap[key]
		}
		on, _ := strconv.ParseBool(value)
		return on
	}
	stored := logger.RotateConfig{MaxSizeMB: num("logRotateMaxSizeMB", 1, 1024, 50), MaxAgeDays: num("logRotateMaxAgeDays", 1, 365, 14), MaxBackups: num("logRotateMaxBackups", 1, 100, 5), Compress: savedBool("logRotateCompress")}
	runtime := logger.CurrentRuntimeStatus()
	var lines []string
	lines = append(lines, fmt.Sprintf(assistantText(lang, "Панель. Сохранённый уровень — %s. Сейчас порог журнала в интерфейсе — %s (%s).", "Panel. Saved level — %s. The active UI journal threshold is %s (%s)."), level, runtime.EmitLevel, levelMeaning(lang, runtime.EmitLevel)))
	if !runtime.Loki {
		lines = append(lines, assistantText(lang, "Путь к файлу журнала панели — ", "Panel log file path — ")+logFileDisplay(lang, filepath.Join(config.GetLogFolder(), "sharx.log"))+".")
	}
	lines = append(lines, assistantText(lang, "Ротация файлов панели. ", "Panel file rotation. ")+rotationText(lang, runtime.Rotation))
	if stored != runtime.Rotation {
		lines = append(lines, assistantText(lang, "Сохранённые параметры ротации. ", "Saved rotation settings. ")+rotationText(lang, stored))
	}
	lines = append(lines, fmt.Sprintf(assistantText(lang, "Отправка логов в Loki. Интеграция Grafana включена — %s. Адрес Loki задан — %s. Клиент отправки в процессе панели запущен — %s.", "Loki export. Grafana integration enabled — %s. Loki endpoint configured — %s. Export client active in the panel process — %s."), loggingYes(lang, savedBool("grafanaEnable")), loggingYes(lang, lokiSet), loggingYes(lang, runtime.Loki)))
	svc := SettingService{}
	template, err := svc.GetXrayConfigTemplate()
	if err != nil {
		return out, err
	}
	lines = append(lines, assistantText(lang, "Xray, сохранённый шаблон панели. ", "Xray, saved panel template. ")+savedXrayLog(lang, template))
	lines = append(lines, assistantText(lang, "Xray, локальный процесс. ", "Xray, local process. ")+localXrayLog(lang))
	multi, err := svc.GetMultiNodeMode()
	if err != nil {
		return out, err
	}
	if multi {
		var profiles []model.XrayCoreConfigProfile
		if err := db.Select("id,name,config_json,is_default").Where("user_id = ?", owner).Order("is_default DESC, id").Limit(9).Find(&profiles).Error; err != nil {
			return out, err
		}
		shown := profiles[:min(len(profiles), 8)]
		var ids []int
		for _, p := range shown {
			ids = append(ids, p.Id)
		}
		var counts []struct {
			ProfileId int
			Total     int
		}
		if len(ids) > 0 {
			if err := db.Model(&model.ProfileNodeMapping{}).Select("profile_id, count(*) as total").Where("profile_id IN ?", ids).Group("profile_id").Scan(&counts).Error; err != nil {
				return out, err
			}
		}
		nodes := map[int]int{}
		for _, row := range counts {
			nodes[row.ProfileId] = row.Total
		}
		for _, p := range shown {
			label := strings.Join(strings.Fields(p.Name), " ")
			if r := []rune(label); len(r) > 64 {
				label = string(r[:64]) + "…"
			}
			if p.IsDefault {
				label += assistantText(lang, " (по умолчанию)", " (default)")
			}
			lines = append(lines, fmt.Sprintf(assistantText(lang, "Сохранённый профиль Xray #%d «%s». Явных назначений на ноды — %d. %s", "Saved Xray profile #%d “%s”. Explicit worker assignments — %d. %s"), p.Id, label, nodes[p.Id], savedXrayLog(lang, p.ConfigJson)))
		}
		if len(profiles) > 8 {
			lines = append(lines, assistantText(lang, "Показаны первые восемь профилей.", "Showing the first eight profiles."))
		}
		lines = append(lines, assistantText(lang, "При запуске Xray сервис ноды направляет журналы access и error в /dev/stderr. Уровень none отключает оба журнала. Фактическое применение на отдельных нодах этим запросом не проверялось.", "On Xray startup the worker sets both output paths to /dev/stderr. Level none disables both logs. Individual worker application was not checked by this request."))
	}
	lines = append(lines, coreLines...)
	out.Text = strings.Join(lines, "\n\n")
	return out, nil
}
