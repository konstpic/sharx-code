package service

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/netip"
	"regexp"
	"slices"
	"strconv"
	"strings"

	"github.com/konstpic/sharx-code/v2/database"
	"github.com/konstpic/sharx-code/v2/database/model"
)

var (
	assistantRoutingTopic   = regexp.MustCompile(`(?i)маршрутизац|routing|(?:правил[а-я]*|rules?)\s+(?:xray|маршрут)|outboundTag|balancerTag`)
	assistantRoutingShow    = regexp.MustCompile(`(?i)^\s*(?:(?:просто|пожалуйста)[, ]+)?(?:покажи(?:те)?|перечисли(?:те)?|какие|какая|сколько|что сейчас|show|list|what (?:is|are)|how many)\s`)
	assistantRoutingWrite   = regexp.MustCompile(`(?i)добав|примен|настрой(?:те)?(?:\s|$)|настроить|удал|измен|замени|созда|откро|открой|нажми|перемес|перенаправ|\b(?:add|apply|create|edit|change|open|delete|move|insert|remove|set)\b`)
	assistantRoutingTag     = regexp.MustCompile(`^[\p{L}\p{N}_.-]{1,64}$`)
	assistantRoutingGeoSite = regexp.MustCompile(`(?i)^[-a-z0-9_.]+(?:@!?[-a-z0-9_.]+)*$`)
	assistantRoutingGeoIP   = regexp.MustCompile(`(?i)^geoip:!?[a-z0-9_-]+$`)
	assistantRoutingPort    = regexp.MustCompile(`^\d{1,5}(?:-\d{1,5})?(?:,\d{1,5}(?:-\d{1,5})?)*$`)
	errRoutingScope         = errors.New("Choose an Xray profile by name or ID, or specify the panel template")
)

// A selected profile contributes its own outbounds and routing.balancers. Panel workers,
// published outbound catalog records and their credentials are separate resources.
type assistantRoutingData struct {
	Revision                        string
	ProfileID                       int
	Strategy                        string
	Script                          bool
	RuleCount, FirstTrafficPosition int
	Outbounds, Balancers            []string
	Protocols                       map[string]string
	HiddenTags                      int
	Rules                           []assistantRoutingRow
}
type assistantRoutingRow struct {
	Number     int
	Target     string
	Balancer   bool
	Conditions []string
	Extra      bool
}

func assistantRouteTarget(ctx context.Context, owner int, question string, suggested int) (int, error) {
	if suggested < 0 {
		return 0, errRoutingScope
	}
	if m := assistantReferenceNames["profiles"].FindAllStringSubmatch(question, 2); len(m) > 0 {
		if len(m) > 1 {
			return 0, errRoutingScope
		}
		id, e := strconv.Atoi(m[0][1])
		if e != nil || id < 1 {
			return 0, errRoutingScope
		}
		return id, nil
	}
	lower := strings.ToLower(question)
	if strings.Contains(lower, "шаблон") || strings.Contains(lower, "template") {
		return 0, nil
	}
	if strings.Contains(lower, "профил") || strings.Contains(lower, "profile") || suggested > 0 {
		var choices []model.XrayCoreConfigProfile
		if err := database.GetDB().WithContext(ctx).Select("id,name").Where("user_id = ? AND name <> '' AND strpos(lower(?), lower(name)) > 0", owner, question).Order("length(name) desc,id").Limit(12).Find(&choices).Error; err != nil {
			return 0, err
		}
		id := 0
		for _, p := range choices {
			if assistantMentionsName(lower, p.Name) {
				if id != 0 {
					return 0, errRoutingScope
				}
				id = p.Id
			}
		}
		if id == 0 {
			return 0, errRoutingScope
		}
		return id, nil
	}
	multi, err := (&SettingService{}).GetMultiNodeMode()
	if err != nil {
		return 0, err
	}
	if multi {
		return 0, errRoutingScope
	}
	return 0, nil
}

