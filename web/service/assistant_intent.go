package service

import (
	"errors"
	"fmt"
	"regexp"
	"strconv"
	"strings"
)

var assistantPortNumber = regexp.MustCompile(`(?i)(?:порт(?:у|ом|а)?|port)\s*[:=]?\s*(\d{1,5})\b`)
var assistantLocalTarget = regexp.MustCompile(`(?i)(?:на (?:этой |самой |текущей |локальной )?панели|локально|on (?:this|the) panel|locally)`)
var assistantReadOnly = regexp.MustCompile(`(?i)(?:ничего не (?:меня|изменя|включа|отключа|дела)|не (?:меняй|изменяй|включай|отключай)|(?:только|просто) (?:покажи|посмотри|объясни|скажи)|^(?:почему|зачем|why)\s|что (?:будет|произойд[её]т|случится)[^.!?]{0,60}если|do(?: not|n't) (?:change|enable|disable|modify)|read.only|what (?:happens|would happen) if)`)

// These are evidence cues for an ambiguous model decision, never authorization to run a tool.
var assistantModeTopic = regexp.MustCompile(`(?i)(?:через (?:рабочие )?нод|на (?:рабочие )?воркер|режим[^.?!]{0,20}(?:нод|узл|воркер)|мульти[- ]?нод|multi[- ]?node|standalone|распредел[её]нн[^ ]* режим)`)
var assistantModeImpactQuestion = regexp.MustCompile(`(?i)(?:что (?:будет|произойд[её]т|случится)|повлия|что (?:станет|изменится)|последстви|чем (?:грозит|чреват)|what (?:happens|would happen)|impact|affect)`)
var assistantInventoryList = regexp.MustCompile(`(?i)(?:какие (?:у (?:меня|нас) )?(?:есть|сейчас)|сколько (?:у (?:меня|нас) |всего )?|(?:покажи|выведи) (?:все |весь )?список|перечисли все|list all|how many|which .+ do (?:we|I) have)`)
var assistantExplicitPage = regexp.MustCompile(`(?i)(?:открой|перейди|вкладк|страниц|раздел|open |go to |page |tab )`)
var assistantNodeMenuWhy = regexp.MustCompile(`(?i)(?:почему|куда (?:дел|проп)|why|where).*(?:нод|worker|nodes)|(?:нод|workers?|nodes)\W.*(?:не видно|пропал|missing)`)
var assistantMenuVisibility = regexp.MustCompile(`(?i)(?:меню|раздел|страниц|вкладк|видн|пропал|исчез|скрыт|menu|page|tab|missing|visible)`)
var assistantExpiryClock = regexp.MustCompile(`(?i)(?:[0-2]?[0-9]:[0-5][0-9]|в (?:полночь|полдень|[0-2]?[0-9] (?:утра|вечера|час))|noon|midnight|[0-9] ?(?:am|pm)|(?:с (?:этого|текущего) момента|from now))`)
var assistantOpenForm = regexp.MustCompile(`(?i)(?:открой(?:те)?|покажи(?:те)?|открыть|open|show)\s+[^.!?\n]{0,100}(?:форм[уаеы]|окно|мастер|form|dialog|editor|wizard)`)
var assistantCreateForm = regexp.MustCompile(`(?i)добавлен|создани|нов(?:ой|ого|ую)|creat|\badd\b|\bnew\b`)
var assistantEditForm = regexp.MustCompile(`(?i)редактир|изменени|\bedit(?:ing)?\b`)
var assistantMoreFormActions = regexp.MustCompile(`(?i)(?:и|затем|потом|and|then|[.!;])[ ,]+(?:заполни|сохрани|создай|отправь|выбери|введи|впиши|задай|укажи|выставь|вставь|поменяй|добавь|fill|save|submit|enter|select|type|create|set|choose)`)
var assistantStateQuestion = regexp.MustCompile(`(?i)^\s*(?:каки[еемх]|како[йею]|какая|сколько|где|почему|зачем|как(?:ие)?|what|where|which|why|how)\s`)
var assistantDraftOnly = regexp.MustCompile(`(?i)(?:без (?:сохранения|отправки|применения)|не (?:сохраняй|отправляй|применяй)|do not (?:save|submit|apply)|don['’]t (?:save|submit|apply)|without (?:saving|submitting|applying))`)

