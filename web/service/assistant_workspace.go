package service

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strconv"
	"strings"

	"github.com/konstpic/sharx-code/v2/database"
	"github.com/konstpic/sharx-code/v2/database/model"
	"github.com/konstpic/sharx-code/v2/web/entity"
)

type panelSetting struct {
	title, english, page string
	form                 string // bool, integer range, or enumerated choices
}

var panelSettings = map[string]panelSetting{
	"multiNodeMode":                      {"Режим нескольких нод", "Multi-node mode", "settings/general", "bool"},
	"enableIPv6":                         {"Определение IPv6 на панели", "Dashboard IPv6 detection", "settings/general", "bool"},
	"pageSize":                           {"Записей на странице", "Rows per page", "settings/general", "0..1000"},
	"expireDiff":                         {"Порог предупреждения об истечении срока, дни", "Expiry warning in days", "settings/general", "0..3650"},
	"trafficDiff":                        {"Порог предупреждения о трафике, ГБ", "Traffic warning in GB", "settings/general", "0..1000000"},
	"nodeStatsCollectionIntervalSec":     {"Интервал сбора статистики нод, с", "Node statistics interval in seconds", "settings/general", "1..600"},
	"nodeHealthCheckIntervalSec":         {"Интервал проверки доступной ноды, с", "Online node health interval in seconds", "settings/general", "1..600"},
	"nodeHealthCheckDegradedIntervalSec": {"Интервал проверки недоступной ноды, с", "Offline node health interval in seconds", "settings/general", "1..600"},
	"hwidMode":                           {"Режим HWID", "HWID mode", "settings/general", "off|client_header|legacy_fingerprint"},
	"ipLimitGlobalEnable":                {"Применение лимита IP", "IP limit enforcement", "settings/general", "bool"},
	"ipLimitCheckIntervalSec":            {"Интервал проверки лимита IP, с", "IP limit check interval in seconds", "settings/general", "5..600"},
	"ipLimitRecencyWindowSec":            {"Окно активности IP, с", "IP recency window in seconds", "settings/general", "10..86400"},
	"ipLimitBanDurationSec":              {"Длительность блокировки IP, с", "IP ban duration in seconds", "settings/general", "0..2592000"},
	"ipLimitEnforcement":                 {"Способ применения лимита IP", "IP limit enforcement method", "settings/general", "drop|block|drop_and_block"},
	"ipLimitExcessPolicy":                {"Выбор лишнего IP", "Excess IP policy", "settings/general", "newest|oldest"},
	"subEnable":                          {"Сервер подписок", "Subscription server", "settings/subscription", "bool"},
	"subJsonEnable":                      {"JSON-подписка", "JSON subscriptions", "settings/subscription", "bool"},
	"loginProtectEnable":                 {"Защита от перебора пароля", "Login rate limiting", "settings/security", "bool"},
	"loginMaxFails":                      {"Неудачных входов до блокировки", "Failed attempts before a ban", "settings/security", "3..100"},
	"loginFailWindowSec":                 {"Окно подсчёта неудачных входов, с", "Failed login window in seconds", "settings/security", "60..86400"},
	"loginBanSec":                        {"Блокировка после неудачных входов, с", "Login ban duration in seconds", "settings/security", "10..2592000"},
	"tgBotLoginNotify":                   {"Оповещения Telegram о входе", "Telegram login notifications", "settings/telegram", "bool"},
	"tgBotNodeCoreNotify":                {"Оповещения Telegram о ядрах нод", "Telegram node core notifications", "settings/telegram", "bool"},
	"tgCpu":                              {"Порог оповещений Telegram о CPU, %", "Telegram CPU alert threshold, %", "settings/telegram", "0..100"},
	"subShowInfo":                        {"Информация о подключении в подписке", "Connection information in subscriptions", "settings/subscription", "bool"},
}

func (s panelSetting) valid(value string) bool {
	if s.form == "bool" {
		return value == "true" || value == "false"
	}
	if lo, hi, ok := strings.Cut(s.form, ".."); ok {
		v, err := strconv.Atoi(value)
		min, _ := strconv.Atoi(lo)
		max, _ := strconv.Atoi(hi)
		return err == nil && strconv.Itoa(v) == value && v >= min && v <= max
	}
	return slices.Contains(strings.Split(s.form, "|"), value)
}

