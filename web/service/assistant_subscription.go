package service

import (
	"context"
	"errors"
	"regexp"
	"strconv"
	"strings"

	"github.com/konstpic/sharx-code/v2/database"
	"github.com/konstpic/sharx-code/v2/database/model"
)

var directSubscription = regexp.MustCompile(`(?i)^\s*(?:(?:дай|выдай|отдай|покажи|пришли|give|show)(?:\s+(?:мне|me))?\s+)?(?:ссылк[ау]\s+(?:на\s+)?подписк[уи]|(?:the\s+)?subscription\s+(?:link|url))(?:\s+(?:(?:для|for)\s+)?(?:(?:клиент[ау]?|client)\s+)?([«„“"']?[\pL\pN#№_.@-][\pL\pN _.@#-]{0,80}?[»”"']?))?\s*[.?!]?\s*$`)

func directAssistantSubscription(ctx context.Context, owner int, task assistantConversation, lang string) (AssistantReply, bool, error) {
	m := directSubscription.FindStringSubmatch(task.goal)
	if m == nil {
		return AssistantReply{}, false, nil
	}
	name := strings.Trim(m[1], " «»„“”\"'")
	if answer := task.answer("target"); answer != "" {
		name = strings.TrimSpace(answer)
	}
	ask := func() AssistantReply {
		return askAssistant("target", assistantText(lang, "Для какого клиента нужна ссылка? Укажите точное имя или #ID.", "Which client needs the link? Enter the exact name or #ID."))
	}
	if name == "" {
		return ask(), true, nil
	}
	q := database.GetDB().WithContext(ctx).Model(&model.ClientEntity{}).Where("user_id = ?", owner)
	if id, err := strconv.Atoi(strings.TrimLeft(name, "#№")); err == nil && (strings.HasPrefix(name, "#") || strings.HasPrefix(name, "№")) {
		q = q.Where("id = ?", id)
	} else {
		q = q.Where("(lower(name) = lower(?) OR lower(comment) = lower(?))", name, name)
	}
	var ids []int
	if err := q.Limit(2).Pluck("id", &ids).Error; err != nil {
		return AssistantReply{}, true, err
	}
	if len(ids) != 1 {
		return ask(), true, nil
	}
	_, _, err := assistantExecute(ctx, owner, AssistantStep{Tool: "show_subscription", ClientID: ids[0]})
	if err != nil {
		if errors.Is(err, errAssistantSubDisabled) {
			return AssistantReply{Text: assistantText(lang, "Сервер подписок выключен в настройках панели.", "The subscription server is disabled in panel settings.")}, true, nil
		}
		return AssistantReply{}, true, err
	}
	return AssistantReply{Text: assistantText(lang, "Ссылка подписки клиента", "Subscription for client") + " #" + strconv.Itoa(ids[0]), SubscriptionClientID: ids[0]}, true, nil
}

var errAssistantSubDisabled = errors.New("Subscription server is disabled")
