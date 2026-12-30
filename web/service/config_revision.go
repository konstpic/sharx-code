package service

import (
	"errors"
	"strconv"
	"strings"
	"time"

	"github.com/konstpic/sharx-code/v2/database"
	"github.com/konstpic/sharx-code/v2/database/model"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

type ConfigRevision struct {
	ID           int64  `json:"id"`
	ProfileID    *int   `json:"profileId"`
	Name         string `json:"name"`
	Actor        string `json:"actor"`
	ChangedAt    int64  `json:"changedAt"`
	RestoredFrom *int64 `json:"restoredFrom,omitempty"`
	Previous     string `json:"previous,omitempty"`
	Replacement  string `json:"replacement,omitempty"`
	Current      string `json:"current,omitempty" gorm:"-"`
	CurrentHash  string `json:"currentHash,omitempty" gorm:"-"`
}

func revisionActor(tx *gorm.DB, actor Actor, source int64) error {
	name := "system"
	if actor.Principal != nil {
		name = actor.Principal.Username
	}
	from := ""
	if source > 0 {
		from = strconv.FormatInt(source, 10)
	}
	return tx.Exec("SELECT set_config('sharx.change_actor', ?, true), set_config('sharx.restored_from', ?, true)", name, from).Error
}

func revisionQuery(db *gorm.DB, owner int, detail bool) *gorm.DB {
	fields := "r.id,r.profile_id,r.actor,r.changed_at,r.restored_from,p.name"
	if detail {
		fields += ",r.previous,r.replacement"
	}
	return db.Table("config_revisions r").Select(fields).Joins("LEFT JOIN xray_core_config_profiles p ON p.id=r.profile_id").
		Where("(r.profile_id IS NULL OR p.user_id=?)", owner)
}

func ListConfigRevisions(owner int, before int64) ([]ConfigRevision, error) {
	rows := []ConfigRevision{}
	q := revisionQuery(database.GetDB(), owner, false)
	if before > 0 {
		q = q.Where("r.id < ?", before)
	}
	err := q.Order("r.id DESC").Limit(50).Scan(&rows).Error
	return rows, err
}

func loadRevision(db *gorm.DB, owner int, id int64, lock bool) (ConfigRevision, error) {
	var r ConfigRevision
	err := revisionQuery(db, owner, true).Where("r.id=?", id).Take(&r).Error
	if err != nil {
		return r, err
	}
	if lock {
		db = db.Clauses(clause.Locking{Strength: "UPDATE"})
	}
	var raw string
	if r.ProfileID == nil {
		var current model.Setting
		err = db.Where("key=?", "xrayTemplateConfig").First(&current).Error
		raw = current.Value
	} else {
		var current model.XrayCoreConfigProfile
		err = db.Where("user_id=?", owner).First(&current, *r.ProfileID).Error
		raw = current.ConfigJson
	}
	r.Current = raw
	r.CurrentHash = coreConfigContentHash(raw)
	return r, err
}

func GetConfigRevision(owner int, id int64) (ConfigRevision, error) {
	return loadRevision(database.GetDB(), owner, id, false)
}

var ErrRevisionConflict = errors.New("configuration changed since preview, refresh history")

// RestoreConfigRevision restores JSON only. Names, memberships and default flags stay intact.
// The same trigger records the restore and allows the operator to undo it.
func RestoreConfigRevision(actor Actor, owner int, id int64, expected string) (ConfigRevision, error) {
	var r ConfigRevision
	err := database.GetDB().Transaction(func(tx *gorm.DB) error {
		var err error
		r, err = loadRevision(tx, owner, id, true)
		if err != nil {
			return err
		}
		if expected == "" || r.CurrentHash != expected {
			return ErrRevisionConflict
		}
		if coreConfigContentHash(r.Previous) == expected {
			return errors.New("configuration already active")
		}
		if !strings.HasPrefix(strings.TrimSpace(r.Previous), "{") || (&XraySettingService{}).CheckXrayConfig(r.Previous) != nil {
			return errors.New("invalid saved Xray config")
		}
		if err := revisionActor(tx, actor, id); err != nil {
			return err
		}
		if r.ProfileID == nil {
			return tx.Model(&model.Setting{}).Where("key=?", "xrayTemplateConfig").Update("value", r.Previous).Error
		}
		return tx.Model(&model.XrayCoreConfigProfile{}).Where("id=? AND user_id=?", *r.ProfileID, owner).Updates(map[string]any{"config_json": r.Previous, "updated_at": time.Now().Unix()}).Error
	})
	return r, err
}

func SaveTemplateAs(actor Actor, raw string) error {
	if err := (&XraySettingService{}).CheckXrayConfig(raw); err != nil {
		return err
	}
	return database.GetDB().Transaction(func(tx *gorm.DB) error {
		if err := revisionActor(tx, actor, 0); err != nil {
			return err
		}
		var s model.Setting
		if err := tx.Exec("SELECT pg_advisory_xact_lock(218079)").Error; err != nil {
			return err
		}
		if err := tx.Where("key=?", "xrayTemplateConfig").Attrs(model.Setting{Key: "xrayTemplateConfig", Value: defaultXrayTemplateConfig}).FirstOrCreate(&s).Error; err != nil {
			return err
		}
		return tx.Model(&s).Update("value", raw).Error
	})
}
func ResetTemplateAs(actor Actor) error { return SaveTemplateAs(actor, defaultXrayTemplateConfig) }