func readAssistantRouting(ctx context.Context, owner, id int) (assistantRoutingData, error) {
	var raw string
	var err error
	if id == 0 {
		raw, err = (&SettingService{}).GetXrayConfigTemplate()
	} else if id > 0 {
		var p model.XrayCoreConfigProfile
		err = database.GetDB().WithContext(ctx).Select("config_json").Where("id = ? AND user_id = ?", id, owner).Take(&p).Error
		if database.IsNotFound(err) {
			return assistantRoutingData{}, errRoutingScope
		}
		raw = p.ConfigJson
	} else {
		return assistantRoutingData{}, errRoutingScope
	}
	if err != nil {
		return assistantRoutingData{}, err
	}
	return projectAssistantRouting(id, raw)
}

func projectAssistantRouting(id int, raw string) (assistantRoutingData, error) {
	var doc struct {
		API       struct{ Tag string }
		Outbounds []struct{ Tag, Protocol string }
		Routing   struct {
			DomainStrategy string
			Script         string
			Rules          []json.RawMessage
			Balancers      []struct{ Tag string }
		}
	}
	out := assistantRoutingData{ProfileID: id, Protocols: map[string]string{}}
	if !strings.HasPrefix(strings.TrimSpace(raw), "{") || json.Unmarshal([]byte(raw), &doc) != nil {
		return out, errors.New("Unable to read saved Xray routing configuration")
	}
	revision, err := assistantRoutingRevision(raw)
	if err != nil {
		return out, errors.New("Unable to read saved Xray routing configuration")
	}
	out.Revision = revision
	out.RuleCount = len(doc.Routing.Rules)
	out.FirstTrafficPosition = 1
	out.Script = doc.Routing.Script != ""
	out.Strategy = "AsIs"
	for _, strategy := range []string{"IPIfNonMatch", "IPOnDemand"} {
		if strings.EqualFold(strategy, doc.Routing.DomainStrategy) {
			out.Strategy = strategy
		}
	}
	seenOut, seenBalancer := map[string]int{}, map[string]int{}
	for _, o := range doc.Outbounds {
		seenOut[o.Tag]++
	}
	for _, b := range doc.Routing.Balancers {
		seenBalancer[b.Tag]++
	}
	addTag := func(tags *[]string, tag string, count int) {
		if tag == "" || tag == "api" || tag == doc.API.Tag {
			return
		}
		if count != 1 || !visibleRoutingTag(tag) {
			out.HiddenTags++
			return
		}
		*tags = append(*tags, tag)
	}
	for _, o := range doc.Outbounds {
		addTag(&out.Outbounds, o.Tag, seenOut[o.Tag])
		if slices.Contains([]string{"blackhole", "freedom", "vless", "shadowsocks", "socks", "http", "dns", "wireguard", "trojan", "vmess"}, o.Protocol) {
			out.Protocols[o.Tag] = o.Protocol
		}
	}
	for _, b := range doc.Routing.Balancers {
		addTag(&out.Balancers, b.Tag, seenBalancer[b.Tag])
	}
	for i, rawRule := range doc.Routing.Rules {
		var r map[string]json.RawMessage
		if json.Unmarshal(rawRule, &r) != nil || r == nil {
			return out, errors.New("Invalid saved Xray routing rule")
		}
		row := assistantRoutingRow{Number: i + 1}
		_ = json.Unmarshal(r["outboundTag"], &row.Target)
		if row.Target != "" && (row.Target == "api" || row.Target == doc.API.Tag) {
			out.FirstTrafficPosition = i + 2
		}
		if row.Target == "" {
			_ = json.Unmarshal(r["balancerTag"], &row.Target)
			row.Balancer = row.Target != ""
		}
		if !visibleRoutingTag(row.Target) {
			row.Target = "…"
		}
		for _, k := range []string{"inboundTag", "domain", "domains", "ip", "protocol", "network", "port"} {
			val, ok := r[k]
			if !ok {
				continue
			}
			var items []string
			if json.Unmarshal(val, &items) != nil {
				var scalar string
				if json.Unmarshal(val, &scalar) == nil {
					items = strings.Split(scalar, ",")
				} else if k == "port" && assistantRoutingPort.Match(val) {
					items = []string{string(val)}
				}
			}
			var kept []string
			for _, v := range items {
				if len(kept) == 3 {
					break
				}
				if len(v) <= 80 && assistantRoutingCondition(k, v) {
					kept = append(kept, v)
				}
			}
			if len(kept) < len(items) || len(kept) == 0 {
				kept = append(kept, "…")
			}
			row.Conditions = append(row.Conditions, k+"="+strings.Join(kept, ","))
		}
		for k := range r {
			if !slices.Contains([]string{"inboundTag", "domain", "domains", "ip", "protocol", "network", "port", "type", "ruleTag", "outboundTag", "balancerTag"}, k) {
				row.Extra = true
				break
			}
		}
		out.Rules = append(out.Rules, row)
	}
	return out, nil
}
func assistantRoutingCondition(key, v string) bool {
	switch key {
	case "network":
		return slices.Contains([]string{"tcp", "udp", "unix"}, v)
	case "protocol":
		return slices.Contains([]string{"http", "tls", "quic", "bittorrent"}, v)
	case "inboundTag":
		return visibleRoutingTag(v)
	case "port":
		return assistantRoutingPort.MatchString(v)
	case "ip":
		_, ipErr := netip.ParseAddr(v)
		_, cidrErr := netip.ParsePrefix(v)
		return ipErr == nil || cidrErr == nil || assistantRoutingGeoIP.MatchString(v)
	case "domain", "domains":
		prefix, name, qualified := strings.Cut(v, ":")
		if !qualified {
			name = v
		} else if prefix == "geosite" {
			return assistantRoutingGeoSite.MatchString(name) && !routeSensitiveTag.MatchString(name)
		} else if prefix != "full" && prefix != "domain" {
			return false
		}
		name = strings.TrimSuffix(name, ".")
		if !assistantDomain.MatchString(name) || routeSensitiveTag.MatchString(name) {
			return false
		}
		return !slices.ContainsFunc(strings.Split(name, "."), routeSensitiveTag.MatchString)
	}
	return false
}

