package service

import (
	"context"
	"encoding/json"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"
)

var clientColumnFilters = regexp.MustCompile(`(?i)^\s*(покажи|скрой|спрячь|включи|выключи|отключи|show|hide|enable|disable)\s+(?:(?:в\s+)?(?:статистике|таблице)\s+клиентов\s+)?(?:фильтры\s+(?:столбцов|колонок)|(?:the\s+)?column\s+filters)(?:\s+(?:в\s+(?:статистике|таблице)\s+клиентов|(?:in|for)\s+(?:the\s+)?client\s+(?:statistics|table)))?\s*[.!]?\s*$`)

func assistantClientFilterVisibility(ctx context.Context, actor int, goal string, screen AssistantScreen, lang string) (AssistantReply, bool, error) {
	m := clientColumnFilters.FindStringSubmatch(goal)
	if m == nil || !slices.Contains(screen.Pages, "clients") {
		return AssistantReply{}, false, nil
	}
	// A generic instruction on a different table refers to that table.
	lower := strings.ToLower(goal)
	if screen.Page != "clients" && !strings.Contains(lower, "клиент") && !strings.Contains(lower, "client") {
		return AssistantReply{}, false, nil
	}
	if screen.Page != "clients" {
		return AssistantReply{Page: "clients", Inspect: true, Text: assistantPageName(lang, "clients")}, true, nil
	}
	want := slices.Contains([]string{"покажи", "включи", "show", "enable"}, strings.ToLower(m[1]))
	for _, c := range screen.Observations {
		if c.Checked == nil || c.Type != "pressed" || !slices.Contains([]string{"Показать фильтры столбцов", "Скрыть фильтры столбцов", "Show column filters", "Hide column filters"}, c.Label) {
			continue
		}
		if _, ok := screen.observed(c.Control); !ok {
			continue
		}
		if *c.Checked != want {
			return AssistantReply{Control: c.Control, Value: strconv.FormatBool(want), Text: c.Label}, true, nil
		}
		persisted, err := waitForClientFilterPreference(ctx, actor, want)
		if err != nil {
			return AssistantReply{}, true, err
		}
		if !persisted {
			return AssistantReply{Text: assistantText(lang, "Видимость в таблице изменилась. Сервер ещё не подтвердил сохранение.", "The table visibility changed. The server has not yet confirmed persistence.")}, true, nil
		}
		text := assistantText(lang, "Фильтры столбцов скрыты в ваших настройках таблицы клиентов.", "Column filters are hidden in your saved client table preferences.")
		if want {
			text = assistantText(lang, "Фильтры столбцов показаны в ваших настройках таблицы клиентов.", "Column filters are visible in your saved client table preferences.")
		}
		return AssistantReply{Text: text}, true, nil
	}
	return AssistantReply{Text: assistantText(lang, "Переключатель фильтров столбцов не виден в таблице клиентов.", "The column filter control is not visible in the client table.")}, true, nil
}

// ClientsPage debounces its native preference save for 400 ms. Verify the database
// before reporting success, accounting for the round trip of that native save.
func waitForClientFilterPreference(ctx context.Context, actor int, want bool) (bool, error) {
	deadline := time.NewTimer(1500 * time.Millisecond)
	defer deadline.Stop()
	tick := time.NewTicker(150 * time.Millisecond)
	defer tick.Stop()
	for {
		raw, err := (&SettingService{}).GetUIPreferenceForUser(actor, "clientsTablePrefs")
		if err != nil {
			return false, err
		}
		var prefs struct {
			Version int  `json:"v"`
			Visible bool `json:"filtersVisible"`
		}
		if raw != "" {
			if err := json.Unmarshal([]byte(raw), &prefs); err != nil {
				return false, err
			}
		}
		if (prefs.Version == 2 && prefs.Visible) == want {
			return true, nil
		}
		select {
		case <-ctx.Done():
			return false, ctx.Err()
		case <-deadline.C:
			return false, nil
		case <-tick.C:
		}
	}
}
