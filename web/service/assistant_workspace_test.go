package service

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/konstpic/sharx-code/v2/database/model"
	"github.com/konstpic/sharx-code/v2/database/testdb"
)

func TestAssistantRespectsStandaloneAndModeImpact(t *testing.T) {
	db := testdb.New(t)
	ctx := context.Background()
	owner := 1
	n := model.Node{Name: "hidden when standalone", Enable: true}
	if err := db.Create(&n).Error; err != nil {
		t.Fatal(err)
	}
	if err := db.Create(&model.Inbound{UserId: owner, Enable: true, Remark: "local", Port: 44188, Protocol: model.VLESS}).Error; err != nil {
		t.Fatal(err)
	}
	snap, err := assistantSnapshot(ctx, owner)
	if err != nil {
		t.Fatal(err)
	}
	if _, present := snap.Counts["nodes"]; present {
		t.Fatal("hidden worker count visible")
	}
	if len(snap.Rows["nodes"]) != 0 {
		t.Fatal("hidden worker names visible")
	}
	if _, err := assistantReadPanel(ctx, owner, assistantRead{Resource: "nodes", ID: n.Id, Live: true}); !errors.Is(err, errAssistantNodeMode) {
		t.Fatalf("unguarded node read: %v", err)
	}
	report, err := assistantModeImpact(ctx, owner, "en")
	if err != nil || !strings.Contains(report, "Of 1 enabled inbounds, 1 have no assigned node") {
		t.Fatal(report, err)
	}
	if _, _, err := applyAssistantSetting(ctx, AssistantStep{Setting: "multiNodeMode", Before: "false", Value: "true"}); err != nil {
		t.Fatal(err)
	}
	snap, err = assistantSnapshot(ctx, owner)
	if err != nil || !snap.Multi || len(snap.Rows["nodes"]) != 1 || snap.Rows["nodes"][0].ID != n.Id {
		t.Fatal("enabled mode did not reveal saved node", err)
	}
}

func TestAssistantSettingChangesOnlyReviewedField(t *testing.T) {
	db := testdb.New(t)
	ctx := context.Background()
	values, err := settingValues(ctx)
	if err != nil {
		t.Fatal(err)
	}
	for key, v := range values {
		if !panelSettings[key].valid(v) {
			t.Fatalf("invalid stored/default value for %s: %q", key, v)
		}
	}
	for _, s := range []AssistantStep{{Setting: "secret", Value: "false"}, {Setting: "pageSize", Value: "-1"}, {Setting: "multiNodeMode", Value: "0"}} {
		if _, _, err := applyAssistantSetting(ctx, s); err == nil {
			t.Fatal("invalid setting accepted", s.Setting)
		}
	}
	svc := SettingService{}
	if err := svc.setString("pageSize", "20"); err != nil {
		t.Fatal(err)
	}
	if err := svc.setString("secret", "test-only-secret"); err != nil {
		t.Fatal(err)
	}
	step := AssistantStep{Setting: "pageSize", Before: "20", Value: "30"}
	if err := svc.setString("pageSize", "25"); err != nil {
		t.Fatal(err)
	}
	if _, _, err := applyAssistantSetting(ctx, step); err == nil {
		t.Fatal("outdated proposal changed value")
	}
	step.Before = "25"
	for i := 0; i < 2; i++ {
		if _, _, err := applyAssistantSetting(ctx, step); err != nil {
			t.Fatal(err)
		}
	}
	var secret model.Setting
	if err := db.Where("key = ?", "secret").First(&secret).Error; err != nil || secret.Value != "test-only-secret" {
		t.Fatal("unrelated field changed", err)
	}
	values, err = settingValues(ctx)
	if err != nil || values["pageSize"] != "30" {
		t.Fatal("setting did not persist", err)
	}
	if _, ok := values["secret"]; ok {
		t.Fatal("secret in model context")
	}
}

func TestAssistantNetworkMap(t *testing.T) {
	s := AssistantScreen{Page: "network-map"}
	if !s.valid() {
		t.Fatal("network map missing from panel pages")
	}
	for lang, title := range map[string]string{"ru": "Карта сети", "en": "Network Map"} {
		txt, err := assistantManual(lang, s.Page, title)
		if err != nil || !strings.Contains(txt, title) {
			t.Fatal(txt, err)
		}
	}
}

