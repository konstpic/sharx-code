package service

import (
	"bytes"
	"context"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/konstpic/sharx-code/v2/database/testdb"
)

func TestNewYearPanelWindowAndAtomicClaim(t *testing.T) {
	db := testdb.New(t)
	ctx := t.Context()
	s := &SettingService{}
	if err := s.setString("timeLocation", "Europe/Moscow"); err != nil {
		t.Fatal(err)
	}
	start := time.Date(2026, 12, 31, 21, 0, 0, 0, time.UTC)
	end := start.AddDate(0, 0, 7)
	for _, at := range []time.Time{start.Add(-time.Nanosecond), end, end.AddDate(1, 0, 0)} {
		if NewYear2027Available(ctx, 1, at) {
			t.Fatalf("outside window %s", at)
		}
		if ok, err := ClaimNewYear2027(ctx, 1, at); err != nil || ok {
			t.Fatalf("outside window %s: %v", at, err)
		}
	}
	if ok, err := ClaimNewYear2027(ctx, 0, start); err != nil || ok {
		t.Fatal("no session", err)
	}
	for range 2 {
		if !NewYear2027Available(ctx, 1, start) {
			t.Fatal("read consumed a notification")
		}
	}
	before, err := s.latestSettingsRevision()
	if err != nil {
		t.Fatal(err)
	}
	var winners atomic.Int32
	var wg sync.WaitGroup
	for range 12 {
		wg.Go(func() {
			ok, err := ClaimNewYear2027(ctx, 1, start)
			if err != nil {
				t.Error(err)
			}
			if ok {
				winners.Add(1)
			}
		})
	}
	wg.Wait()
	if winners.Load() != 1 || NewYear2027Available(ctx, 1, start) {
		t.Fatal("expected one winner", winners.Load())
	}
	if ok, err := ClaimNewYear2027(ctx, 2, end.Add(-time.Nanosecond)); err != nil || !ok {
		t.Fatal("second user's last day", err)
	}
	if got, err := s.latestSettingsRevision(); err != nil || got != before {
		t.Fatal("claim created a settings revision", err)
	}
	var count int64
	if err := db.Table("settings").Where("key ILIKE '%2027%'").Count(&count).Error; err != nil || count != 0 {
		t.Fatal("receipt leaked into settings", err)
	}
	dump, err := (&ServerService{}).exportDbViaGORM()
	if err != nil || !bytes.Contains(dump, []byte("INSERT INTO panel_notification_receipts")) || !bytes.Contains(dump, []byte("PRIMARY KEY (event, recipient)")) {
		t.Fatal("database backup missing receipt data or unique key", err)
	}
	if err := s.ResetSettings(); err != nil {
		t.Fatal(err)
	}
	if ok, err := ClaimNewYear2027(ctx, 1, start.Add(36*time.Hour)); err != nil || ok {
		t.Fatal("reset replayed a greeting", err)
	}
}