func settingValues(ctx context.Context) (map[string]string, error) {
	values := map[string]string{}
	keys := make([]string, 0, len(panelSettings))
	for key := range panelSettings {
		keys = append(keys, key)
		values[key] = defaultValueMap[key]
	}
	var rows []model.Setting
	if err := database.GetDB().WithContext(ctx).Select("key", "value").Where("key IN ?", keys).Find(&rows).Error; err != nil {
		return nil, err
	}
	for _, row := range rows {
		values[row.Key] = row.Value
	}
	return values, nil
}

func settingDisplay(lang, value string) string {
	switch value {
	case "true":
		return assistantText(lang, "включено", "on")
	case "false":
		return assistantText(lang, "выключено", "off")
	default:
		return value
	}
}

func assistantSettingsReport(lang string, keys []string, values map[string]string) (AssistantReply, error) {
	if len(keys) == 0 {
		for key := range panelSettings {
			keys = append(keys, key)
		}
		slices.Sort(keys)
	}
	if len(keys) > len(panelSettings) {
		return AssistantReply{}, errors.New("Too many setting keys")
	}
	var lines []string
	var page string
	for i, key := range keys {
		spec, ok := panelSettings[key]
		if !ok {
			return AssistantReply{}, errors.New("Unknown setting key")
		}
		if slices.Contains(keys[:i], key) {
			continue
		}
		value := assistantText(lang, "значение вне поддерживаемого диапазона", "value outside the supported range")
		if v := values[key]; spec.valid(v) {
			value = settingDisplay(lang, v)
		}
		lines = append(lines, assistantText(lang, spec.title, spec.english)+" · "+value)
		if i == 0 {
			page = spec.page
		} else if page != spec.page {
			page = ""
		}
	}
	return AssistantReply{Text: strings.Join(lines, "\n"), Page: page}, nil
}

// A proposal binds to the old value actually observed by the server, including settings with defaults.
func applyAssistantSetting(ctx context.Context, step AssistantStep) (int, string, error) {
	spec, ok := panelSettings[step.Setting]
	if !ok || !spec.valid(step.Value) {
		return 0, "", fmt.Errorf("Invalid panel setting")
	}
	got, err := updateReviewedSetting(ctx, step.Setting, step.Before, step.Value)
	if err != nil {
		return 0, "", err
	}
	return 0, fmt.Sprintf("%s = %s", step.Setting, got), nil
}

type assistantSettingsOperatorKey struct{}

// Keep the preview comparison, update, readback and history insert in the
// same transaction. UI preferences such as panelTheme are outside AllSetting.
func withAssistantSettingsRevision(ctx context.Context, key string, apply func(*SettingService) error) error {
	svc := SettingService{transaction: database.GetDB().WithContext(ctx)}
	if _, tracked := panelSettingFields[key]; !tracked {
		return apply(&svc)
	}
	if id, ok := ctx.Value(assistantSettingsOperatorKey{}).(int); ok {
		principal, err := (&RBACService{}).GetPrincipal(id)
		if err != nil {
			return err
		}
		if principal == nil {
			return errors.New("Assistant operator unavailable")
		}
		svc.actor = Actor{Principal: principal}
	}
	return svc.withSettingsRevision(0, func(writer *SettingService, _ *entity.AllSetting) error { return apply(writer) })
}

func updateReviewedSetting(ctx context.Context, key, before, value string) (string, error) {
	err := withAssistantSettingsRevision(ctx, key, func(writer *SettingService) error {
		db := writer.db()
		// The panel stores a unique row per key. A guarded update also protects edits made in another tab.
		dbResult := db.Model(&model.Setting{}).Where("key = ? AND value = ?", key, before).Update("value", value)
		if dbResult.Error != nil {
			return dbResult.Error
		}
		if dbResult.RowsAffected == 0 && before == defaultValueMap[key] {
			if err := db.Exec("INSERT INTO settings (key,value) VALUES (?,?) ON CONFLICT (key) DO NOTHING", key, value).Error; err != nil {
				return err
			}
		}
		got, err := writer.getString(key)
		if err != nil {
			return err
		}
		if got != value {
			return errors.New("Setting changed since preview. Request a new plan")
		}
		return nil
	})
	if err != nil {
		return "", err
	}
	return value, nil
}

