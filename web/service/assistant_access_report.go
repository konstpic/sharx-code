package service

import (
	"context"
	"fmt"
	"github.com/konstpic/sharx-code/v2/database"
	"github.com/konstpic/sharx-code/v2/database/model"
	"github.com/konstpic/sharx-code/v2/web/rbac"
	"regexp"
	"strings"
)

// Reports use the administrator-only chat boundary. Never send account rows, identities,
// invitation links or access tokens to the model.
var accessOverview = regexp.MustCompile(`(?i)^(?:покажи обзор доступа|обзор пользователей и ролей|сколько (?:пользователей|ролей|организаций)(?: в панели)?|access overview|how many (?:panel users|roles|organizations))[?.! ]*$`)
var endpointRequirements = regexp.MustCompile(`(?i)^(?:какие права нужны для|какие разрешения нужны для|what permissions are required for|permissions for)\s+(GET|HEAD|POST|PUT|PATCH|DELETE)\s+(/panel/[a-zA-Z0-9_/:{}-]+)[?.! ]*$`)

func assistantAccessQuestion(ctx context.Context, q, lang string) (AssistantReply, bool, error) {
	q = strings.TrimSpace(q)
	if accessOverview.MatchString(q) {
		r, e := assistantAccessOverview(ctx, lang)
		return r, true, e
	}
	m := endpointRequirements.FindStringSubmatch(q)
	if m == nil {
		return AssistantReply{}, false, nil
	}
	method := strings.ToUpper(m[1])
	path := strings.TrimSuffix(m[2], "/")
	// The documentation uses {id}; Gin and the enforced permission table use :id.
	path = strings.ReplaceAll(strings.ReplaceAll(path, "{", ":"), "}", "")
	perms, ok := rbac.Lookup(method, path)
	out := AssistantReply{Page: "api-docs"}
	if !ok {
		out.Text = assistantText(lang, "В каталоге разрешений нет такого маршрута. Укажите метод и шаблон пути из справочника API.", "Route absent from the permission catalogue. Supply the method and path pattern from API Docs.")
		return out, true, nil
	}
	desc := strings.Join(perms, ", ")
	if len(perms) == 0 {
		desc = assistantText(lang, "Требуется вход в панель", "Signed-in panel user required")
	}
	out.Text = method + " " + path + "\n" + assistantText(lang, "Проверка прав маршрута", "Route permission check") + " · " + desc
	if strings.HasPrefix(path, "/panel/api/assistant/") {
		out.Text += "\n" + assistantText(lang, "Допустим только суперадминистратор вне организации.", "Also requires an unscoped super administrator.")
	}
	return out, true, nil
}

func assistantAccessOverview(ctx context.Context, lang string) (AssistantReply, error) {
	out := AssistantReply{Page: "access"}
	db := database.GetDB().WithContext(ctx)
	var users struct{ Total, Enabled, Restricted int64 }
	if err := db.Model(&model.User{}).Select("count(*) as total, count(*) filter (where enabled) as enabled, count(*) filter (where org_id is not null) as restricted").Where("deleted_at IS NULL").Scan(&users).Error; err != nil {
		return out, err
	}
	var roles, orgs int64
	if err := db.Model(&model.Role{}).Count(&roles).Error; err != nil {
		return out, err
	}
	if err := db.Model(&model.Organization{}).Count(&orgs).Error; err != nil {
		return out, err
	}
	out.Text = fmt.Sprintf(assistantText(lang, "Учётные записи панели · %d\nВключены · %d\nОграничены организацией · %d\nРоли · %d\nОрганизации · %d", "Panel accounts · %d\nEnabled · %d\nOrganization-scoped · %d\nRoles · %d\nOrganizations · %d"), users.Total, users.Enabled, users.Restricted, roles, orgs)
	return out, nil
}
