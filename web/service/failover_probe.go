package service

import (
	"errors"
	"net/netip"
	"net/url"
	"strconv"
	"strings"
	"unicode"

	"github.com/konstpic/sharx-code/v2/database"
	"github.com/konstpic/sharx-code/v2/database/model"
	"github.com/konstpic/sharx-code/v2/web/entity"
	"gorm.io/gorm/clause"
)

const (
	probeDestinationKey = "subJsonFailoverProbeDestination"
	probeIntervalKey    = "subJsonFailoverProbeInterval"
	probeTimeoutKey     = "subJsonFailoverProbeTimeout"
)

type FailoverProbeSettings struct {
	Destination string `json:"destination"`
	Interval    string `json:"interval"`
	Timeout     string `json:"timeout"`
}

// Read all three fields from the same statement so the subscription generator
// never combines a newly saved destination with previous timing settings.
func (*SettingService) ReadFailoverProbe() (FailoverProbeSettings, error) {
	var rows []model.Setting
	var settings FailoverProbeSettings
	err := database.GetDB().Select("key,value").Where("key IN ?", []string{probeDestinationKey, probeIntervalKey, probeTimeoutKey}).Find(&rows).Error
	if err != nil {
		return settings, err
	}
	for _, row := range rows {
		v := strings.TrimSpace(row.Value)
		switch row.Key {
		case probeDestinationKey:
			settings.Destination = v
		case probeIntervalKey:
			settings.Interval = v
		case probeTimeoutKey:
			settings.Timeout = v
		}
	}
	return settings, nil
}

// An empty string explicitly restores the default. Omitted fields never enter
// the SQL statement, so saving a changed timeout cannot clobber another edit.
type FailoverProbePatch struct {
	Destination *string `json:"destination"`
	Interval    *string `json:"interval"`
	Timeout     *string `json:"timeout"`
}

func (s *SettingService) UpdateFailoverProbe(p FailoverProbePatch) error {
	var rows []model.Setting
	var values entity.AllSetting
	for _, f := range []struct {
		key          string
		value, field *string
	}{
		{probeDestinationKey, p.Destination, &values.SubJsonFailoverProbeDestination},
		{probeIntervalKey, p.Interval, &values.SubJsonFailoverProbeInterval},
		{probeTimeoutKey, p.Timeout, &values.SubJsonFailoverProbeTimeout},
	} {
		if f.value == nil {
			continue
		}
		*f.field = strings.TrimSpace(*f.value)
		rows = append(rows, model.Setting{Key: f.key, Value: *f.field})
	}
	if len(rows) == 0 {
		return errors.New("no failover probe settings supplied")
	}
	if err := validateFailoverProbeSettings(&values); err != nil {
		return err
	}
	return s.withSettingsRevision(0, func(w *SettingService, _ *entity.AllSetting) error {
		return w.db().Clauses(clause.OnConflict{Columns: []clause.Column{{Name: "key"}}, DoUpdates: clause.AssignmentColumns([]string{"value"})}).Create(&rows).Error
	})
}

// The URL is embedded in the client's subscription. The panel never fetches it.
func validFailoverDestination(v string) bool {
	if v == "" {
		return true
	}
	if strings.ContainsAny(v, "#\\") || strings.IndexFunc(v, unicode.IsSpace) != -1 {
		return false
	}
	u, err := url.ParseRequestURI(v)
	if err != nil || (u.Scheme != "https" && u.Scheme != "http") || u.Hostname() == "" || u.User != nil || strings.HasSuffix(u.Host, ":") {
		return false
	}
	if strings.HasPrefix(u.Host, "[") {
		addr, err := netip.ParseAddr(u.Hostname())
		if err != nil || !addr.Is6() {
			return false
		}
	} else if strings.Contains(u.Hostname(), ":") {
		return false
	}
	if port := u.Port(); port != "" {
		n, e := strconv.Atoi(port)
		if e != nil || n < 1 || n > 65535 {
			return false
		}
	}
	return true
}
