package service

import (
	"context"
	"errors"
	"net/url"
	"regexp"
	"strconv"
	"strings"

	"github.com/konstpic/sharx-code/v2/database"
	"github.com/konstpic/sharx-code/v2/database/model"
	"gorm.io/gorm/clause"
)

// Only explicit operator literals are accepted. No model-selected destination is
// used and an active collector cannot be repointed by this staging operation.
var grafanaCollectorEdit = regexp.MustCompile(`(?i)^\s*(сохрани|установи|задай|очисти|save|set|clear)\s+(?:(?:адрес|url|endpoint)\s+)?(loki|victoriametrics)(?:\s+(?:url|endpoint))?(?:\s+(?:на\s+|to\s+)?(https?://\S+))?\s*$`)

func (a *Assistant) grafanaDraft(ctx context.Context, actor, owner int, lang, goal string) (AssistantReply, bool, error) {
	m := grafanaCollectorEdit.FindStringSubmatch(goal)
	if m == nil {
		return AssistantReply{}, false, nil
	}
	key, path := "grafanaLokiUrl", "/loki/api/v1/push"
	if strings.EqualFold(m[2], "VictoriaMetrics") {
		key, path = "grafanaVictoriaMetricsUrl", "/api/v1/import/prometheus"
	}
	clear := strings.EqualFold(m[1], "clear") || strings.EqualFold(m[1], "очисти")
	value := m[3]
	if !clear {
		u, err := url.ParseRequestURI(value)
		if err != nil || len(value) > 512 || u.Hostname() == "" || u.User != nil || u.RawQuery != "" || u.ForceQuery || u.Fragment != "" || u.Path != path || u.RawPath != "" || (u.Scheme != "http" && u.Scheme != "https") {
			return AssistantReply{Text: assistantText(lang, "Укажите полный HTTP(S)-адрес приёмника с путём ", "Specify an HTTP(S) collector URL with path ") + path}, true, nil
		}
	} else if value != "" {
		return AssistantReply{}, true, errors.New("clear accepts a collector name only")
	}
	step := AssistantStep{Tool: "set_grafana_endpoint", Setting: key, Value: value}
	db := database.GetDB().WithContext(ctx)
	if err := db.Raw("SELECT md5(COALESCE((SELECT value FROM settings WHERE key=?),''))", key).Scan(&step.grafanaDraftVersion).Error; err != nil {
		return AssistantReply{}, true, err
	}
	on, err := (&SettingService{}).getBool("grafanaEnable")
	if err != nil {
		return AssistantReply{}, true, err
	}
	if on {
		return AssistantReply{Text: assistantText(lang, "Приёмник можно подготовить при выключенной интеграции Grafana.", "Disable the Grafana integration before staging a collector.")}, true, nil
	}
	reply, err := a.proposal(ctx, actor, owner, lang, []AssistantStep{step})
	return reply, true, err
}

func applyGrafanaDraft(ctx context.Context, s AssistantStep) (int, string, error) {
	if s.grafanaDraftVersion == "" || (s.Setting != "grafanaLokiUrl" && s.Setting != "grafanaVictoriaMetricsUrl") {
		return 0, "", errors.New("review the operator-supplied Grafana collector")
	}
	err := withAssistantSettingsRevision(ctx, s.Setting, func(writer *SettingService) error {
		tx := writer.db()
		for _, kv := range []model.Setting{{Key: "grafanaEnable", Value: "false"}, {Key: s.Setting, Value: ""}} {
			if err := tx.Clauses(clause.OnConflict{Columns: []clause.Column{{Name: "key"}}, DoNothing: true}).Create(&kv).Error; err != nil {
				return err
			}
		}
		var stored string
		if e := tx.Raw("SELECT value FROM settings WHERE key='grafanaEnable' FOR UPDATE").Scan(&stored).Error; e != nil {
			return e
		}
		enabled, parseErr := strconv.ParseBool(stored)
		if enabled || parseErr != nil {
			return errors.New("Grafana was enabled; review the target in native settings")
		}
		r := tx.Model(&model.Setting{}).Where("key=? AND md5(value)=?", s.Setting, s.grafanaDraftVersion).Update("value", s.Value)
		if r.Error != nil {
			return r.Error
		}
		if r.RowsAffected != 1 {
			return errors.New("Grafana collector changed after preview")
		}
		var matched bool
		if e := tx.Raw("SELECT value=? FROM settings WHERE key=?", s.Value, s.Setting).Scan(&matched).Error; e != nil {
			return e
		}
		if !matched {
			return errors.New("Grafana collector was not saved")
		}
		return nil
	})
	return 0, "", err
}
