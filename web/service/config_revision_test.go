package service

import (
	"errors"
	"fmt"
	"strings"
	"testing"

	"github.com/konstpic/sharx-code/v2/database"

	"github.com/konstpic/sharx-code/v2/database/model"
	"github.com/konstpic/sharx-code/v2/database/testdb"
	"gorm.io/gorm"
)

func TestConfigRevisionTemplate(t *testing.T) {
	db := testdb.New(t)
	a := Actor{Principal: &Principal{Username: "editor"}}
	if err := db.Create(&model.Setting{Key: "other", Value: "one"}).Error; err != nil {
		t.Fatal(err)
	}
	if err := db.Model(&model.Setting{}).Where("key=?", "other").Update("value", "two").Error; err != nil {
		t.Fatal(err)
	}
	if r, e := ListConfigRevisions(1, 0); e != nil || len(r) != 0 {
		t.Fatal("unrelated setting recorded", e)
	}
	const initial = `{"log":{"loglevel":"info"}}`
	for _, v := range []string{initial, initial, `{"outbounds":[]}`} {
		if err := SaveTemplateAs(a, v); err != nil {
			t.Fatal(err)
		}
	}
	rows, e := ListConfigRevisions(1, 0)
	if e != nil || len(rows) != 1 || rows[0].Previous != "" || rows[0].Replacement != "" || rows[0].Actor != "editor" {
		t.Fatal("unexpected list", e, len(rows))
	}
	r, e := GetConfigRevision(1, rows[0].ID)
	if e != nil || r.Previous != initial || r.Replacement != r.Current || r.CurrentHash == "" {
		t.Fatal("missing details", e)
	}
	if err := SaveTemplateAs(a, "{\"inbounds\":[]}"); err != nil {
		t.Fatal(err)
	}
	if _, e := RestoreConfigRevision(a, 1, r.ID, r.CurrentHash); !errors.Is(e, ErrRevisionConflict) {
		t.Fatal("stale edit", e)
	}
	r, e = GetConfigRevision(1, r.ID)
	if e != nil {
		t.Fatal(e)
	}
	if _, e = RestoreConfigRevision(a, 1, r.ID, r.CurrentHash); e != nil {
		t.Fatal(e)
	}
	rows, e = ListConfigRevisions(1, 0)
	if e != nil || len(rows) != 3 || rows[0].RestoredFrom == nil || *rows[0].RestoredFrom != r.ID {
		t.Fatal("restore untracked", e)
	}
	if current, e := (&SettingService{}).GetXrayConfigTemplate(); e != nil || current != initial {
		t.Fatal("restore failed", e)
	}
}

func TestConfigRevisionProfile(t *testing.T) {
	db := testdb.New(t)
	svc := XrayCoreConfigProfileService{}
	a := Actor{Principal: &Principal{Username: "editor"}}
	p, err := svc.AddProfile(&model.XrayCoreConfigProfile{Name: "jupiter", UserId: 1, ConfigJson: "{}", IsDefault: true})
	if err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 34; i++ {
		p.ConfigJson = fmt.Sprintf("{\"test\":%d}", i)
		if _, err := svc.UpdateProfileAs(p, a); err != nil {
			t.Fatal(err)
		}
	}
	rows, e := ListConfigRevisions(1, 0)
	if e != nil || len(rows) != 30 || rows[0].Name != "jupiter" || rows[0].Actor != "editor" {
		t.Fatal("history retention", len(rows), e)
	}
	if _, e := GetConfigRevision(2, rows[0].ID); !errors.Is(e, gorm.ErrRecordNotFound) {
		t.Fatal("cross-owner access", e)
	}
	if _, e := svc.ResetToDefaultAs(p.Id, 2, a); !errors.Is(e, gorm.ErrRecordNotFound) {
		t.Fatal("cross-owner reset", e)
	}
	r, e := GetConfigRevision(1, rows[0].ID)
	if e != nil {
		t.Fatal(e)
	}
	if _, e := RestoreConfigRevision(a, 1, r.ID, r.CurrentHash); e != nil {
		t.Fatal(e)
	}
	if cur, e := svc.GetProfile(p.Id); e != nil || cur.ConfigJson != r.Previous || !cur.IsDefault || cur.Name != p.Name {
		t.Fatal("invalid restore", e)
	}
	if e := db.Delete(p).Error; e != nil {
		t.Fatal(e)
	}
	if rows, e := ListConfigRevisions(1, 0); e != nil || len(rows) > 0 {
		t.Fatal("history of deleted profile", e)
	}
}

func TestConfigRevisionWorkerSync(t *testing.T) {
	db := testdb.New(t)
	svc := XrayService{}
	if err := svc.SyncRestoredProfile(1); err != nil {
		t.Fatal(err)
	}
	if err := db.Create(&model.Node{Name: "disabled", Enable: false}).Error; err != nil {
		t.Fatal(err)
	}
	if err := db.Model(&model.Node{}).Where("name=?", "disabled").Update("enable", false).Error; err != nil {
		t.Fatal(err)
	}
	if err := svc.pushWorkerConfig([]int{1, 98765}, true); err == nil {
		t.Fatal("missing node silently ignored")
	}
	if err := svc.pushWorkerConfig([]int{1, 98765}, false); err != nil {
		t.Fatal("normal sync policy changed", err)
	}
}

func TestConfigRevisionRepairsTableOnlyRestore(t *testing.T) {
	db := testdb.New(t)
	if err := db.Exec("DROP FUNCTION sharx_record_config_revision() CASCADE").Error; err != nil {
		t.Fatal(err)
	}
	if err := database.NewMigrator(db).Migrate(); err != nil {
		t.Fatal(err)
	}
	if err := SaveTemplateAs(Actor{}, routeTestConfig); err != nil {
		t.Fatal(err)
	}
	if _, err := saveAssistantRouteAs(t.Context(), 1, routeTestStep(), Actor{Principal: &Principal{Username: "operator"}}); err != nil {
		t.Fatal(err)
	}
	rows, err := ListConfigRevisions(1, 0)
	if err != nil || len(rows) != 1 || rows[0].Actor != "operator" {
		t.Fatal("restore failed to repair revision actor", err)
	}
}

func TestAssistantManualXrayRollback(t *testing.T) {
	for lang, query := range map[string]string{"en": "How do I restore Xray history?", "ru": "Как восстановить Xray из истории?"} {
		doc, err := assistantManual(lang, "diagnostics", query)
		if err != nil || !strings.Contains(doc, "xray:update") {
			t.Fatalf("%s restore guide missing: %v", lang, err)
		}
	}
}
