package service

import (
	"context"
	"errors"
	"regexp"
	"slices"
	"strings"
)

// Keep the allowed values in sync with PANEL_THEME_IDS in panel/lib/panelTheme.ts.
const panelThemePresets = "web default midnight ember mandarin boreal xuiClassic starWars vision helloKitty barbie"

const assistantThemeInstructions = `For the admin panel's appearance use {"kind":"theme","value":"current|list|choose|light|dark|preset ID"}. Preset IDs: ` + panelThemePresets + `. For a change with no explicit choice use choose and let the operator pick. Light/dark request → light/dark. Named presets include Midnight (Полночь), Vision (Жидкое стекло), Boreal (Северное сияние), Ember (Угли), Mandarin (Мандарин). The subscription page has separate branding. Never use a theme tool for a subscription, a chat topic or a Telegram appearance setting.`

func isAssistantTheme(id string) bool {
	return slices.Contains(strings.Fields(panelThemePresets), id)
}

func savedPanelTheme(actor int) (string, error) {
	stored, err := (&SettingService{}).GetUIPreferenceForUser(actor, "panelTheme")
	if err != nil {
		return "", err
	}
	if !isAssistantTheme(stored) {
		stored = defaultValueMap["panelTheme"] // same displayed fallback as parsePanelTheme
	}
	return stored, nil
}

// A model may correctly identify appearance but return the inventory of themes
// for an imperative. An explicit request to change it should open that inventory
// as a picker. Selecting a preset still requires a separate operator action.
var themeChangeRequest = regexp.MustCompile(`(?i)(?:^|[\s,])(?:поменяй(?:те)?|смени(?:те)?|измени(?:те)?|переключи(?:те)?|верни(?:те)?|поставь(?:те)?|установи(?:те)?|change|switch|restore|set)\s+(?:(?:the|my|panel|текущую|мне)\s+)*(?:тем[уы]|оформление|theme|appearance)(?:$|[\s,.!?])`)
var themeChangeNegated = regexp.MustCompile(`(?i)(?:\bhow\b|(?:^|\s)(?:как|не)\s|do not|don't|don’t)`)

func assistantThemeReply(stored, lang, choice, request string) AssistantReply {
	switch choice {
	case "current", "list", "light", "dark", "choose":
	default:
		if !isAssistantTheme(choice) {
			choice = "choose"
		}
	}
	if at := themeChangeRequest.FindStringIndex(request); at != nil && !themeChangeNegated.MatchString(request) && !assistantReadOnly.MatchString(request) {
		if choice == "list" || choice == "current" {
			choice = "choose"
		}
		target := strings.TrimSpace(strings.ToLower(request[at[1]:]))
		target = strings.Trim(strings.TrimPrefix(strings.TrimPrefix(target, "на "), "to "), "«».,!? \"")
		// An exact requested preset overrides a guessed model selection. Partial
		// matches may instead name the old theme or several alternatives.
		for _, id := range strings.Fields(panelThemePresets) {
			if strings.EqualFold(target, id) || id == "web" && target == "sharx web" || id == "mandarin" && target == "мандарин" {
				choice = id
				break
			}
		}
	}
	text := assistantText(lang, "Текущая тема панели", "Current panel theme") + " · " + stored
	if choice == "list" {
		text += "\n" + strings.Join(strings.Fields(panelThemePresets), ", ")
	}
	return AssistantReply{Theme: choice, Text: text}
}

// The native theme gallery and the assistant share the panel-wide UI preference.
// Only an explicit choice in the rendered chat sends this independent write request.
func (a *Assistant) ApplyTheme(ctx context.Context, before, value string) (string, error) {
	if !isAssistantTheme(value) || !isAssistantTheme(before) {
		return "", errors.New("Choose an available panel theme")
	}
	ctx, done, err := a.begin(ctx, true)
	if err != nil {
		return "", err
	}
	defer done()
	// Older UI clients could save a retired preset. Match the displayed fallback,
	// then guard the write against the exact raw value found in that record.
	if before == defaultValueMap["panelTheme"] {
		stored, err := (&SettingService{}).GetUIPreference("panelTheme")
		if err != nil {
			return "", err
		}
		if !isAssistantTheme(stored) {
			before = stored
		}
	}
	return updateReviewedSetting(ctx, "panelTheme", before, value)
}