func requestedFormOpener(goal string, screen AssistantScreen, shown map[int]bool) int {
	prefix := "open-create · "
	if assistantEditForm.MatchString(goal) {
		prefix = "open-edit · "
	} else if !assistantCreateForm.MatchString(goal) {
		return 0
	}
	index := 0
	for i, control := range screen.Controls {
		if shown[i+1] && strings.HasPrefix(control, prefix) {
			if index != 0 {
				return 0
			}
			index = i + 1
		}
	}
	return index
}

// The browser sends a new snapshot after a native click. A matching visible
// dialog meets an open-only goal; leave its fields to the operator.
func reachedAssistantForm(message, dialog string) bool {
	if dialog == "" || !strings.HasPrefix(message, "Continue the original request from the current screen.") {
		return false
	}
	_, rest, ok := strings.Cut(message, "\nOriginal request: ")
	goal, trace, complete := strings.Cut(rest, "\nBrowser steps: ")
	return ok && complete && assistantOpenForm.MatchString(goal) && !assistantMoreFormActions.MatchString(goal) &&
		(trace == dialog || strings.HasSuffix(trace, " → "+dialog) || strings.HasSuffix(trace, " / "+dialog))
}

var otherAssistantCore = regexp.MustCompile(`(?i)\b(?:amneziawg|awg|telemt|mtproto)\b|(?:амнезия|телемт)`)

var assistantReferenceNames = func() map[string]*regexp.Regexp {
	out := map[string]*regexp.Regexp{}
	for kind, names := range map[string]string{"groups": "групп[а-я]*|groups?", "profiles": "профил[а-я]*|profiles?", "nodes": "нод[а-я]*|уз(?:ел|ла|лу|ле)|nodes?", "balancers": "балансировщик[а-я]*|balancers?", "pools": "пул[а-я]*|pools?", "hosts": "хост[а-я]*|hosts?", "inbounds": "подключени[а-я]*|inbounds?|listeners?", "bundles": "пакет[а-я]*|bundles?", "clients": "клиент[а-я]*|clients?"} {
		out[kind] = regexp.MustCompile(`(?i)(?:` + names + `)\s*(?:[#№]|id|номер(?:ом)?)?\s*([0-9]+)\b`)
	}
	return out
}()

// A port supplied during provisioning must be represented before offering the operator the plan.
// Missing requirements go back to the model for another decision; they never execute.
func assistantPlanIntent(message string, steps []AssistantStep, snap assistantInventory) error {
	for _, step := range steps {
		if step.Tool == "create_empty_role" && !assistantNamesEmptyObject(message, step.Name, assistantEmptyRoleRequest) {
			return errors.New("Create only an explicitly named empty role without grants")
		}
		if step.Tool == "create_empty_org" && !assistantNamesEmptyObject(message, step.Name, assistantEmptyOrgRequest) {
			return errors.New("Create only an explicitly named empty organization")
		}
		if step.Tool == "convert_bundles" && (!explicitBundleConversion.MatchString(message) || negativePreparedTask.MatchString(message)) {
			return errors.New("Package migration requires an explicit operator request to enable or convert the package scheme")
		}
	}
	if err := assistantInboundSupportsRequest(message, steps); err != nil {
		return err
	}
	mentions := assistantPortNumber.FindAllStringSubmatch(message, -1)
	if len(mentions) != 1 || regexp.MustCompile(`(?i)не (?:трог|меня|использ|заним)|кроме|do not|don't|except`).MatchString(message) {
		return nil
	}
	for _, m := range mentions {
		port, _ := strconv.Atoi(m[1])
		found := false
		for _, s := range steps {
			if s.Tool == "verify_proxy" && len(steps) == 1 {
				for _, row := range snap.Rows["inbounds"] {
					if row.ID == s.InboundID && row.Port == port {
						found = true
						break
					}
				}
			}
			if s.Port == port {
				found = true
				break
			}
		}
		if !found {
			return fmt.Errorf("The request specifies port %d. Include the requested listener or pool and its exact port, or ask for clarification", port)
		}
	}
	return nil
}

