package service

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os/exec"
	"time"

	"github.com/konstpic/sharx-code/v2/database"
	"github.com/konstpic/sharx-code/v2/database/model"
	"github.com/konstpic/sharx-code/v2/xray"
	routercmd "github.com/xtls/xray-core/app/router/command"
	"google.golang.org/grpc"
)

func executeAssistantRouting(ctx context.Context, owner int, step AssistantStep) (int, string, error) {
	return executeAssistantRoutingAs(ctx, owner, step, Actor{})
}
func executeAssistantRoutingAs(ctx context.Context, owner int, step AssistantStep, actor Actor) (int, string, error) {
	multi, err := (&SettingService{}).GetMultiNodeMode()
	if err != nil {
		return 0, "", err
	}
	if err = routeConfigSource(step, multi); err != nil {
		return 0, "", err
	}
	modified, err := saveAssistantRouteAs(ctx, owner, step, actor)
	if err != nil {
		return 0, "", err
	}
	status := "not_requested"
	workers := 0
	if step.Apply {
		if step.ProfileID == 0 {
			status, err = applyLocalAssistantRouting(ctx, step, modified)
		} else {
			status, workers, err = applyProfileAssistantRouting(ctx, owner, step.ProfileID, modified.config)
		}
	}
	if err != nil {
		return step.ProfileID, "", fmt.Errorf("Routing rule saved at position %d. %w", step.Position, err)
	}
	detail, _ := json.Marshal(map[string]any{"position": step.Position, "saved": true, "applyStatus": status, "workers": workers})
	return step.ProfileID, string(detail), nil
}

func applyLocalAssistantRouting(ctx context.Context, step AssistantStep, saved routePatch) (string, error) {
	lock.Lock()
	defer lock.Unlock()
	xs := NewXrayService()
	multi, err := xs.settingService.GetMultiNodeMode()
	if err != nil || multi {
		return "", errors.New("Local apply cancelled because standalone mode could not be confirmed")
	}
	cfg, err := xs.GetXrayConfig()
	if err != nil {
		return "", errors.New("Could not build the local Xray configuration")
	}
	var live struct{ Rules []json.RawMessage }
	rule, _ := requestedRoute(step)
	if json.Unmarshal(cfg.RouterConfig, &live) != nil {
		return "", errors.New("Could not inspect local Xray routing")
	}
	// Temporary per-client blocks may precede the stored rules in the effective config.
	index := -1
	for i, raw := range live.Rules {
		if tag, ok := sameRoute(raw, rule); ok && tag == saved.ruleTag {
			index = i
			break
		}
	}
	if index < 0 {
		return "", errors.New("The saved rule is absent from the generated local configuration")
	}
	b, err := json.Marshal(cfg)
	if err != nil {
		return "", err
	}
	testCtx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	cmd := exec.CommandContext(testCtx, xray.GetBinaryPath(), "run", "-test", "-c", "stdin:")
	cmd.Stdin = bytes.NewReader(b)
	if err := cmd.Run(); err != nil {
		return "", errors.New("Local Xray configuration test failed before restart")
	}
	isManuallyStopped.Store(false)
	if err = xs.startStandaloneConfigLocked(cfg, false); err != nil {
		return "", errors.New("Local Xray startup failed")
	}
	api, done, err := xs.GetOrCreateAPI(xs.GetAPIPort())
	if err != nil {
		return "", errors.New("Local Xray start requested; runtime routing table unavailable")
	}
	defer done()
	probe, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	res, err := api.RoutingServiceClient.ListRule(probe, &routercmd.ListRuleRequest{}, grpc.WaitForReady(true))
	if err != nil || len(res.GetRules()) <= index {
		return "", errors.New("Local Xray start requested; runtime routing table unavailable")
	}
	observed := res.Rules[index]
	if observed.GetRuleTag() != saved.ruleTag || (step.OutboundTag != "" && observed.GetTag() != step.OutboundTag) {
		return "", errors.New("Local Xray start requested; rule position was not verified by RoutingService")
	}
	if saved.ruleTag == "" {
		return "local_started", nil
	} // A pre-existing untagged rule has no unique identity in ListRule.
	return "local_verified", nil
}

func applyProfileAssistantRouting(ctx context.Context, owner, profileID int, raw string) (string, int, error) {
	// In the native worker builder an explicit profile assignment takes precedence.
	// An unassigned worker uses the default profile of its first enabled inbound.
	var nodes []model.Node
	err := database.GetDB().WithContext(ctx).Raw(`
		SELECT n.* FROM nodes n JOIN xray_core_config_profiles p ON p.id = ? AND p.user_id = ?
		WHERE n.enable AND (EXISTS (SELECT 1 FROM profile_node_mappings m WHERE m.node_id=n.id AND m.profile_id=p.id)
		OR (p.is_default AND NOT EXISTS (SELECT 1 FROM profile_node_mappings m WHERE m.node_id=n.id)
		AND p.user_id=(SELECT i.user_id FROM inbound_node_mappings a JOIN inbounds i ON i.id=a.inbound_id
			WHERE a.node_id=n.id AND i.enable ORDER BY i.tag COLLATE "C", i.id LIMIT 1))) ORDER BY n.id`, profileID, owner).Scan(&nodes).Error
	if err != nil {
		return "", 0, errors.New("Could not read the worker assignments")
	}
	if len(nodes) == 0 {
		return "no_assigned_workers", 0, nil
	}
	hash := coreConfigContentHash(raw)
	accepted := 0
	for _, n := range nodes {
		if err := ctx.Err(); err != nil {
			return "", accepted, fmt.Errorf("Worker apply interrupted after %d of %d acknowledgements", accepted, len(nodes))
		}
		var result *applyConfigNodeResult
		var worker *model.Node
		nodesSvc := &NodeService{}
		err := withNodeNatPushLock(n.Id, func() error {
			on, err := (&SettingService{}).GetMultiNodeMode()
			if err != nil || !on {
				return errAssistantNodeMode
			}
			worker, err = nodesSvc.GetNode(n.Id)
			if err != nil || !worker.Enable {
				return errors.New("Worker is disabled or unavailable")
			}
			xs := NewXrayService()
			config, profileHash, err := xs.BuildWorkerXrayConfigForNodeWithMeta(worker)
			if err != nil || profileHash != hash {
				return errors.New("Worker assignment or configuration changed")
			}
			meta := NewApplyWorkerConfigMeta(config, profileHash)
			// A routing change sends only Xray. Omitted sidecar and NAT fields keep their state on the worker.
			result, err = nodesSvc.sendApplyConfigToNode(worker, config, nil, nil, nil, nil, meta)
			if err != nil {
				return err
			}
			if result == nil || result.CoreProfileHash != hash || !result.ConfigHashMatched {
				return errors.New("Worker did not confirm both configuration hashes")
			}
			return nil
		})
		if err != nil {
			return "", accepted, fmt.Errorf("Worker #%d did not confirm the requested configuration (%d of %d acknowledged)", n.Id, accepted, len(nodes))
		}
		state := model.NodeXrayStopped
		if result.XrayRunning {
			state = model.NodeXrayRunning
		}
		_ = nodesSvc.SetNodeXrayState(worker.Id, state)
		accepted++
	}
	return "workers_acknowledged", accepted, nil
}
