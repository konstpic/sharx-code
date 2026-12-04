package service

import (
	"context"
	"encoding/json"
	"fmt"
	"slices"
	"strings"

	"github.com/konstpic/sharx-code/v2/database"
	"github.com/konstpic/sharx-code/v2/database/model"
)

func describeTelemtLog(lang, settings string) string {
	if !json.Valid([]byte(settings)) {
		return assistantText(lang, "не удалось прочитать конфигурацию", "could not read the configuration")
	}
	cfg := parseTelemtSettings(settings)
	choice := func(v, fallback string, allowed ...string) string {
		if v == "" {
			return fallback
		}
		if slices.Contains(allowed, v) {
			return v
		}
		return assistantText(lang, "нестандартное значение", "custom value")
	}
	field := func(key string) string {
		var s string
		_ = json.Unmarshal(cfg.Params["logging."+key], &s)
		return s
	}
	level := choice(cfg.LogLevel, "normal", "normal", "verbose", "debug", "silent")
	dst := choice(field("destination"), "stderr", "file", "syslog", "stderr")
	text := fmt.Sprintf(assistantText(lang, "уровень %s, вывод — %s.", "level %s, output — %s."), level, dst)
	if dst == "file" {
		rotation := choice(field("rotation"), "never", "never", "minutely", "hourly", "daily", "weekly")
		number := func(key string) uint64 {
			var n uint64
			_ = json.Unmarshal(cfg.Params["logging."+key], &n)
			return n
		}
		text += fmt.Sprintf(assistantText(lang, " Путь — %s. Ротация — %s. Ограничения по размеру, количеству файлов и возрасту — %d байт, %d файлов, %d секунд (0 отключает соответствующее ограничение).", " Path — %s. Rotation — %s. Size, file count and age limits — %d bytes, %d files, %d seconds (0 disables that limit)."), logFileDisplay(lang, field("path")), rotation, number("max_size_bytes"), number("max_files"), number("max_age_secs"))
	}
	var dc bool
	_ = json.Unmarshal(cfg.Params["general.unknown_dc_file_log_enabled"], &dc)
	if dc {
		text += assistantText(lang, " Включён отдельный журнал неизвестных дата-центров.", " The separate unknown data center log is enabled.")
	}
	return text
}

func assistantInboundLogging(ctx context.Context, owner int, lang, question string) ([]string, bool, error) {
	q := strings.ToLower(question)
	telemt := strings.Contains(q, "telemt") || strings.Contains(q, "телемт")
	awg := strings.Contains(q, "amnezia") || strings.Contains(q, "awg") || strings.Contains(q, "амнез")
	focused := (telemt || awg) && !strings.Contains(q, "xray") && !strings.Contains(q, "панел") && !strings.Contains(q, "panel")
	db := database.GetDB().WithContext(ctx)
	var lines []string
	if !focused || telemt {
		var rows []model.Inbound
		if err := db.Select("id,settings,enable").Where("user_id = ? AND protocol = ?", owner, model.Telemt).Order("id").Limit(6).Find(&rows).Error; err != nil {
			return nil, focused, err
		}
		for _, in := range rows[:min(5, len(rows))] {
			lines = append(lines, fmt.Sprintf(assistantText(lang, "Telemt, входящее подключение #%d. Включено в настройках — %s. Сохранено в панели — %s", "Telemt inbound #%d. Enabled in settings — %s. Saved on the panel — %s"), in.Id, loggingYes(lang, in.Enable), describeTelemtLog(lang, in.Settings)))
		}
		if len(rows) > 5 {
			lines = append(lines, assistantText(lang, "Показаны первые пять подключений Telemt.", "Showing the first five Telemt inbounds."))
		}
		if len(rows) > 0 {
			lines = append(lines, assistantText(lang, "Фактические настройки запущенных процессов Telemt этим запросом не проверялись.", "This query did not inspect log settings inside running Telemt processes."))
		} else if telemt {
			lines = append(lines, assistantText(lang, "У вас нет настроенных входящих подключений Telemt.", "You have no configured Telemt inbounds."))
		}
	}
	if !focused || awg {
		var count int64
		if err := db.Model(&model.Inbound{}).Where("user_id = ? AND protocol = ?", owner, model.AmneziaWG).Count(&count).Error; err != nil {
			return nil, focused, err
		}
		if count > 0 || awg {
			lines = append(lines, fmt.Sprintf(assistantText(lang, "AmneziaWG. Сохранённых входящих подключений — %d. Панель собирает вывод запущенного процесса в журнале service с компонентом amneziawg. В форме подключения отдельного уровня логирования нет.", "AmneziaWG. Configured inbounds — %d. The panel collects output from a running process in the service journal under component amneziawg. The inbound form has no separate log level."), count))
		}
	}
	return lines, focused, nil
}
