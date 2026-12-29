package service

import (
	"context"
	"slices"
	"strings"
	"time"

	"github.com/konstpic/sharx-code/v2/database"
)

const (
	newYearPanelEvent    = "2027.panel"
	newYearTelegramEvent = "2027.telegram"
)

// A successful INSERT is the sole authority to show or send a notification.
// Commit before delivery: a timeout or crash cannot tell us whether it arrived.
func claimNotification(ctx context.Context, event string, recipient int64) (bool, error) {
	result := database.GetDB().WithContext(ctx).Exec(
		"INSERT INTO panel_notification_receipts (event, recipient) VALUES (?, ?) ON CONFLICT (event, recipient) DO NOTHING", event, recipient)
	return result.Error == nil && result.RowsAffected == 1, result.Error
}

func newYearPanelWindow(now time.Time) (bool, error) {
	// Fast rejection outside the possible UTC dates in all panel time zones.
	if now.Before(time.Date(2026, 12, 31, 0, 0, 0, 0, time.UTC)) || !now.Before(time.Date(2027, 1, 9, 0, 0, 0, 0, time.UTC)) {
		return false, nil
	}
	loc, err := (&SettingService{}).GetTimeLocation()
	if err != nil {
		return false, err
	}
	y, m, d := now.In(loc).Date()
	return y == 2027 && m == time.January && d <= 7, nil
}

// NewYear2027Available is only a hint for the signed-in UI. Reading /me never consumes it.
func NewYear2027Available(ctx context.Context, userID int, now time.Time) bool {
	if userID <= 0 {
		return false
	}
	if ok, err := newYearPanelWindow(now); err != nil || !ok {
		return false
	}
	var unseen bool
	err := database.GetDB().WithContext(ctx).Raw("SELECT NOT EXISTS(SELECT 1 FROM panel_notification_receipts WHERE event=? AND recipient=?)", newYearPanelEvent, userID).Scan(&unseen).Error
	return err == nil && unseen
}

// ClaimNewYear2027 atomically chooses one session across all tabs and panel instances.
func ClaimNewYear2027(ctx context.Context, userID int, now time.Time) (bool, error) {
	if userID <= 0 {
		return false, nil
	}
	if ok, err := newYearPanelWindow(now); err != nil || !ok {
		return false, err
	}
	return claimNotification(ctx, newYearPanelEvent, int64(userID))
}

func newYear2027Message(lang string) string {
	switch strings.ToLower(strings.TrimSpace(lang)) {
	case "ru", "ru-ru", "ru_ru":
		return newYear2027RU
	default:
		return newYear2027EN
	}
}

func newYear2027Admins() []int64 {
	tgBotMutex.Lock()
	defer tgBotMutex.Unlock()
	if !isRunning {
		return nil
	}
	return slices.Clone(adminIds)
}

// Run with the bot's lifetime, including startup during January 1. Recheck
// panel time when the timer fires so an updated time zone takes effect too.
func (t *Tgbot) runNewYear2027(ctx context.Context, clock func() time.Time, send func(context.Context, int64, string)) error {
	for ctx.Err() == nil {
		now := clock()
		if !now.Before(time.Date(2027, 1, 3, 0, 0, 0, 0, time.UTC)) {
			return nil
		}
		loc, err := t.settingService.GetTimeLocation()
		if err != nil {
			return err
		}
		midnight := time.Date(2027, 1, 1, 0, 0, 0, 0, loc)
		if now.Before(midnight) {
			delay := midnight.Sub(now)
			// Only poll for time zone changes around the turn of the year.
			if earliest := time.Date(2026, 12, 31, 10, 0, 0, 0, time.UTC); now.Before(earliest) {
				delay = min(delay, earliest.Sub(now))
			} else {
				delay = min(delay, time.Minute)
			}
			timer := time.NewTimer(delay)
			select {
			case <-ctx.Done():
				timer.Stop()
				return nil
			case <-timer.C:
				continue
			}
		}
		end := midnight.AddDate(0, 0, 1)
		if !now.Before(end) {
			return nil
		}
		enabled, err := t.settingService.GetTgbotEnabled()
		if err != nil || !enabled {
			return err
		}
		lang, err := t.settingService.GetTgLang()
		if err != nil {
			return err
		}
		text := newYear2027Message(lang)
		seen := make(map[int64]bool)
		for _, id := range newYear2027Admins() {
			if id == 0 || seen[id] {
				continue
			}
			seen[id] = true
			if ctx.Err() != nil || !clock().Before(end) {
				return nil
			}
			claimed, err := claimNotification(ctx, newYearTelegramEvent, id)
			if err != nil {
				return err
			}
			if claimed && ctx.Err() == nil && clock().Before(end) {
				// Telego's FastHTTP caller uses the context deadline for I/O.
				sendCtx, cancel := context.WithTimeout(ctx, 5*time.Second)
				send(sendCtx, id, text)
				cancel()
			}
		}
		return nil
	}
	return nil
}
