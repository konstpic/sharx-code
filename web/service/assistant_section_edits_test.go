package service

import (
	"context"
	"testing"

	"github.com/konstpic/sharx-code/v2/database"
	"github.com/konstpic/sharx-code/v2/database/model"
)

func TestAssistantCreatesOnlyAnUnassignedRole(t *testing.T) {
	env := setupRBAC(t)
	ctx := context.Background()
	id, name, err := createAssistantAccessObject(ctx, env.admin.Principal.UserId, AssistantStep{Tool: "create_empty_role", Name: "Shift draft"})
	if err != nil || name != "Shift draft" {
		t.Fatal(id, name, err)
	}
	roles, err := env.svc.ListRoles(env.admin.Principal)
	if err != nil {
		t.Fatal(err)
	}
	found := false
	for _, role := range roles {
		if role.Id == id {
			found = true
			if role.UserCount != 0 || len(role.Permissions) != 0 || role.IsSystem {
				t.Fatal("unexpected grants")
			}
		}
	}
	if !found {
		t.Fatal("new role missing from native catalogue")
	}
	if _, _, err = createAssistantAccessObject(ctx, 0, AssistantStep{Tool: "create_empty_role", Name: "Denied"}); err == nil {
		t.Fatal("missing actor")
	}
	limited := env.user("role_operator", env.role("roles:create").Id)
	if _, _, err = createAssistantAccessObject(ctx, limited.Id, AssistantStep{Tool: "create_empty_role", Name: "No delegated access"}); err == nil {
		t.Fatal("accepted a non-super administrator")
	}
	step := AssistantStep{Tool: "create_empty_role", Name: "Shift draft"}
	if assistantPlanIntent("Create an administrator role", []AssistantStep{step}, assistantInventory{}) == nil {
		t.Fatal("dropped requested grants")
	}
}

func TestAssistantCreatesExplicitlyNamedEmptyOrg(t *testing.T) {
	env := setupRBAC(t)
	step := AssistantStep{Tool: "create_empty_org", Name: "Test operations"}
	if assistantPlanIntent("Create an empty organization Test operations", []AssistantStep{step}, assistantInventory{}) != nil {
		t.Fatal("explicitly named empty organization rejected")
	}
	if assistantPlanIntent("Create an organization for Sales", []AssistantStep{step}, assistantInventory{}) == nil {
		t.Fatal("accepted a different name and purpose")
	}
	for _, goal := range []string{"Don't create an empty organization Test operations", "Create an empty organization Test operations-west"} {
		if assistantPlanIntent(goal, []AssistantStep{step}, assistantInventory{}) == nil {
			t.Fatal("accepted negated or partial name", goal)
		}
	}
	id, name, err := createAssistantAccessObject(context.Background(), env.admin.Principal.UserId, step)
	if err != nil || id < 1 || name != step.Name {
		t.Fatal(id, name, err)
	}
}

func TestAssistantGroupDescriptionConcurrency(t *testing.T) {
	env := setupRBAC(t)
	owner := env.admin.Principal.UserId
	g := model.ClientGroup{Name: "Fixture", Description: "Before"}
	if err := (&ClientGroupService{}).AddGroup(owner, &g); err != nil {
		t.Fatal(err)
	}
	steps := []AssistantStep{{Tool: "set_group_description", GroupID: g.Id, Value: "First"}}
	if err := validateAssistantPlan(owner, assistantInventory{}, steps); err != nil {
		t.Fatal(err)
	}
	step := steps[0]
	if step.groupDescriptionBefore != "Before" {
		t.Fatal("missing current description")
	}
	if _, _, err := applyAssistantGroupDescription(context.Background(), owner+1, step); err == nil {
		t.Fatal("accepted another owner's row")
	}
	if _, value, err := applyAssistantGroupDescription(context.Background(), owner, step); err != nil || value != "First" {
		t.Fatal(value, err)
	}
	step.Value = "Second"
	if _, _, err := applyAssistantGroupDescription(context.Background(), owner, step); err == nil {
		t.Fatal("accepted stale plan")
	}
}

func TestAssistantAccessReadbackDetectsLaterAssignments(t *testing.T) {
	env := setupRBAC(t)
	ctx := context.Background()
	for _, tool := range []string{"create_empty_org", "create_empty_role"} {
		id, name, err := createAssistantAccessObject(ctx, env.admin.Principal.UserId, AssistantStep{Tool: tool, Name: "Readback race"})
		if err != nil {
			t.Fatal(err)
		}
		user := model.User{Username: tool}
		if tool == "create_empty_org" {
			user.OrgId = &id
		} else {
			user.RoleId = &id
		}
		if err := database.GetDB().Create(&user).Error; err != nil {
			t.Fatal(err)
		}
		if _, _, err := verifyAssistantEmptyAccessObject(ctx, tool, id, name); err == nil {
			t.Fatal("reported empty after assignment", tool)
		}
	}
}