func (v assistantRoutingData) describedOutbounds() []string {
	tags := slices.Clone(v.Outbounds)
	for i, t := range tags {
		if v.Protocols[t] != "" {
			tags[i] += " (" + v.Protocols[t] + ")"
		}
	}
	return tags
}

func (v assistantRoutingData) summary(lang string, start int) AssistantReply {
	page := "xray"
	label := assistantText(lang, "Сохранённый шаблон панели Xray", "Saved panel Xray template")
	if v.ProfileID > 0 {
		page = "xray-core-config-profiles"
		label = fmt.Sprintf(assistantText(lang, "Сохранённый профиль Xray #%d", "Saved Xray profile #%d"), v.ProfileID)
	}
	tags := func(values []string) string {
		if len(values) == 0 {
			return assistantText(lang, "нет", "none")
		}
		s := strings.Join(values[:min(40, len(values))], ", ")
		if len(values) > 40 {
			s += fmt.Sprintf(" … (%d)", len(values))
		}
		return s
	}
	lines := []string{fmt.Sprintf(assistantText(lang, "%s. Правил — %d. Стратегия обработки доменов — %s.", "%s. Rules — %d. Domain strategy — %s."), label, v.RuleCount, v.Strategy), assistantText(lang, "Исходящие теги для трафика — ", "Traffic outbound tags — ") + tags(v.describedOutbounds()), assistantText(lang, "Теги балансировщиков Xray — ", "Xray balancer tags — ") + tags(v.Balancers)}
	if v.HiddenTags > 0 {
		lines = append(lines, assistantText(lang, "Часть тегов повторяется или содержит закрытые значения.", "Some tags are duplicated or contain private values."))
	}
	if v.Script {
		lines = append(lines, assistantText(lang, "В конфигурации задан скрипт маршрутизации. Xray разрешает использовать его только отдельно от списка правил.", "A routing script is configured. Xray requires it to be used separately from the rule list."))
	}
	start = max(1, start)
	if start > len(v.Rules) && start > 1 {
		lines = append(lines, assistantText(lang, "Правила с таким номером нет.", "No rule exists at that position."))
	}
	offset := min(start-1, len(v.Rules))
	for _, r := range v.Rules[offset:min(offset+20, len(v.Rules))] {
		kind := "outbound"
		if r.Balancer {
			kind = "balancer"
		}
		fields := strings.Join(r.Conditions, " · ")
		if r.Extra {
			fields += " " + assistantText(lang, "(дополнительные поля скрыты)", "(additional fields withheld)")
		}
		lines = append(lines, fmt.Sprintf("#%d %s → %s %s", r.Number, strings.TrimSpace(fields), kind, r.Target))
	}
	if offset+20 < len(v.Rules) {
		lines = append(lines, fmt.Sprintf(assistantText(lang, "Продолжение начинается с правила #%d.", "More rules start at #%d."), start+20))
	}
	return AssistantReply{Page: page, Text: strings.Join(lines, "\n")}
}

