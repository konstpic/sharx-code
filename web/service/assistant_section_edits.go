package service

import (
	"context"
	"errors"
	"regexp"
	"strings"

	"github.com/konstpic/sharx-code/v2/database"
	"github.com/konstpic/sharx-code/v2/database/model"
	"github.com/konstpic/sharx-code/v2/web/rbac"
)

// Create an empty access object using the authenticated administrator.
func createAssistantAccessObject(ctx context.Context, actor int, step AssistantStep) (int, string, error) {
	if step.Tool != "create_empty_org" && step.Tool != "create_empty_role" {
		return 0, "", errors.New("Unknown access operation")
	}
	name := step.Name
	svc := RBACService{}
	principal, err := svc.GetPrincipal(actor)
	if err != nil {
		return 0, "", err
	}
	permission := rbac.RolesCreate
	if step.Tool == "create_empty_org" {
		permission = rbac.OrgsCreate
	}
	if principal == nil || !principal.Super || principal.OrgId != nil || !principal.Can(permission) {
		return 0, "", errors.New("An unscoped administrator is required for access administration")
	}
	if step.Tool == "create_empty_org" {
		org, err := svc.SaveOrg(Actor{Principal: principal}, 0, name, "")
		if err != nil {
			return 0, "", err
		}
		return verifyAssistantEmptyAccessObject(ctx, step.Tool, org.Id, org.Name)
	}
	role, err := svc.CreateRole(Actor{Principal: principal}, RoleInput{Name: name})
	if err != nil {
		return 0, "", err
	}
	return verifyAssistantEmptyAccessObject(ctx, step.Tool, role.Id, role.Name)
}

// Read the object and its assignments in one PostgreSQL statement. An administrator
// may have assigned a member or changed its grants since the native create returned.
func verifyAssistantEmptyAccessObject(ctx context.Context, tool string, id int, name string) (int, string, error) {
	db := database.GetDB().WithContext(ctx)
	members := db.Model(&model.User{}).Select("1").Where("deleted_at IS NULL")
	var count int64
	if tool == "create_empty_org" {
		groups := db.Model(&model.ClientGroup{}).Select("1").Where("org_id = ?", id)
		err := db.Model(&model.Organization{}).Where("id = ? AND name = ?", id, name).
			Where("NOT EXISTS (?) AND NOT EXISTS (?)", members.Where("org_id = ?", id), groups).Count(&count).Error
		if err != nil {
			return id, "", err
		}
	} else {
		// Native encoding uses null or [] for no grants. Reject malformed JSON too.
		err := db.Model(&model.Role{}).Where("id = ? AND name = ? AND NOT is_system AND permissions IN ?", id, name, []string{"null", "[]"}).
			Where("NOT EXISTS (?)", members.Where("role_id = ?", id)).Count(&count).Error
		if err != nil {
			return id, "", err
		}
	}
	if count != 1 {
		return id, "", errors.New("Could not verify the new empty access object and its assignments")
	}
	return id, name, nil
}

// Narrow write for inspector and group requests. Both the original value and the
// owner are checked by the UPDATE, so a concurrent edit cannot be overwritten.
func applyAssistantGroupDescription(ctx context.Context, owner int, s AssistantStep) (int, string, error) {
	db := database.GetDB().WithContext(ctx)
	res := db.Model(&model.ClientGroup{}).Where("id = ? AND user_id = ? AND COALESCE(description,'') = ?", s.GroupID, owner, s.groupDescriptionBefore).Update("description", s.Value)
	if res.Error != nil {
		return 0, "", res.Error
	}
	if res.RowsAffected != 1 {
		return 0, "", errors.New("Group description has changed; prepare a new plan")
	}
	group, err := (&ClientGroupService{}).GetGroup(s.GroupID, owner)
	if err != nil {
		return 0, "", err
	}
	if group.Description != s.Value {
		return 0, "", errors.New("Could not verify group description")
	}
	return group.Id, group.Description, nil
}

func previewAssistantGroupDescription(owner int, s *AssistantStep) error {
	if s.GroupID <= 0 || len(s.Value) > 100 || strings.TrimSpace(s.Value) != s.Value {
		return errors.New("Choose an existing group and a description of at most 100 bytes")
	}
	g, err := (&ClientGroupService{}).GetGroup(s.GroupID, owner)
	if err == nil {
		s.groupDescriptionBefore = g.Description
	}
	return err
}

// Require the operator to identify the intended role as empty before proposing
// this operation. Requests for grants or membership use the native role editor.
var assistantEmptyRoleRequest = regexp.MustCompile(`(?i)(?:пуст(?:ую|ая)\s+роль|роль[^.!?]{0,100}без (?:разрешений|прав)|empty\s+role|role[^.!?]{0,100}(?:without|no) permissions)`)

var assistantEmptyOrgRequest = regexp.MustCompile(`(?i)(?:пуст(?:ую|ая)\s+организаци|организаци[^.!?]{0,100}без (?:пользователей|участников)|empty\s+org(?:anization)?\b|org(?:anization)?[^.!?]{0,100}without (?:users|members))`)

var assistantNoAccessCreate = regexp.MustCompile(`(?i)(?:^|[^\pL])(?:не\s+(?:надо\s+|нужно\s+)?(?:созда|добав)|(?:do not|don['’]t|never)\s+(?:create|add)|without\s+creating)`)

func assistantNamesEmptyObject(message, name string, object *regexp.Regexp) bool {
	if name == "" || assistantNoAccessCreate.MatchString(message) || !object.MatchString(message) {
		return false
	}
	// A partial word is not an explicit object name ("Sales" vs "SalesOps").
	boundary := regexp.MustCompile(`(?i)(?:^|[^\pL\pN_-])` + regexp.QuoteMeta(name) + `(?:$|[^\pL\pN_-])`)
	return boundary.MatchString(message)
}