func TestNewYearTelegramSingleAttempt(t *testing.T) {
	testdb.New(t)
	s := &SettingService{}
	if err := s.setString("timeLocation", "America/New_York"); err != nil {
		t.Fatal(err)
	}
	if err := s.setString("tgLang", "ru-RU"); err != nil {
		t.Fatal(err)
	}
	start := time.Date(2027, 1, 1, 5, 0, 0, 0, time.UTC)
	tgBotMutex.Lock()
	oldRunning, oldAdmins := isRunning, adminIds
	tgBotMutex.Unlock()
	state := func(running bool, ids []int64) {
		tgBotMutex.Lock()
		defer tgBotMutex.Unlock()
		isRunning, adminIds = running, ids
	}
	t.Cleanup(func() { state(oldRunning, oldAdmins) })
	byID := map[int64][]string{}
	var mu sync.Mutex
	// The callback deliberately provides no delivery result. It never uses the Telegram API.
	fake := func(sendCtx context.Context, id int64, text string) {
		if until, ok := sendCtx.Deadline(); !ok || time.Until(until) > 5*time.Second {
			t.Error("unbounded bot send")
		}
		mu.Lock()
		defer mu.Unlock()
		byID[id] = append(byID[id], text)
	}
	run := func(at time.Time) {
		if err := (&Tgbot{}).runNewYear2027(t.Context(), func() time.Time { return at }, fake); err != nil {
			t.Error(err)
		}
	}
	ids := []int64{0, 41, 41, -52}
	state(true, ids)
	run(start)
	if err := s.SetTgbotEnabled(true); err != nil {
		t.Fatal(err)
	}
	state(false, ids)
	run(start)
	state(true, ids)
	run(start.Add(24 * time.Hour))
	run(start.AddDate(1, 0, 0))
	if len(byID) != 0 {
		t.Fatal("sent outside window or without an enabled running bot")
	}
	var wg sync.WaitGroup
	for range 6 {
		wg.Go(func() { run(start.Add(10 * time.Hour)) })
	}
	wg.Wait()
	run(start.Add(23 * time.Hour))
	if len(byID) != 2 || len(byID[41]) != 1 || len(byID[-52]) != 1 || byID[41][0] != newYear2027RU {
		t.Fatal("duplicate, missing or incorrectly localized notification")
	}
	if ok, err := ClaimNewYear2027(t.Context(), 41, start); err != nil || !ok {
		t.Fatal("bot delivery consumed a browser greeting", err)
	}
	if err := s.setString("tgLang", "en-US"); err != nil {
		t.Fatal(err)
	}
	state(true, []int64{41, 77})
	run(start.Add(23 * time.Hour))
	if len(byID[41]) != 1 || len(byID[77]) != 1 || byID[77][0] != newYear2027EN {
		t.Fatal("new current chat or language was ignored")
	}
	// Simulate a live bot crossing midnight without a real-time wait.
	state(true, []int64{88})
	at := start.Add(-time.Nanosecond)
	clock := func() time.Time { previous := at; at = start; return previous }
	if err := (&Tgbot{}).runNewYear2027(t.Context(), clock, fake); err != nil || len(byID[88]) != 1 {
		t.Fatal("midnight notification missing", err)
	}
	state(true, []int64{91, 92})
	shuttingDown, stopBot := context.WithCancel(t.Context())
	defer stopBot()
	interrupted := func(sendCtx context.Context, id int64, _ string) {
		if id != 91 {
			t.Error("continued sending after stop")
		}
		stopBot()
		if sendCtx.Err() != context.Canceled {
			t.Error("delivery does not follow bot cancellation")
		}
	}
	if err := (&Tgbot{}).runNewYear2027(shuttingDown, clock, interrupted); err != nil {
		t.Fatal(err)
	}
	run(start.Add(time.Hour))
	if len(byID[91]) != 0 || len(byID[92]) != 1 {
		t.Fatal("uncertain delivery retried or remaining recipient lost")
	}
	ctx, cancel := context.WithCancel(t.Context())
	early := func() time.Time { cancel(); return start.Add(-time.Hour) }
	if err := (&Tgbot{}).runNewYear2027(ctx, early, fake); err != nil || len(byID[88]) != 1 {
		t.Fatal("cancelled bot", err)
	}
}

func TestNewYearTelegramRenderedSize(t *testing.T) {
	for lang, header := range map[string]string{"ru": "С Новым 2027 годом!", "en-US": "Happy New Year 2027!"} {
		html := renderAnimatedEmojiHTML(newYear2027Message(lang))
		if len(html) > 2000 || !strings.Contains(html, "konstpic, ") || !strings.Contains(html, "<b>"+header+"</b>") || !strings.Contains(html, ">🌐</tg-emoji>") {
			t.Fatalf("invalid %s greeting, %d bytes", lang, len(html))
		}
	}
}
