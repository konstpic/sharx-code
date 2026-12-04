package service

import (
	"context"
	"errors"
	"fmt"
	"regexp"
	"strconv"

	"github.com/konstpic/sharx-code/v2/database"
	"github.com/konstpic/sharx-code/v2/database/model"
)

var assistantClientStatsQuestion = regexp.MustCompile(`(?i)^\s*(?:(?:покажи(?:те)?|открой(?:те)?|show(?: me)?)\s+)?(?:статистик[ау] (?:по )?клиент(?:ам|ов)|сводк[ау] по клиентам|client statistics|client traffic summary)[?!. ]*$`)

func assistantClientStats(ctx context.Context, owner int, lang string) (AssistantReply, error) {
	var stats struct {
		Clients, Enabled, Grouped, Devices, IP, Up, Down, AllTime int64
	}
	err := database.GetDB().WithContext(ctx).Model(&model.ClientEntity{}).Where("user_id = ?", owner).
		Select("count(*) AS clients, count(*) FILTER (WHERE enable) AS enabled, count(group_id) AS grouped, count(*) FILTER (WHERE hwid_enabled) AS devices, count(*) FILTER (WHERE ip_limit_enabled) AS ip, coalesce(sum(up),0) AS up, coalesce(sum(down),0) AS down, coalesce(sum(all_time),0) AS all_time").Scan(&stats).Error
	if err != nil {
		return AssistantReply{}, err
	}
	text := fmt.Sprintf(assistantText(lang, "Клиенты · %d (включены · %d, в группах · %d)\nОграничение по HWID включено · %d\nОграничение по IP включено · %d\nТекущие счётчики · %d байт отправлено, %d байт получено\nТрафик за всё время · %d байт", "Clients · %d (enabled · %d, grouped · %d)\nHWID limit enabled · %d\nIP limit enabled · %d\nCurrent counters · %d bytes uploaded, %d bytes downloaded\nAll-time traffic · %d bytes"), stats.Clients, stats.Enabled, stats.Grouped, stats.Devices, stats.IP, stats.Up, stats.Down, stats.AllTime)
	return AssistantReply{Page: "clients/statistics", Text: text}, nil
}

func assistantClientLimit(value string) (int, error) {
	if value == "off" {
		return 0, nil
	}
	n, err := strconv.ParseInt(value, 10, 32)
	if err != nil || n < 1 || strconv.FormatInt(n, 10) != value {
		return 0, errors.New("Choose a positive whole-number limit, or off to disable the limit")
	}
	return int(n), nil
}

func setAssistantClientLimit(ctx context.Context, owner int, s AssistantStep) (int, string, error) {
	n, err := assistantClientLimit(s.Value)
	if err != nil {
		return 0, "", err
	}
	clients := &ClientService{}
	switch s.Tool {
	case "set_client_hwid_limit":
		err = clients.BulkSetHWIDLimit(owner, []int{s.ClientID}, n, n > 0)
	case "set_client_ip_limit":
		err = clients.BulkSetIPLimit(owner, []int{s.ClientID}, n, n > 0)
	default:
		return 0, "", errors.New("Unsupported client limit")
	}
	if err != nil {
		return 0, "", err
	}
	var c model.ClientEntity
	if err = database.GetDB().WithContext(ctx).Select("hwid_enabled", "max_hwid", "ip_limit_enabled", "max_ips").Where("id = ? AND user_id = ?", s.ClientID, owner).Take(&c).Error; err != nil {
		return 0, "", err
	}
	enabled, max := c.IPLimitEnabled, c.MaxIPs
	if s.Tool == "set_client_hwid_limit" {
		enabled, max = c.HWIDEnabled, c.MaxHWID
	}
	if enabled != (n > 0) || max != n {
		return 0, "", errors.New("Could not verify the saved client limit")
	}
	return s.ClientID, s.Value, nil
}