func TestAssistantManualAndAllowedScreens(t *testing.T) {
	txt, err := assistantManual("ru", "settings/general", "Режим Multi-Node")
	if err != nil || !strings.Contains(txt, "Multi-Node") {
		t.Fatal(txt, err)
	}
	for _, screen := range []AssistantScreen{{Page: "https://other.invalid"}, {Pages: []string{"../../"}}, {Controls: []string{"a\nb"}}} {
		if screen.valid() {
			t.Fatal("invalid screen accepted")
		}
	}
}

func TestAssistantReadsRelatedSettingsWithoutDisclosingOtherValues(t *testing.T) {
	values := map[string]string{"subEnable": "true", "subJsonEnable": "false", "secret": "hidden", "pageSize": "unvalidated"}
	got, err := assistantSettingsReport("ru", []string{"subEnable", "subJsonEnable", "subEnable"}, values)
	if err != nil || got.Page != "settings/subscription" || strings.Count(got.Text, "\n") != 1 || !strings.Contains(got.Text, "JSON-подписка · выключено") {
		t.Fatal(got, err)
	}
	got, err = assistantSettingsReport("ru", []string{"subEnable", "pageSize"}, values)
	if err != nil || got.Page != "" || strings.Contains(got.Text, "unvalidated") {
		t.Fatal(got, err)
	}
	if _, err := assistantSettingsReport("ru", []string{"secret"}, values); err == nil {
		t.Fatal("sensitive key exposed")
	}
}

func TestAssistantRecognizesVisibleFormAndStopsAtOperatorHandoff(t *testing.T) {
	const goal = "Открой форму добавления группы, чтобы я мог ввести название"
	screen := AssistantScreen{Page: "groups", Controls: []string{"button · Назад", "open-create · Добавить группу"}}
	if !assistantOpenForm.MatchString(goal) || requestedFormOpener(goal, screen, map[int]bool{2: true}) != 2 {
		t.Fatal("available editor was missed")
	}
	screen.Controls = append(screen.Controls, "open-create · Другой объект")
	if requestedFormOpener(goal, screen, map[int]bool{2: true, 3: true}) != 0 {
		t.Fatal("guessed ambiguous editor")
	}
	msg := "Continue the original request from the current screen. Never repeat a previous form action.\nOriginal request: " + goal + "\nBrowser steps: Добавить группу"
	if !reachedAssistantForm(msg, "Добавить группу") || reachedAssistantForm(msg, "") || reachedAssistantForm(msg, "Другой объект") {
		t.Fatal("failed to verify the native dialog")
	}
	if reachedAssistantForm(strings.Replace(msg, goal, "Открой форму добавления группы и заполни название", 1), "Добавить группу") {
		t.Fatal("stopped while requested form changes remained")
	}
}

func TestAssistantReadsObservedControlsAndExcludesSensitiveValues(t *testing.T) {
	off, zero, private := false, "0", "private-test-value"
	screen := AssistantScreen{Page: "settings/general", Controls: []string{"toggle · Включено", "field · Количество", "manual · Пароль"}, Observations: []assistantControlState{{Control: 1, Checked: &off}, {Control: 2, Value: &zero}, {Control: 3, Value: &private}}}
	shown := map[int]bool{1: true, 2: true, 3: true}
	reply, ok := screen.readControls("ru", []int{1, 2, 3}, shown)
	if !ok || !screen.valid() || !strings.Contains(reply.Text, "выключено") || !strings.Contains(reply.Text, "Количество · 0") || strings.Contains(reply.Text, private) {
		t.Fatal(reply)
	}
	for _, item := range assistantContextItems(assistantInventory{}, screen, "Пароль") {
		if strings.Contains(item.text, private) {
			t.Fatal("sensitive value reached model context")
		}
	}
	if _, ok := screen.readControls("ru", []int{7}, shown); ok {
		t.Fatal("unseen control accepted")
	}
	screen.Observations[1].Control = 93
	if screen.valid() {
		t.Fatal("invalid observation accepted")
	}
}