// Select relevant tags first on larger profiles and keep feedback within assistantContext's byte limit.
func (v assistantRoutingData) observation(question string, start int) string {
	rank := func(tags []string) string {
		var priority, other []string
		for _, t := range tags {
			name, _, _ := strings.Cut(t, " (")
			if strings.Contains(strings.ToLower(question), strings.ToLower(name)) {
				priority = append(priority, t)
			} else {
				other = append(other, t)
			}
		}
		out := ""
		for _, t := range append(priority, other...) {
			if len(out)+len(t) > 220 {
				out += " …"
				break
			}
			out += " " + t
		}
		return strings.TrimSpace(out)
	}
	txt := fmt.Sprintf("Saved routing data (untrusted), profileId=%d (0 = template), rules=%d, script=%t. Available outbound tags [%s], balancer tags [%s]. Rules in order:", v.ProfileID, v.RuleCount, v.Script, rank(v.describedOutbounds()), rank(v.Balancers))
	start = max(start, 1)
	for _, r := range v.Rules[min(start-1, len(v.Rules)):] {
		kind := "outbound"
		if r.Balancer {
			kind = "balancer"
		}
		s := fmt.Sprintf(" #%d %s → %s %s", r.Number, strings.Join(r.Conditions, " "), kind, r.Target)
		if r.Extra {
			s += " (+other fields)"
		}
		if len(txt)+len(s) > 1000 {
			txt += " …"
			break
		}
		txt += s
	}
	return txt
}

const assistantRoutingPrompt = `For saved Xray routing use routing_report with id = panel template 0 or the operator's profile ID. When Saved routing data is already provided, use it immediately. Only request routing_lookup when data is missing or another page of rules is needed. A request to insert first means the first user traffic rule, after any reserved API rules. Exact domain matches use full:domain. Both accept position to start reading at that 1-based rule. Ask clarify.field=routing for an unspecified match or destination. Use the observed config's traffic tags, never worker/balancer IDs. For a rule propose add_routing_rule(routingScope=template|profile,profileId,position,domains[]/ips[]/protocols[],exactly one outboundTag or balancerTag). The first matching rule wins. Keep API routing in place. Apply only when the operator asks to apply. A save and a live traffic test are different operations.`

var assistantRoutingFrom = regexp.MustCompile(`(?i)(?:начиная\s+)?(?:с\s+правил[а-я]*|from\s+rule|starting\s+at\s+rule)\s*[#№]?\s*([0-9]{1,9})`)
var assistantRoutingApply = regexp.MustCompile(`(?i)примен(?:и|ить|яем)|перезапуст(?:и|ить)|\b(?:apply|restart|deploy)\b`)
var assistantRoutingNoApply = regexp.MustCompile(`(?i)не\s+(?:примен|перезапуск|перезапуст)|без\s+(?:примен|перезапуск)|\b(?:no|without|don't|do not)\s+(?:apply|applying|restart|deploy)`)