func assistantModeImpact(ctx context.Context, owner int, lang string) (string, error) {
	var counts struct{ Active, Unassigned int }
	err := database.GetDB().WithContext(ctx).Model(&model.Inbound{}).
		Select("count(*) AS active, count(*) FILTER (WHERE NOT EXISTS (SELECT 1 FROM inbound_node_mappings m WHERE m.inbound_id = inbounds.id)) AS unassigned").
		Where("user_id = ? AND enable", owner).Scan(&counts).Error
	if err != nil {
		return "", err
	}
	return fmt.Sprintf(assistantText(lang, "В режиме нескольких нод панель раздаёт конфигурации назначенным рабочим нодам. Включённых подключений сейчас %d, из них без назначения на ноду — %d. Само переключение не перенесёт эти подключения. Проверьте назначения и трафик через рабочую ноду.", "In multi-node mode the panel distributes configurations to assigned workers. Of %d enabled inbounds, %d have no assigned node. Changing the mode does not migrate those inbounds. Verify the assignments and traffic through a worker."), counts.Active, counts.Unassigned), nil
}

type AssistantScreen struct {
	QuestionID       string                  `json:"questionId,omitempty"`
	VerifiedControls []int                   `json:"verifiedControls,omitempty"`
	VerifiedControl  int                     `json:"verifiedControl,omitempty"`
	Page             string                  `json:"page"`
	Dialog           string                  `json:"dialog,omitempty"`
	Receipt          string                  `json:"receipt,omitempty"`
	Pages            []string                `json:"pages,omitempty"`
	Controls         []string                `json:"controls,omitempty"`
	TotalControls    int                     `json:"totalControls,omitempty"`
	Observations     []assistantControlState `json:"observations,omitempty"`
}

type assistantControlState struct {
	Control int      `json:"control"`
	Type    string   `json:"type"`
	Label   string   `json:"label"`
	Context string   `json:"context,omitempty"`
	Value   *string  `json:"value,omitempty"`
	Checked *bool    `json:"checked,omitempty"`
	Options []string `json:"options,omitempty"`
	Auto    bool     `json:"auto,omitempty"`
}

func (s AssistantScreen) observed(id int) (assistantControlState, bool) {
	if id < 1 || id > len(s.Controls) {
		return assistantControlState{}, false
	}
	for _, state := range s.Observations {
		if id == state.Control && !strings.HasPrefix(s.Controls[id-1], "manual · ") {
			return state, true
		}
	}
	return assistantControlState{}, false
}

func (state assistantControlState) detail(lang string) string {
	switch {
	case state.Checked != nil:
		return settingDisplay(lang, strconv.FormatBool(*state.Checked))
	case state.Value != nil && *state.Value == "":
		return assistantText(lang, "пусто", "empty")
	case state.Value != nil:
		return *state.Value
	}
	return ""
}

func (s AssistantScreen) readControls(lang string, ids []int, shown map[int]bool) (AssistantReply, bool) {
	if len(ids) == 0 || len(ids) > 12 {
		return AssistantReply{}, false
	}
	var lines []string
	for i, id := range ids {
		if id < 1 || id > len(s.Controls) || !shown[id] {
			return AssistantReply{}, false
		}
		if slices.Contains(ids[:i], id) {
			continue
		}
		label := assistantControlLabel(s.Controls[id-1])
		value := ""
		if state, ok := s.observed(id); ok {
			value = state.detail(lang)
		}
		if value == "" {
			value = assistantText(lang, "значение недоступно для чтения", "value unavailable")
		}
		lines = append(lines, label+" · "+value)
	}
	return AssistantReply{Text: strings.Join(lines, "\n"), Page: s.Page}, true
}

