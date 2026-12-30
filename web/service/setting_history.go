package service

import (
	"encoding/json"
	"errors"
	"fmt"
	"reflect"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/konstpic/sharx-code/v2/database"
	"github.com/konstpic/sharx-code/v2/web/entity"
	"gorm.io/gorm"
)

type settingSnapshotValues map[string]json.RawMessage
type settingRecord struct {
	ID           int64
	Actor        string
	ChangedAt    int64
	RestoredFrom *int64
	Fields       string
	Snapshot     string
	Changes      string
}

func (settingRecord) TableName() string { return "panel_setting_revisions" }

type SettingRevision struct {
	ID           int64                 `json:"id"`
	Actor        string                `json:"actor"`
	ChangedAt    int64                 `json:"changedAt"`
	RestoredFrom *int64                `json:"restoredFrom,omitempty"`
	Fields       []string              `json:"fields"`
	Before       settingSnapshotValues `json:"before"`
	After        settingSnapshotValues `json:"after,omitempty"`
	Current      settingSnapshotValues `json:"current,omitempty"`
	CurrentHash  string                `json:"currentHash,omitempty"`
}

// Only the public panel form is versioned. Arbitrary settings, credentials,
// private paths, raw headers, external URLs and free-form JSON never enter a snapshot.
// New string fields require an explicit decision before becoming restorable.
func historyValueAllowed(field reflect.StructField) bool {
	switch field.Name {
	case "TwoFactorEnable", "TwoFactorTelegram", "TgTwoFactorEnable":
		return false
	}
	if field.Type.Kind() == reflect.Bool || field.Type.Kind() == reflect.Int {
		return true
	}
	switch field.Tag.Get("json") {
	case "webListen", "webDomain", "remarkModel", "datepicker", "tgRunTime", "tgLang", "timeLocation",
		"subTitle", "subListen", "subDomain", "subProviderIDMethod", "subPageTheme", "subPageBrandText",
		"subJsonFailoverProbeInterval", "subJsonFailoverProbeTimeout", "hwidMode", "ipLimitEnforcement",
		"ipLimitExcessPolicy", "panelLogLevel", "subAppGateAllowedApps", "subAppGateBlockedApps":
		return true
	}
	return false
}

var panelSettingFields = func() map[string]reflect.StructField {
	t := reflect.TypeOf(entity.AllSetting{})
	out := make(map[string]reflect.StructField, t.NumField())
	for i := 0; i < t.NumField(); i++ {
		field := t.Field(i)
		if key := field.Tag.Get("json"); key != "" && key != "-" {
			out[key] = field
		}
	}
	return out
}()

func settingSnapshot(v *entity.AllSetting, locked map[string]bool) settingSnapshotValues {
	result := settingSnapshotValues{}
	rv := reflect.ValueOf(v).Elem()
	for key, f := range panelSettingFields {
		if locked[key] || !historyValueAllowed(f) {
			continue
		}
		value, _ := json.Marshal(rv.FieldByIndex(f.Index).Interface())
		result[key] = value
	}
	return result
}
func actorName(a Actor) string {
	if a.Principal != nil && a.Principal.Username != "" {
		return a.Principal.Username
	}
	return "system"
}
func (s *SettingService) db() *gorm.DB {
	if s.transaction != nil {
		return s.transaction
	}
	return database.GetDB()
}

func (s SettingService) WithActor(a Actor) *SettingService { s.actor = a; return &s }

// Serialize form saves, partial edits and restores with other writers of settings.
// DB and history commit together. Runtime side effects are deferred until commit.
func (s *SettingService) withSettingsRevision(source int64, fn func(*SettingService, *entity.AllSetting) error) error {
	return s.recordSettingsChange(source, false, fn)
}

func (s *SettingService) recordSettingsChange(source int64, reset bool, fn func(*SettingService, *entity.AllSetting) error) error {
	db := s.db()
	if db == nil {
		return errors.New("settings database unavailable")
	}
	return db.Transaction(func(tx *gorm.DB) error {
		if err := tx.Exec("LOCK TABLE settings IN SHARE ROW EXCLUSIVE MODE").Error; err != nil {
			return err
		}
		writer := *s
		writer.transaction = tx
		before, err := writer.GetAllSetting()
		if err != nil {
			// A malformed legacy number must not lock out CLI recovery.
			// In this case record a reset marker only, never invented values.
			var malformed *strconv.NumError
			if !reset || !errors.As(err, &malformed) {
				return err
			}
			if err := fn(&writer, nil); err != nil {
				return err
			}
			return writer.insertSettingRevision(settingRecord{Fields: "reset", Snapshot: "{}", Changes: "{}"})
		}
		if err := fn(&writer, before); err != nil {
			return err
		}
		after, err := writer.GetAllSetting()
		if err != nil {
			return err
		}
		locked := s.PanelEnvMeta()
		old, newValues := reflect.ValueOf(before).Elem(), reflect.ValueOf(after).Elem()
		var fields []string
		values := settingSnapshot(after, locked)
		changes := settingSnapshotValues{}
		for key, f := range panelSettingFields {
			if locked[key] || reflect.DeepEqual(old.FieldByIndex(f.Index).Interface(), newValues.FieldByIndex(f.Index).Interface()) {
				continue
			}
			fields = append(fields, key)
			if raw, ok := values[key]; ok {
				changes[key] = raw
			}
		}
		if len(fields) == 0 {
			return nil
		}
		slices.Sort(fields)
		snapshot, err := json.Marshal(settingSnapshot(before, locked))
		if err != nil {
			return err
		}
		delta, err := json.Marshal(changes)
		if err != nil {
			return err
		}
		row := settingRecord{Fields: strings.Join(fields, ","), Snapshot: string(snapshot), Changes: string(delta)}
		if source > 0 {
			row.RestoredFrom = &source
		}
		return writer.insertSettingRevision(row)
	})
}

