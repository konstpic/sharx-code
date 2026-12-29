package service

import (
	"encoding/json"
	"errors"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/konstpic/sharx-code/v2/database/testdb"
	"github.com/konstpic/sharx-code/v2/web/entity"
)

func TestSettingHistorySnapshotAndSelectiveRestore(t *testing.T) {
	db := testdb.New(t)
	t.Setenv("XUI_LOG_FOLDER", t.TempDir())
	// No running core in this settings-only test. Suppress the normal
	// startup correction of log paths in the placeholder template.
	if err := db.Exec("UPDATE settings SET value='' WHERE key='xrayTemplateConfig'").Error; err != nil {
		t.Fatal(err)
	}
	svc := (&SettingService{}).WithActor(Actor{Principal: &Principal{Username: "alice"}})
	cur, err := svc.GetAllSetting()
	if err != nil {
		t.Fatal(err)
	}
	before := *cur
	cur.PageSize += 3
	cur.SessionMaxAge += 10
	cur.TgBotToken = "sensitive-test-marker"
	cur.SubHeaders = "sensitive-header-marker"
	if err := svc.UpdateAllSetting(cur); err != nil {
		t.Fatal(err)
	}
	rows, err := svc.SettingHistory()
	if err != nil || len(rows) != 1 || rows[0].Actor != "alice" || !slices.Contains(rows[0].Fields, "tgBotToken") {
		t.Fatal("expected one save", err, rows)
	}
	var record settingRecord
	if err := db.First(&record).Error; err != nil {
		t.Fatal(err)
	}
	if strings.Contains(record.Snapshot+record.Changes, "sensitive-") {
		t.Fatal("sensitive settings persisted")
	}
	r, err := svc.PreviewSettings(rows[0].ID)
	if err != nil {
		t.Fatal(err)
	}
	if err := svc.RestoreSettings(r.ID, r.CurrentHash, []string{"tgBotToken"}); err == nil {
		t.Fatal("secret restored")
	}
	if err := svc.RestoreSettings(r.ID, r.CurrentHash, []string{"sessionMaxAge", "notASetting"}); err == nil {
		t.Fatal("unknown field accepted")
	}
	if err := svc.setInt("pageSize", cur.PageSize+1); err != nil {
		t.Fatal(err)
	}
	if err := svc.RestoreSettings(r.ID, r.CurrentHash, []string{"sessionMaxAge"}); !errors.Is(err, ErrRevisionConflict) {
		t.Fatal("accepted stale preview", err)
	}
	r, err = svc.PreviewSettings(r.ID)
	if err != nil {
		t.Fatal(err)
	}
	if err := svc.RestoreSettings(r.ID, r.CurrentHash, []string{"sessionMaxAge"}); err != nil {
		t.Fatal(err)
	}
	result, err := svc.GetAllSetting()
	if err != nil || result.PageSize != cur.PageSize+1 || result.SessionMaxAge != before.SessionMaxAge || result.TgBotToken != cur.TgBotToken {
		t.Fatal("selective restore touched unrelated settings", err)
	}
	rows, err = svc.SettingHistory()
	if err != nil || len(rows) != 3 || rows[0].RestoredFrom == nil || *rows[0].RestoredFrom != r.ID || !reflect.DeepEqual(rows[0].Fields, []string{"sessionMaxAge"}) {
		t.Fatal("missing restore metadata", err, rows)
	}
	for _, value := range []any{r, rows} {
		encoded, _ := json.Marshal(value)
		if strings.Contains(string(encoded), "sensitive-") {
			t.Fatal("secret in response")
		}
	}
	var count int64
	if err := db.Model(&settingRecord{}).Where("snapshot LIKE ? OR changes LIKE ?", "%sensitive-%", "%sensitive-%").Count(&count).Error; err != nil || count != 0 {
		t.Fatal("secret in subsequent snapshot")
	}
}
func TestSettingHistoryRetentionAndAtomicity(t *testing.T) {
	db := testdb.New(t)
	s := SettingService{}
	for i := 1; i <= 35; i++ {
		if err := s.setInt("pageSize", i+100); err != nil {
			t.Fatal(err)
		}
	}
	if err := s.setInt("pageSize", 135); err != nil {
		t.Fatal(err)
	}
	var count int64
	if err := db.Model(&settingRecord{}).Count(&count).Error; err != nil || count != 30 {
		t.Fatal("wrong retention", count, err)
	}
	rows, _ := s.SettingHistory()
	if rows[0].ID != 35 {
		t.Fatal("no-op saved twice")
	}
	if err := db.Exec("ALTER TABLE panel_setting_revisions ADD CONSTRAINT force_failure CHECK (actor <> 'system') NOT VALID").Error; err != nil {
		t.Fatal(err)
	}
	if err := s.setInt("pageSize", 151); err == nil {
		t.Fatal("simulated history failure ignored")
	}
	if got, err := s.getInt("pageSize"); err != nil || got != 135 {
		t.Fatal("not atomic", err)
	}
}
func TestSettingHistoryEnvironmentLock(t *testing.T) {
	testdb.New(t)
	s := SettingService{}
	if err := s.SetPort(48621); err != nil {
		t.Fatal(err)
	}
	rows, _ := s.SettingHistory()
	if len(rows) != 1 {
		t.Fatal(rows)
	}
	t.Setenv("XUI_WEB_PORT", "41990")
	r, err := s.PreviewSettings(rows[0].ID)
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := r.Before["webPort"]; ok {
		t.Fatal("env-locked field present")
	}
	if err := s.RestoreSettings(r.ID, r.CurrentHash, []string{"webPort"}); err == nil {
		t.Fatal("env-locked restore accepted")
	}
	if len(panelSettingFields) != reflect.TypeOf(entity.AllSetting{}).NumField() {
		t.Fatal("incomplete coverage")
	}
}

func TestSettingResetInvalidatesOpenForm(t *testing.T) {
	db := testdb.New(t)
	s := SettingService{}
	if err := s.setInt("pageSize", 219); err != nil {
		t.Fatal(err)
	}
	if err := s.saveSetting("xrayTemplateConfig", `{"outbounds":[]}`); err != nil {
		t.Fatal(err)
	}
	form, version, err := s.FormWithRevision()
	if err != nil {
		t.Fatal(err)
	}
	if err := s.ResetSettings(); err != nil {
		t.Fatal(err)
	}
	if err := s.UpdateCheckedSettings(form, &version, nil); !errors.Is(err, ErrRevisionConflict) {
		t.Fatal("accepted pre-reset settings", err)
	}
	rows, err := s.SettingHistory()
	if err != nil || len(rows) < 2 || !slices.Contains(rows[0].Fields, "pageSize") {
		t.Fatal("missing reset history", err)
	}
	var n int64
	if err := db.Table("config_revisions").Where("profile_id IS NULL AND previous = ?", `{"outbounds":[]}`).Count(&n).Error; err != nil || n != 1 {
		t.Fatal("template history lost", err)
	}
	if err := db.Exec("INSERT INTO settings (key, value) VALUES ('pageSize', 'bad-integer')").Error; err != nil {
		t.Fatal(err)
	}
	if err := s.ResetSettings(); err != nil {
		t.Fatal("legacy recovery failed", err)
	}
	rows, err = s.SettingHistory()
	if err != nil || len(rows) == 0 || !slices.Equal(rows[0].Fields, []string{"reset"}) {
		t.Fatal("missing recovery marker", err)
	}
	preview, err := s.PreviewSettings(rows[0].ID)
	if err != nil || preview.Before == nil || len(preview.Before) > 0 {
		t.Fatal("invalid recovery preview", err)
	}
}
