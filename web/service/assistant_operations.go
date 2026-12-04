package service

import (
	"context"
	"errors"
	"fmt"

	"github.com/konstpic/sharx-code/v2/database"
	"github.com/konstpic/sharx-code/v2/database/model"
)

func assistantNeedsWorkers(step AssistantStep) bool {
	switch step.Tool {
	case "rename_node", "set_mesh_interval", "register_worker", "set_pool_subscription", "create_pool", "apply_balancer", "check_balancer", "check_node", "assign_profile_node", "manage_node_core":
		return true
	case "verify_proxy", "measure_tunnel", "create_inbound":
		return step.NodeID != 0
	}
	return false
}

func assistantAssignGroup(ctx context.Context, owner int, step AssistantStep) (int, string, error) {
	groups := ClientGroupService{}
	if err := groups.AssignClientsToGroup(step.GroupID, []int{step.ClientID}, owner); err != nil {
		return 0, "", err
	}
	var client model.ClientEntity
	if err := database.GetDB().WithContext(ctx).Select("id", "group_id").Where("user_id = ?", owner).First(&client, step.ClientID).Error; err != nil {
		return step.ClientID, "", err
	}
	if client.GroupId == nil || *client.GroupId != step.GroupID {
		return step.ClientID, "", errors.New("Group membership could not be verified")
	}
	return step.ClientID, fmt.Sprintf("groupId = %d", *client.GroupId), nil
}

func assistantCloneProfile(owner int, step AssistantStep) (int, string, error) {
	svc := XrayCoreConfigProfileService{}
	src, err := svc.GetProfile(step.ProfileID)
	if err != nil {
		return 0, "", err
	}
	if src.UserId != owner {
		return 0, "", errors.New("Profile unavailable")
	}
	// Existing config may contain credentials. It stays inside the panel and is never part of a chat request or response.
	p, err := svc.AddProfile(&model.XrayCoreConfigProfile{UserId: owner, Name: step.Name, ConfigJson: src.ConfigJson, Description: src.Description})
	if err != nil {
		return 0, "", err
	}
	got, err := svc.GetProfile(p.Id)
	if err != nil {
		return p.Id, "", err
	}
	if got.UserId != owner || got.ConfigHash != src.ConfigHash {
		return p.Id, "", errors.New("Saved profile copy could not be verified")
	}
	return got.Id, got.Name, nil
}

func assistantAssignProfile(owner int, step AssistantStep) (int, string, error) {
	if err := assistantExists(owner, "profiles", step.ProfileID); err != nil {
		return 0, "", err
	}
	node, err := (&NodeService{}).GetNode(step.NodeID)
	if err != nil {
		return 0, "", err
	}
	if !node.Enable {
		return 0, "", errors.New("Node is disabled")
	}
	svc := XrayCoreConfigProfileService{}
	if err = svc.AddNodesToProfile(step.ProfileID, []int{node.Id}); err != nil {
		return 0, "", err
	}
	// The multi-only path never falls back to restarting the panel's local Xray.
	if err = (&XrayService{}).applyWorkerConfigToNodeIDsMulti([]int{node.Id}); err != nil {
		return node.Id, "", fmt.Errorf("Profile #%d saved for node #%d. Worker configuration push failed", step.ProfileID, node.Id)
	}
	ps, err := svc.GetProfilesForNode(node.Id)
	if err != nil {
		return node.Id, "", err
	}
	if len(ps) != 1 || ps[0].Id != step.ProfileID {
		return node.Id, "", errors.New("Profile assignment changed during verification")
	}
	return node.Id, fmt.Sprintf("profileId = %d", step.ProfileID), nil
}

type assistantWorkerCore struct {
	status        string
	stop, restart func(*NodeService, *model.Node) error
}

var assistantWorkerCores = map[string]assistantWorkerCore{
	"xray":      {"running", (*NodeService).StopXrayOnNode, (*NodeService).RestartXrayOnNode},
	"telemt":    {"telemtRunning", (*NodeService).StopTelemtOnNode, (*NodeService).RestartTelemtOnNode},
	"amneziawg": {"amneziawgRunning", (*NodeService).StopAmneziaWgOnNode, (*NodeService).RestartAmneziaWgOnNode},
}

func assistantManageCore(step AssistantStep) (int, string, error) {
	svc := NodeService{}
	core, ok := assistantWorkerCores[step.Core]
	if !ok {
		return 0, "", errors.New("Unknown core")
	}
	operate := core.stop
	switch step.Action {
	case "restart":
		operate = core.restart
	case "stop":
	default:
		return 0, "", errors.New("Unknown core action")
	}
	node, err := svc.GetNode(step.NodeID)
	if err != nil {
		return 0, "", err
	}
	if !node.Enable {
		return 0, "", errors.New("Node is disabled")
	}
	if err = operate(&svc, node); err != nil {
		// Native errors can contain arbitrary upstream response bodies.
		return node.Id, "", fmt.Errorf("Worker did not confirm %s %s", step.Core, step.Action)
	}
	status, err := svc.GetNodeStatus(node)
	if err != nil {
		return node.Id, "", errors.New("Worker acknowledged the command. Status verification failed")
	}
	running, reported := status[core.status].(bool)
	if !reported {
		return node.Id, "", fmt.Errorf("Worker acknowledged the command but did not report %s status", step.Core)
	}
	if running != (step.Action == "restart") {
		return node.Id, "", fmt.Errorf("Worker acknowledged %s but reported %s running = %t", step.Action, step.Core, running)
	}
	return node.Id, fmt.Sprintf("%s · running = %t", step.Core, running), nil
}