var panelPageNames = map[string][2]string{
	"network-map": {"Карта сети", "Network Map"},
	"diagnostics": {"Диагностика", "Diagnostics"},
	"dashboard":   {"Обзор", "Dashboard"}, "inbounds": {"Подключения", "Inbounds"}, "clients": {"Клиенты", "Clients"},
	"clients/statistics": {"Статистика клиентов", "Client statistics"}, "hosts": {"Хосты", "Hosts"}, "bundles": {"Пакеты", "Bundles"}, "groups": {"Группы", "Groups"},
	"nodes": {"Ноды", "Nodes"}, "nodes/balancers": {"Балансировщики", "Balancers"}, "nodes/geography": {"География", "Geography"}, "nodes/statistics": {"Статистика нод", "Node statistics"}, "nodes/mesh": {"Mesh и релеи", "Mesh and relays"},
	"outbounds": {"Исходящие подключения", "Outbounds"}, "xray": {"Конфигурация Xray", "Xray configuration"}, "xray/geo": {"Геофайлы", "Geo files"}, "xray-core-config-profiles": {"Профили конфигурации ядра", "Core configuration profiles"},
	"settings/general": {"Настройки → Панель и общее", "Settings → General"}, "settings/security": {"Настройки → Безопасность", "Settings → Security"},
	"settings/telegram": {"Настройки → Telegram", "Settings → Telegram"}, "settings/subscription": {"Настройки → Подписка и JSON", "Settings → Subscription and JSON"},
	"settings/grafana": {"Настройки → Grafana", "Settings → Grafana"}, "access": {"Пользователи и роли", "Users and roles"}, "db-inspector": {"Инспектор БД", "Database inspector"}, "api-docs": {"Документация API", "API documentation"}, "sub": {"Страница подписки", "Subscription page"},
}

var panelPages = func() []string {
	pages := make([]string, 0, len(panelPageNames))
	for p := range panelPageNames {
		pages = append(pages, p)
	}
	slices.Sort(pages)
	return pages
}()

func assistantPageName(lang, page string) string {
	name := panelPageNames[page]
	return assistantText(lang, name[0], name[1])
}

func assistantControlLabel(control string) string {
	_, label, ok := strings.Cut(control, " · ")
	if ok {
		return label
	}
	return control
}

func (s AssistantScreen) valid() bool {
	if len(s.QuestionID) > 64 {
		return false
	}
	verified := s.VerifiedControls
	if len(verified) > 90 {
		return false
	}
	if s.VerifiedControl != 0 {
		verified = append(slices.Clone(verified), s.VerifiedControl)
	}
	for _, id := range verified {
		if id < 1 || id > len(s.Controls) || s.Dialog == "" {
			return false
		}
		kind, _, _ := strings.Cut(s.Controls[id-1], " · ")
		if kind != "field" && kind != "select" && kind != "toggle" {
			return false
		}
	}
	if s.Receipt != "" && s.Receipt != "success" && s.Receipt != "error" {
		return false
	}
	if s.TotalControls < 0 || len(s.Observations) > len(s.Controls) {
		return false
	}
	if s.Page != "" && !slices.Contains(panelPages, s.Page) || len(s.Dialog) > 240 || strings.ContainsAny(s.Dialog, "\r\n") || len(s.Pages) > 40 || len(s.Controls) > 90 {
		return false
	}
	for _, p := range s.Pages {
		if !slices.Contains(panelPages, p) {
			return false
		}
	}
	for _, label := range s.Controls {
		if label == "" || len(label) > 512 || strings.ContainsAny(label, "\r\n") {
			return false
		}
	}
	seen := map[int]bool{}
	for _, state := range s.Observations {
		if state.Control < 1 || state.Control > len(s.Controls) || seen[state.Control] || len(state.Label) > 512 || len(state.Context) > 512 || len(state.Type) > 32 || len(state.Options) > 48 || (state.Value != nil && len(*state.Value) > 1024) {
			return false
		}
		for _, option := range state.Options {
			if len(option) > 512 {
				return false
			}
		}
		seen[state.Control] = true
	}
	return true
}

var errAssistantNodeMode = errors.New("Multi-node mode is disabled")

func assistantNodeResource(kind string) bool {
	return kind == "nodes" || kind == "pools" || kind == "balancers"
}

func assistantNodePage(page string) bool { return page == "nodes" || strings.HasPrefix(page, "nodes/") }

func assistantNodeModeReply(lang string) AssistantReply {
	return AssistantReply{Page: "settings/general", Text: assistantText(lang, "Режим нескольких нод выключен. Для управления нодами, пулами и балансировщиками включите его в общих настройках.", "Multi-node mode is off. Enable it in General settings to manage nodes, pools and balancers.")}
}
