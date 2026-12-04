package service

import (
	"context"
	"errors"
	"fmt"
	"regexp"
	"strings"

	"github.com/konstpic/sharx-code/v2/database"
	"github.com/konstpic/sharx-code/v2/database/model"
	"github.com/konstpic/sharx-code/v2/logger"
)

// Resolve broad section questions locally. More specific and compound requests
// keep their full wording and continue through the ordinary action planner.
var assistantOverviewWords = regexp.MustCompile(`(?i)^(?:(?:пожалуйста|покажи|расскажи|скажи|какие|каковы|как|что|сейчас|текущие|сохран[её]нные|настройки|настроен[аыо]?|состояние|статус|обзор|раздела|панели|интеграции|бота|сервера|размер|базы|данных|postgresql|postgres|бд|безопасности|безопасность|подписки|подписок|telegram|телеграм[а]?|grafana|графан[аы]|please|show|me|what|are|the|current|saved|panel|settings|status|configuration|overview|of|for|security|subscription[s]?|database|storage|size|bot|integration)[ ,?!.-]*)+$`)
var sectionWords = []struct {
	page  string
	topic *regexp.Regexp
}{
	{"settings/security", regexp.MustCompile(`(?i)безопасност|security`)},
	{"settings/subscription", regexp.MustCompile(`(?i)подписк|подписок|subscription`)},
	{"settings/telegram", regexp.MustCompile(`(?i)телеграм|telegram`)},
	{"settings/grafana", regexp.MustCompile(`(?i)grafana|графан`)},
	{"db-inspector", regexp.MustCompile(`(?i)базы данных|бд|postgres|database|storage`)},
}

func assistantSectionQuestion(q string) string {
	if subscriptionDesignQuestion.MatchString(q) {
		return "sub"
	}
	if page := assistantFleetQuestion(q); page != "" {
		return page
	}
	q = strings.TrimSpace(q)
	if !assistantOverviewWords.MatchString(q) || !strings.Contains(q, " ") {
		return ""
	}
	var section string
	for _, s := range sectionWords {
		if s.topic.MatchString(q) {
			if section != "" {
				return ""
			}
			section = s.page
		}
	}
	return section
}

func assistantSectionReport(ctx context.Context, lang, section string) (AssistantReply, error) {
	switch section {
	case "sub":
		return assistantSubscriptionDesignReport(ctx, lang)
	case "nodes/geography", "nodes/statistics", "nodes/mesh":
		return assistantFleetReport(ctx, lang, section)
	}
	out := AssistantReply{Page: section}
	if section == "access" {
		return assistantAccessOverview(ctx, lang)
	}
	if section == "db-inspector" {
		// Query numeric metadata only. Do not enumerate arbitrary rows or send
		// database contents, DSNs or tokens to the model.
		var meta struct {
			Bytes  int64
			Tables int64
		}
		if err := database.GetDB().WithContext(ctx).Raw("SELECT pg_database_size(current_database()) AS bytes, count(*) AS tables FROM information_schema.tables WHERE table_schema = 'public' AND table_type = 'BASE TABLE'").Scan(&meta).Error; err != nil {
			return out, err
		}
		pool, err := database.GetDB().DB()
		if err != nil {
			return out, err
		}
		st := pool.Stats()
		out.Text = fmt.Sprintf(assistantText(lang, "PostgreSQL · %.2f МиБ\nТаблиц в схеме public · %d\nСоединений панели · %d занято, %d свободно", "PostgreSQL · %.2f MiB\nPublic tables · %d\nPanel pool · %d in use, %d idle"), float64(meta.Bytes)/(1<<20), meta.Tables, st.InUse, st.Idle)
		return out, nil
	}
	keys := map[string][]string{
		"settings/security":     {"loginProtectEnable", "loginMaxFails", "loginFailWindowSec", "loginBanSec"},
		"settings/telegram":     {"tgBotLoginNotify", "tgBotNodeCoreNotify", "tgCpu"},
		"settings/subscription": {"subEnable", "subJsonEnable", "subShowInfo"},
	}
	var lines []string
	if k := keys[section]; len(k) > 0 {
		values, err := settingValues(ctx)
		if err != nil {
			return out, err
		}
		r, err := assistantSettingsReport(lang, k, values)
		if err != nil {
			return out, err
		}
		lines = append(lines, r.Text)
	}
	type flag struct {
		key, ru, en string
		presence    bool
	}
	var flags []flag
	switch section {
	case "settings/security":
		flags = []flag{{"ssoLocalLogin", "Локальный вход", "Local sign-in", false}, {"authPasskeys", "Вход по ключам доступа", "Passkey sign-in", false}, {"tgTwoFactorEnable", "Проверка входа через Telegram", "Telegram login verification", false}}
	case "settings/subscription":
	case "settings/telegram":
		flags = []flag{{"tgBotEnable", "Бот включён в настройках", "Bot enabled in settings", false}, {"tgBotBackup", "Отправка резервных копий", "Backup delivery", false}, {"tgBotToken", "Токен бота задан", "Bot token configured", true}, {"tgBotChatId", "Получатель задан", "Recipient configured", true}}
	case "settings/grafana":
		flags = []flag{{"grafanaEnable", "Интеграция включена в настройках", "Integration enabled in settings", false}, {"grafanaLokiUrl", "Адрес Loki задан", "Loki endpoint configured", true}, {"grafanaVictoriaMetricsUrl", "Адрес VictoriaMetrics задан", "VictoriaMetrics endpoint configured", true}}
	default:
		return out, errors.New("unsupported settings section")
	}
	if len(flags) > 0 {
		names := make([]string, 0, len(flags))
		for _, f := range flags {
			names = append(names, f.key)
		}
		// SQL projects booleans. Even credentials or malformed endpoint values
		// cannot enter Go, a model prompt, the chat response, or browser history.
		var rows []struct {
			Key              string
			Enabled, Present bool
		}
		if err := database.GetDB().WithContext(ctx).Model(&model.Setting{}).Select("key, value = 'true' AS enabled, trim(value) <> '' AS present").Where("key IN ?", names).Scan(&rows).Error; err != nil {
			return out, err
		}
		for _, f := range flags {
			on := defaultValueMap[f.key] == "true"
			for _, r := range rows {
				if r.Key == f.key {
					if f.presence {
						on = r.Present
					} else {
						on = r.Enabled
					}
					break
				}
			}
			lines = append(lines, assistantText(lang, f.ru, f.en)+" · "+loggingYes(lang, on))
		}
	}
	if section == "settings/grafana" {
		lines = append(lines, assistantText(lang, "Клиент отправки логов Loki запущен", "Loki log export client running")+" · "+loggingYes(lang, logger.CurrentRuntimeStatus().Loki))
	}
	out.Text = strings.Join(lines, "\n")
	return out, nil
}