func (s *SettingService) insertSettingRevision(row settingRecord) error {
	row.Actor = actorName(s.actor)
	row.ChangedAt = time.Now().UnixMilli()
	if err := s.db().Create(&row).Error; err != nil {
		return err
	}
	return s.db().Exec("DELETE FROM panel_setting_revisions WHERE id IN (SELECT id FROM panel_setting_revisions ORDER BY id DESC OFFSET 30)").Error
}

func (r settingRecord) metadata() SettingRevision {
	return SettingRevision{ID: r.ID, Actor: r.Actor, ChangedAt: r.ChangedAt, RestoredFrom: r.RestoredFrom, Fields: strings.Split(r.Fields, ",")}
}
func (s *SettingService) SettingHistory() ([]SettingRevision, error) {
	var data []settingRecord
	err := s.db().Select("id, actor, changed_at, fields, restored_from").Order("id DESC").Limit(30).Find(&data).Error
	result := make([]SettingRevision, 0, len(data))
	for _, r := range data {
		result = append(result, r.metadata())
	}
	return result, err
}

func (s *SettingService) settingPreview(id int64, cur *entity.AllSetting) (SettingRevision, error) {
	var row settingRecord
	if err := s.db().First(&row, id).Error; err != nil {
		return SettingRevision{}, err
	}
	r := row.metadata()
	var snapshot, changes settingSnapshotValues
	if json.Unmarshal([]byte(row.Snapshot), &snapshot) != nil || json.Unmarshal([]byte(row.Changes), &changes) != nil {
		return r, errors.New("bad settings history")
	}
	r.Current = settingSnapshot(cur, s.PanelEnvMeta())
	r.Before = settingSnapshotValues{}
	r.After = settingSnapshotValues{}
	for key := range r.Current {
		if v, ok := snapshot[key]; ok {
			r.Before[key] = v
		}
		if v, ok := changes[key]; ok {
			r.After[key] = v
		}
	}
	// No credential-derived hashes leave the backend. A new revision also
	// invalidates a preview when a redacted field changed.
	var last int64
	if err := s.db().Raw("SELECT COALESCE(max(id),0) FROM panel_setting_revisions").Scan(&last).Error; err != nil {
		return r, err
	}
	encoded, _ := json.Marshal(r.Current)
	r.CurrentHash = coreConfigContentHash(fmt.Sprintf("%d:%s", last, encoded))
	return r, nil
}

func (s *SettingService) PreviewSettings(id int64) (preview SettingRevision, err error) {
	err = s.db().Transaction(func(tx *gorm.DB) error {
		if e := tx.Exec("SET TRANSACTION ISOLATION LEVEL REPEATABLE READ, READ ONLY").Error; e != nil {
			return e
		}
		reader := *s
		reader.transaction = tx
		cur, e := reader.GetAllSetting()
		if e != nil {
			return e
		}
		preview, e = reader.settingPreview(id, cur)
		return e
	})
	return
}

func (s *SettingService) RestoreSettings(id int64, expected string, keys []string) error {
	if id <= 0 || len(keys) == 0 || len(keys) > len(panelSettingFields) {
		return errors.New("invalid selection")
	}
	var applied entity.AllSetting
	err := s.withSettingsRevision(id, func(w *SettingService, cur *entity.AllSetting) error {
		r, err := w.settingPreview(id, cur)
		if err != nil {
			return err
		}
		if r.CurrentHash != expected {
			return ErrRevisionConflict
		}
		applied = *cur
		chosen := map[string]bool{}
		for _, key := range keys {
			v, ok := r.Before[key]
			f, known := panelSettingFields[key]
			if !ok || !known || chosen[key] || string(v) == string(r.Current[key]) {
				return errors.New("unavailable field")
			}
			chosen[key] = true
			if err := json.Unmarshal(v, reflect.ValueOf(&applied).Elem().FieldByIndex(f.Index).Addr().Interface()); err != nil {
				return err
			}
		}
		return w.writeSettings(cur, &applied, chosen)
	})
	if err == nil {
		// A selective restore must not rewrite the Xray template or restart
		// a local process due to an unrelated change such as page size.
		for _, k := range keys {
			if k == "panelLogLevel" || strings.HasPrefix(k, "grafana") || strings.HasPrefix(k, "logRotate") {
				s.applyPanelLogging(&applied)
				break
			}
		}
	}
	return err
}

func (s *SettingService) latestSettingsRevision() (int64, error) {
	var version int64
	err := s.db().Raw("SELECT COALESCE(max(id),0) FROM panel_setting_revisions").Scan(&version).Error
	return version, err
}

func (s *SettingService) FormWithRevision() (form *entity.AllSetting, version int64, err error) {
	err = s.db().Transaction(func(tx *gorm.DB) error {
		if e := tx.Exec("SET TRANSACTION ISOLATION LEVEL REPEATABLE READ, READ ONLY").Error; e != nil {
			return e
		}
		reader := *s
		reader.transaction = tx
		var e error
		form, e = reader.GetAllSetting()
		if e != nil {
			return e
		}
		version, e = reader.latestSettingsRevision()
		return e
	})
	return
}