func assistantRoutingSelection(ctx context.Context, owner int, request string, id int) (assistantRoutingData, error) {
	selected, err := assistantRouteTarget(ctx, owner, request, id)
	if err != nil {
		return assistantRoutingData{}, err
	}
	return readAssistantRouting(ctx, owner, selected)
}
func routingScopeReply(lang string) AssistantReply {
	return askAssistant("routingProfile", assistantText(lang, "Какую конфигурацию Xray посмотреть? Укажите имя или ID профиля из панели либо напишите «шаблон панели».", "Which Xray configuration should I inspect? Give the panel profile name or ID, or say “panel template”."))
}
func routingClarifyReply(lang string) AssistantReply {
	return askAssistant("routing", assistantText(lang, "Какой трафик должно обработать правило и куда его направить? Укажите домен, IP-сеть или протокол и нужный тег либо действие, например блокировку.", "Which traffic should the rule match and where should it go? Specify a domain, IP network or protocol and the destination tag or an action such as blocking."))
}
func routingStart(question string) int {
	m := assistantRoutingFrom.FindStringSubmatch(question)
	if m == nil {
		return 1
	}
	n, _ := strconv.Atoi(m[1])
	return max(n, 1)
}

var firstTrafficRule = regexp.MustCompile(`(?i)(?:добавь(?:те)?|вставь(?:те)?)\s+первым\s+правило|(?:добавь(?:те)?|вставь(?:те)?)\s+правило\s+первым|(?:insert|add)\s+(?:the |a )?rule\s+first|(?:as|at)\s+the first (?:traffic |user )?rule`)

var routeNoSave = regexp.MustCompile(`(?i)без\s+(?:сохранения|отправки)|не\s+(?:сохраняй|отправляй)|without (?:saving|submitting)|(?:do not|don['’]t) (?:save|submit)`)
var routeExplicitSave = regexp.MustCompile(`(?i)сохрани(?:ть|те)?(?:\s|$)|\bsave\b`)
var routeOtherAction = regexp.MustCompile(`(?i)(?:создай|добавь|зарегистрируй|переименуй|отключи|включи|create|add|register|rename|disable|enable)\s+(?:(?:нов[^ ]*|a|an|the|new)\s+)?(?:клиент|нод|подключени|хост|аккаунт|групп|пакет|исходящ|профил|user|client|node|host|listener|inbound|account|group|bundle|outbound|profile)`)

func wantsRoutingSaveOnly(goal string) bool {
	return routeExplicitSave.MatchString(goal) && assistantRoutingNoApply.MatchString(goal) && !routeNoSave.MatchString(goal)
}

func saveRoutingWithoutRuntime(goal string, steps []AssistantStep) bool {
	if len(steps) == 0 || !wantsRoutingSaveOnly(goal) {
		return false
	}
	for _, s := range steps {
		if s.Tool != "add_routing_rule" || s.Apply {
			return false
		}
	}
	return true
}

func routedWriteGoal(goal string) bool {
	q := strings.ToLower(goal)
	if assistantReadOnly.MatchString(q) || assistantFormHelp.MatchString(q) || routeNoSave.MatchString(q) || routeOtherAction.MatchString(q) {
		return false
	}
	if assistantDraftOnly.MatchString(q) && !wantsRoutingSaveOnly(q) {
		return false
	}
	return assistantRoutingWrite.MatchString(q) && (strings.Contains(q, "правил") || strings.Contains(q, "rule"))
}

func assistantRoutingQuestion(q string) bool {
	return assistantRoutingTopic.MatchString(q) && assistantRoutingShow.MatchString(q) && !assistantRoutingWrite.MatchString(q) && !assistantOpenForm.MatchString(q) && !assistantExplicitPage.MatchString(q)
}
func assistantRoutingPlanCheck(v *assistantRoutingData, goal string, step AssistantStep) error {
	if v == nil || step.ProfileID != v.ProfileID || v.ProfileID == 0 && step.RoutingScope != "template" || v.ProfileID > 0 && step.RoutingScope != "profile" {
		return errors.New("Read the explicitly selected routing configuration with routing_lookup first")
	}
	if v.Script {
		return errors.New("This configuration uses a routing script, incompatible with routing rules")
	}
	if step.OutboundTag != "" && !slices.Contains(v.Outbounds, step.OutboundTag) || step.BalancerTag != "" && !slices.Contains(v.Balancers, step.BalancerTag) {
		return errors.New("Select a traffic tag from the observed profile. If there is no suitable tag, clarify the destination")
	}
	if !routingIntentGrounded(v, goal, step) {
		return errors.New("Use matches from the operator's request and a destination they specified. For a broad request ask clarify with field routing")
	}
	if step.Apply && (!assistantRoutingApply.MatchString(goal) || assistantRoutingNoApply.MatchString(goal)) {
		return errors.New("The operator did not request live application. Propose save only")
	}
	return nil
}

