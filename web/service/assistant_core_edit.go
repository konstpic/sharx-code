package service

import (
	"context"
	"errors"
	"strconv"

	"github.com/konstpic/sharx-code/v2/database"
	"github.com/konstpic/sharx-code/v2/database/model"
)

// Only numeric server parameters enter the plan. Authentication material and
// existing client settings remain in the database on every path.
func assistantCoreField(step AssistantStep) (model.Protocol, string, int, error) {
	n, err := strconv.Atoi(step.Value)
	if err == nil {
		switch step.Setting {
		case "server.max_connections", "maxConnections":
			if n >= 0 && n <= 2147483647 {
				return model.Telemt, "maxConnections", n, nil
			}
		case "mtu":
			if n >= 576 && n <= 65535 {
				return model.AmneziaWG, "mtu", n, nil
			}
		}
	}
	return "", "", 0, errors.New("Choose Telemt maxConnections (0–2147483647) or AmneziaWG mtu (576–65535)")
}

func assistantCoreFieldPreview(ctx context.Context, owner int, s *AssistantStep) error {
	protocol, field, _, err := assistantCoreField(*s)
	if err != nil {
		return err
	}
	var value string
	q := database.GetDB().WithContext(ctx).Raw("SELECT coalesce(settings::jsonb ->> ?,'') FROM inbounds WHERE id=? AND user_id=? AND protocol=?", field, s.InboundID, owner, protocol).Scan(&value)
	if q.Error != nil {
		return q.Error
	}
	if q.RowsAffected != 1 {
		return errors.New("Choose an owned inbound of the corresponding core")
	}
	s.Before = value
	return nil
}

func setAssistantCoreField(ctx context.Context, owner int, s AssistantStep) (int, string, error) {
	protocol, field, n, err := assistantCoreField(s)
	if err != nil {
		return 0, "", err
	}
	db := database.GetDB().WithContext(ctx)
	var applied struct {
		Enable bool
		Value  int
	}
	q := db.Raw("UPDATE inbounds SET settings=jsonb_set(settings::jsonb,ARRAY[?::text],to_jsonb(?::int),true)::text WHERE id=? AND user_id=? AND protocol=? AND coalesce(settings::jsonb ->> ?,'')=? RETURNING enable,(settings::jsonb ->> ?)::int AS value", field, n, s.InboundID, owner, protocol, field, s.Before, field).Scan(&applied)
	if q.Error != nil {
		return 0, "", q.Error
	}
	if q.RowsAffected != 1 || applied.Value != n {
		return 0, "", errors.New("Core setting has changed. Request a fresh plan")
	}
	if applied.Enable {
		xs := XrayService{}
		multi, err := (&SettingService{}).GetMultiNodeMode()
		if err != nil {
			return s.InboundID, "", errors.New("Parameter saved, core synchronization failed")
		}
		if multi {
			ids, e := xs.NodeIDsForInboundIDs([]int{s.InboundID})
			if e != nil {
				return s.InboundID, "", errors.New("Parameter saved, core synchronization failed")
			}
			err = xs.applySidecarsToNodeIDsMulti(ids)
		} else if protocol == model.Telemt {
			err = ApplyLocalTelemtStandalone(&xs)
		} else {
			err = ApplyLocalAmneziaWgStandalone(&xs)
		}
		if err != nil {
			return s.InboundID, "", errors.New("Parameter saved, core synchronization failed")
		}
	}
	return s.InboundID, field + "=" + strconv.Itoa(n), nil
}