// References to a newly created object stay symbolic until the panel returns its real ID.
// Preserve an intentional reference to a different pre-existing object when the operator named it.
func assistantNewReferences(message string, snap assistantInventory, steps []AssistantStep) {
	text := strings.ToLower(message)
	explicit := map[string]map[int]bool{}
	for kind, pattern := range assistantReferenceNames {
		explicit[kind] = map[int]bool{}
		for _, m := range pattern.FindAllStringSubmatch(text, -1) {
			id, _ := strconv.Atoi(m[1])
			explicit[kind][id] = true
		}
	}
	local := !snap.Multi && assistantLocalTarget.MatchString(message)
	if local {
		for _, node := range snap.Rows["nodes"] {
			if node.Name != "" && assistantMentionsName(text, node.Name) {
				local = false
				break
			}
		}
	}
	created := map[string]bool{}
	ref := func(kind string, id int) int {
		if id == 0 || !created[kind] || explicit[kind][id] {
			return id
		}
		for _, r := range snap.Rows[kind] {
			if r.ID == id && r.Name != "" && assistantMentionsName(text, r.Name) {
				return id
			}
		}
		return 0
	}
	for i := range steps {
		s := &steps[i]
		if local && (s.Tool == "create_inbound" || s.Tool == "verify_proxy") {
			s.NodeID = 0
		}
		switch s.Tool {
		case "create_client", "create_host", "create_pool", "verify_proxy":
			s.InboundID = ref("inbounds", s.InboundID)
		}
		switch s.Tool {
		case "assign_bundle", "assign_group", "verify_proxy", "set_client_enabled", "set_client_expiry", "set_client_hwid_limit", "set_client_ip_limit":
			s.ClientID = ref("clients", s.ClientID)
		}
		if s.Tool == "add_bundle_host" || s.Tool == "remove_bundle_host" {
			s.HostID = ref("hosts", s.HostID)
		}
		if s.Tool == "assign_bundle" || s.Tool == "create_client" || s.Tool == "add_bundle_host" || s.Tool == "remove_bundle_host" || s.Tool == "rename_bundle" {
			s.BundleID = ref("bundles", s.BundleID)
		}
		if s.Tool == "assign_group" {
			s.GroupID = ref("groups", s.GroupID)
		}
		if s.Tool == "assign_profile_node" || s.Tool == "clone_profile" {
			s.ProfileID = ref("profiles", s.ProfileID)
		}
		if s.Tool == "create_bundle" {
			for j, h := range s.HostIDs {
				s.HostIDs[j] = ref("hosts", h)
			}

		}
		if tool, ok := assistantTools[s.Tool]; ok && tool.creates != "" {
			created[tool.creates] = true
		}
	}
}

func assistantMentionsName(text, name string) bool {
	// Client identifiers may contain hyphens, dots and @. "anna" and "anna-dev" are distinct identities.
	return regexp.MustCompile(`(?i)(?:^|[^\pL\pN_.@-])` + regexp.QuoteMeta(name) + `(?:$|[^\pL\pN_.@-])`).MatchString(text)
}

// A named resource and number in a question are stronger evidence than guessed additional IDs.
// Relationships come from the selected record (e.g. the ordered hosts of a bundle).
func assistantNamedRead(message string) (assistantRead, bool) {
	var target assistantRead
	for kind, pattern := range assistantReferenceNames {
		matches := pattern.FindAllStringSubmatch(message, 2)
		if len(matches) == 0 {
			continue
		}
		if len(matches) != 1 || target.Resource != "" {
			return assistantRead{}, false
		}
		id, e := strconv.Atoi(matches[0][1])
		if e != nil || id < 1 {
			return assistantRead{}, false
		}
		target = assistantRead{Resource: kind, ID: id, Live: kind == "nodes" || kind == "balancers" || kind == "pools"}
	}
	return target, target.Resource != ""
}

var explicitBundleConversion = regexp.MustCompile(`(?i)(?:включи(?:те)?|активируй(?:те)?|перейди(?:те)?|переведи(?:те)?|конвертируй(?:те)?|enable|convert|migrate|switch to)\s+(?:(?:панель|на|режим|схему|систему|выдачу|в|to|the|panel|scheme|new|a)\s+){0,4}(?:пакет|bundles?\b|packages?\b)`)