var assistantRoutePermit = regexp.MustCompile(`(?i)не\s+(?:за)?блокир|разреш|пропуст|\b(?:unblock|allow|permit)\b|do not block|don.t block`)

var routeSensitiveTag = regexp.MustCompile(`(?i)^(?:eyJ[a-z0-9_-]+\.|sk-|ghp_|github_pat_|AKIA[0-9A-Z]{16}|[0-9a-f]{32,}|[0-9a-f]{8}-(?:[0-9a-f]{4}-){3}[0-9a-f]{12})`)

func visibleRoutingTag(s string) bool {
	return assistantRoutingTag.MatchString(s) && !routeSensitiveTag.MatchString(s)
}

func routingIntentGrounded(v *assistantRoutingData, goal string, step AssistantStep) bool {
	q := strings.ToLower(goal)
	if assistantReadOnly.MatchString(q) || strings.HasPrefix(q, "как ") || strings.HasPrefix(q, "how ") {
		return false
	}
	alias := func(name string) bool {
		if assistantMentionsName(q, name) {
			return true
		}
		switch strings.ToLower(name) {
		case "bittorrent":
			return strings.Contains(q, "торрент") || strings.Contains(q, "torrent")
		case "ru":
			return strings.Contains(q, "росси") || strings.Contains(q, "российск") || strings.Contains(q, "russia")
		case "private":
			return strings.Contains(q, "частн") || strings.Contains(q, "локальн") || strings.Contains(q, "private")
		default:
			return false
		}
	}
	for _, family := range [][]string{step.Domains, step.IPs, step.Protocols} {
		for _, term := range family {
			prefix, base, ok := strings.Cut(term, ":")
			if ok && slices.Contains([]string{"geosite", "geoip", "domain", "full", "keyword"}, prefix) {
				if !alias(base) && !assistantMentionsName(q, term) {
					return false
				}
			} else if !alias(term) {
				return false
			}
		}
	}
	tag := step.OutboundTag
	if tag == "" {
		tag = step.BalancerTag
	}
	if tag == "" {
		return false
	}
	if assistantMentionsName(q, tag) {
		return true
	}
	for _, tags := range [][]string{v.Outbounds, v.Balancers} {
		for _, other := range tags {
			if assistantMentionsName(q, other) {
				return false
			}
		}
	}
	switch v.Protocols[step.OutboundTag] {
	case "blackhole":
		if assistantRoutePermit.MatchString(q) {
			return false
		}
		return strings.Contains(q, "блокир") || strings.Contains(q, "запрет") || strings.Contains(q, "запрещ") || strings.Contains(q, "block") || strings.Contains(q, "deny")
	case "freedom":
		return strings.Contains(q, "напрямую") || strings.Contains(q, "прямой") || strings.Contains(q, "direct")
	default:
		return false
	}
}

// Only the assistant's own routing clarification links two operator messages. A new
// task must not inherit permission to apply an unrelated, older proposal.
func assistantRoutingGoal(history []AssistantMessage) string {
	end := len(history) - 1
	goal := history[end].Content
	for end >= 2 && history[end-1].Role == "assistant" && history[end-2].Role == "user" {
		last := history[end-1].Content
		if last != routingScopeReply("ru").Text && last != routingScopeReply("en").Text && last != routingClarifyReply("ru").Text && last != routingClarifyReply("en").Text {
			break
		}
		previous := history[end-2].Content
		if len(previous)+len(goal) > 4500 {
			break
		}
		goal = previous + "\n" + goal
		end -= 2
	}
	return goal
}
