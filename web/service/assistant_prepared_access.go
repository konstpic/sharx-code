package service

import (
	"context"
	"errors"
	"fmt"
	"regexp"
	"slices"
	"strings"
)

// Registration is available only for an explicitly requested, operator-configured target.
var registerWorkerInGoal = regexp.MustCompile(`(?i)(?:зарегистрируй(?:те)?|register|enroll)\s+(?:(?:подготовленную|новую|готовую|prepared|new|a|the)\s+)*(?:ноду|воркера|worker\b|node\b)`)
var negativePreparedTask = regexp.MustCompile(`(?i)(?:^|[^\pL])(?:не|без|кроме|кроме как|except|never|without|don't|do not)\s+`)
var preparedHostCommand = regexp.MustCompile(`(?i)(?:настрой(?:те)?|создай(?:те)?|добавь(?:те)?|configure|create|add|set up)\s+(?:(?:публичный|внешний|public|a|the)\s+)*(?:хост|host\b)`)
var preparedClientCommand = regexp.MustCompile(`(?i)(?:создай(?:те)?|заведи|create)\s+([a-z0-9][a-z0-9_.@-]{0,62})(?:\s+(?:и|and)\s+|\s*[,;.!]|$)`)
var preparedSubscriptionCommand = regexp.MustCompile(`(?i)(?:выдай(?:те)?|пришли(?:те)?|покажи(?:те)?|отдай|дай)\s+(?:(?:мне|ему|его)\s+)*подписку|(?:give|return|show)\s+(?:(?:me|the|his|its)\s+)*subscription\b`)

// Leave customized transports, separately named hosts and other requested changes
// to the general planner. Its field-level plan remains visible for review.
var customizedPreparedAccess = regexp.MustCompile(`(?i)(?:хост|host)\s+(?:[«"“]|(?:с|под) (?:названием|именем)|named|called)|\b(?:xdrive|flow|vision|fingerprint|udp|alpn|spiderx|shortid)\b|отпечаток|переименуй|отключи|удали|выключи|лимит|квот|дополнител|(?:выбери|только)\s+порт|\b(?:rename|disable|remove|delete|quota|limit)\b`)
var requestedHostEndpoint = regexp.MustCompile(`(?i)(?:хост(?:а)?|host)\s+(?:(?:по\s+)?адрес[уеа]?\s+|at\s+)?([a-z0-9][a-z0-9.-]*\.[a-z0-9-]+)(?::([0-9]{1,5}))?`)

func (a *Assistant) preparedWorkerAccessPlan(ctx context.Context, actor, owner int, lang string, multi bool, access *assistantProvisioning) (AssistantReply, bool, error) {
	goal := access.goal
	reg := registerWorkerInGoal.FindStringIndex(goal)
	clientName := access.clientName
	if clientName == "" && !access.clientRequested {
		if match := preparedClientCommand.FindStringSubmatch(goal); match != nil {
			clientName = match[1]
		}
	}
	hostRequested := access.hostRequested || preparedHostCommand.MatchString(goal)
	linkRequested := access.subscription || preparedSubscriptionCommand.MatchString(goal)
	if reg == nil || (!multi && !access.enableFirst) || !access.reality || (!access.clientRequested && clientName == "") ||
		!hostRequested || !linkRequested || negativePreparedTask.MatchString(goal) || provisioningBundle.MatchString(goal) || customizedPreparedAccess.MatchString(goal) {
		return AssistantReply{}, false, nil
	}
	target := requestedPreparedWorker(goal)
	if target == nil {
		return AssistantReply{}, false, nil
	}
	name, address, publicPort := target.name, target.publicHost, target.publicPort
	if m := requestedHostEndpoint.FindStringSubmatch(goal); m != nil && (!strings.EqualFold(m[1], address) || m[2] != "" && m[2] != fmt.Sprint(publicPort)) {
		return AssistantReply{}, false, nil
	}
	if clientName == "" {
		return askAssistant("clientName", assistantText(lang, "Как назвать клиента?", "What should the client be called?")), true, nil
	}
	inboundName := access.inboundName
	if inboundName == "" {
		inboundName = "VLESS REALITY"
	}
	port := access.port
	if port == 0 {
		port = 443
	}
	serverName := access.serverName
	if serverName == "" {
		serverName = assistantRealityServerName
	}
	steps := []AssistantStep{}
	if !multi {
		steps = append(steps, AssistantStep{Tool: "set_setting", Setting: "multiNodeMode", Before: "false", Value: "true"})
	}
	enabled, err := (&SettingService{}).GetSubEnable()
	if err != nil {
		return AssistantReply{}, true, err
	}
	if !enabled {
		steps = append(steps, AssistantStep{Tool: "set_setting", Setting: "subEnable", Before: "false", Value: "true"})
	}
	steps = append(steps,
		AssistantStep{Tool: "register_worker", Name: name, preparedWorker: true},
		AssistantStep{Tool: "create_inbound", Name: inboundName, Protocol: "vless", Security: "reality", ServerName: serverName, Port: port, Address: address, publishedPort: publicPort, preparedWorker: true},
		AssistantStep{Tool: "create_host", Name: inboundName + " · " + name, Address: address, Port: publicPort},
		AssistantStep{Tool: "create_client", Name: clientName},
		AssistantStep{Tool: "verify_proxy"},
		AssistantStep{Tool: "show_subscription"},
	)
	if err := validateAssistantPlan(owner, assistantInventory{Multi: multi}, steps); err != nil {
		return AssistantReply{}, true, err
	}
	reply, err := a.proposal(ctx, actor, owner, lang, steps)
	return reply, true, err
}

