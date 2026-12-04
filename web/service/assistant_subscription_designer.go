package service

import (
	"context"
	"errors"
	"fmt"
	"regexp"
	"slices"
	"strconv"
	"strings"

	"github.com/konstpic/sharx-code/v2/database"
)

// The first-party page resolves its active config in this order (FirstConfigUUID).
// Project only counts and QR visibility; custom HTML, URLs and headers stay private.
const activeSubpageSQL = "SELECT uuid FROM subscription_page_configs ORDER BY (uuid = ?) DESC, view_position, uuid LIMIT 1"
const subpageQRSQL = "COALESCE(config_json->'showQrCodes' <> 'false'::jsonb, true)"

type assistantSubpageState struct {
	UUID            string
	QR              bool
	Blocks          int
	Locales         int
	DesignerEnabled bool
}

func readAssistantSubpage(ctx context.Context) (assistantSubpageState, error) {
	var s assistantSubpageState
	q := database.GetDB().WithContext(ctx).Raw("SELECT uuid, "+subpageQRSQL+" AS qr, CASE WHEN jsonb_typeof(config_json->'blocks')='array' THEN jsonb_array_length(config_json->'blocks') ELSE 0 END AS blocks, CASE WHEN jsonb_typeof(config_json->'locales')='array' THEN jsonb_array_length(config_json->'locales') ELSE 0 END AS locales, COALESCE(config_json#>'{layout,enabled}' = 'true'::jsonb,false) AS designer_enabled FROM subscription_page_configs WHERE uuid=("+activeSubpageSQL+")", defaultSubpageConfigUUID).Scan(&s)
	if q.Error != nil {
		return s, q.Error
	}
	if q.RowsAffected != 1 {
		return s, errors.New("No active subscription page configuration")
	}
	return s, nil
}

var subscriptionDesignQuestion = regexp.MustCompile(`(?i)^\s*(?:какие (?:доступны |есть )?форматы (?:выдачи )?подпис(?:ки|ок)(?: доступны| сейчас)?|как (?:оформлена|настроена) страница подписки|покажи (?:оформление|настройки оформления) страницы подписки|(?:show|list) (?:the )?subscription (?:page design|delivery formats)|what subscription formats are available)[?!. ]*$`)

func assistantSubscriptionDesignReport(ctx context.Context, lang string) (AssistantReply, error) {
	s, err := readAssistantSubpage(ctx)
	if err != nil {
		return AssistantReply{}, err
	}
	ss := SettingService{}
	on, err := ss.GetSubEnable()
	if err != nil {
		return AssistantReply{}, err
	}
	js, err := ss.GetSubJsonEnable()
	if err != nil {
		return AssistantReply{}, err
	}
	text := fmt.Sprintf(assistantText(lang, "Сервер подписок включён в настройках · %s\nОбычная подписка · список ссылок Base64 или YAML для Clash/Mihomo. Параметр format принимает base64, clash, clash-meta и mihomo. Правила доступа приложений действуют для обоих вариантов.\nОтдельная выдача Xray JSON включена в настройках · %s\nАктивная конфигурация страницы · %d блоков, %d языков, QR-коды в инструкции · %s\nФлаг публикации макета конструктора · %s", "Subscription server enabled in settings · %s\nStandard feed · Base64 share links or Clash/Mihomo YAML. The format parameter accepts base64, clash, clash-meta and mihomo. Application access rules apply to both.\nDedicated Xray JSON feed enabled in settings · %s\nActive page configuration · %d blocks, %d locales, QR codes in the installation guide · %s\nDesigner layout publish flag · %s"), loggingYes(lang, on), loggingYes(lang, js), s.Blocks, s.Locales, loggingYes(lang, s.QR), loggingYes(lang, s.DesignerEnabled))
	return AssistantReply{Page: "settings/subscription", Text: text}, nil
}

func prepareSubpageQR(s *AssistantStep) error {
	if s.Value != "true" && s.Value != "false" {
		return errors.New("Choose true or false for subscription QR codes")
	}
	state, err := readAssistantSubpage(context.Background())
	if err != nil {
		return err
	}
	s.subscriptionConfig = state.UUID
	s.Before = strconv.FormatBool(state.QR)
	return nil
}

func applySubpageQR(ctx context.Context, s AssistantStep) (int, string, error) {
	if s.subscriptionConfig == "" || (s.Value != "true" && s.Value != "false") || (s.Before != "true" && s.Before != "false") {
		return 0, "", errors.New("Invalid subscription page change")
	}
	var actual bool
	q := database.GetDB().WithContext(ctx).Raw("UPDATE subscription_page_configs SET config_json=jsonb_set(config_json,'{showQrCodes}',to_jsonb(?::boolean),true), updated_at=extract(epoch from now())::bigint WHERE uuid=? AND uuid=("+activeSubpageSQL+") AND "+subpageQRSQL+"=?::boolean RETURNING "+subpageQRSQL, s.Value, s.subscriptionConfig, defaultSubpageConfigUUID, s.Before).Scan(&actual)
	if q.Error != nil {
		return 0, "", q.Error
	}
	if q.RowsAffected != 1 || strconv.FormatBool(actual) != s.Value {
		return 0, "", errors.New("Subscription page changed; review its current configuration")
	}
	return 0, strconv.FormatBool(actual), nil
}

// Literal text remains in the panel. Template interpolation is reserved for the native editor.
var subpageTextCommand = regexp.MustCompile(`(?i)^\s*(?:добавь(?:те)? (?:текстовый блок|текст)(?: в (?:макет|конструктор) страницы подписки| на страницу подписки)|add (?:a )?text(?: block)? to (?:the )?subscription page(?: layout)?)\s*[:·]?\s*(?:«([^«»{}<>\r\n]{1,240})»|"([^"{}<>\r\n]{1,240})")\s*[.!]?\s*$`)

func assistantSubscriptionText(goal string, screen AssistantScreen, lang string) (AssistantReply, bool) {
	const page = "settings/subscription"
	m := subpageTextCommand.FindStringSubmatch(goal)
	if m == nil || !slices.Contains(screen.Pages, page) {
		return AssistantReply{}, false
	}
	if screen.Page != page {
		return AssistantReply{Page: page, Inspect: true, Text: assistantPageName(lang, page)}, true
	}
	text := strings.TrimSpace(m[1] + m[2])
	if text == "" {
		return AssistantReply{}, false
	}
	return AssistantReply{SubscriptionText: text, Text: assistantText(lang, "Добавить текст в конец макета страницы подписки и сохранить: ", "Append text to the subscription page layout and save: ") + text}, true
}