func requestedPreparedWorker(goal string) *assistantPreparedWorker {
	reg := registerWorkerInGoal.FindAllStringIndex(goal, 2)
	if len(reg) != 1 || negativePreparedTask.MatchString(goal) || assistantReadOnly.MatchString(goal) || assistantFormHelp.MatchString(goal) ||
		assistantDraftOnly.MatchString(goal) || assistantOpenForm.MatchString(goal) || assistantExplicitPage.MatchString(goal) || provisioningCredentials.MatchString(goal) || strings.Contains(goal, "?") {
		return nil
	}
	target, err := configuredAssistantWorker()
	if err != nil {
		return nil
	}
	tail := goal[reg[0][0]:]
	explicit := assistantPreparedNodeHandoff(tail, "en").NodeEnrollment
	if explicit.Address != "" || strings.Contains(tail, "://") || explicit.Name != "" && !strings.EqualFold(explicit.Name, target.name) {
		return nil
	}
	if named := explicitWorkerName(tail); named != "" && !strings.EqualFold(named, target.name) {
		return nil
	}
	return &target
}

// A model-suggested action never selects the origin or grants itself a worker.
// Match the proposed name to this request's capability before validating the plan.
func bindPreparedWorkerPlan(target *assistantPreparedWorker, goal string, multi bool, steps []AssistantStep) error {
	found := false
	for i := range steps {
		s := &steps[i]
		switch s.Tool {
		case "register_worker":
			if target == nil || found || !strings.EqualFold(target.name, s.Name) || !multi {
				return errors.New("Choose only the requested prepared worker after enabling multi-node mode")
			}
			s.Name = target.name
			s.preparedWorker = true
			found = true
		case "set_setting":
			if target != nil && s.Setting == "multiNodeMode" {
				if s.Value != "true" || !explicitProvisioningModeOn(goal) {
					return errors.New("Enabling multi-node mode requires an explicit request")
				}
				multi = true
			}
		case "create_inbound":
			if found && s.NodeID != 0 {
				return errors.New("Use nodeId=0 to deploy to the requested worker after registration")
			}
			if found && s.Address != "" && s.Address != target.publicHost {
				return errors.New("The published address differs from the prepared worker")
			}
			if found && s.NodeID == 0 {
				s.preparedWorker = true
				s.Address = target.publicHost
				s.publishedPort = target.publicPort
			}
		}
	}
	if target != nil && !found && !slices.ContainsFunc(steps, func(s AssistantStep) bool {
		return s.Tool == "set_setting" && s.Setting == "multiNodeMode" && len(steps) == 1
	}) {
		return errors.New("Include the requested prepared worker registration in the plan")
	}
	return nil
}
