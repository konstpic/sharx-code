package service

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/netip"
	"regexp"
	"slices"
	"strings"
	"unicode"

	"github.com/konstpic/sharx-code/v2/database"
	"github.com/konstpic/sharx-code/v2/database/model"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

type assistantRouteRule struct {
	Type      string   `json:"type"`
	Domains   []string `json:"domain,omitempty"`
	IPs       []string `json:"ip,omitempty"`
	Protocols []string `json:"protocol,omitempty"`
	Outbound  string   `json:"outboundTag,omitempty"`
	Balancer  string   `json:"balancerTag,omitempty"`
	Tag       string   `json:"ruleTag,omitempty"`
}

var routeGeoName = regexp.MustCompile(`^[a-zA-Z0-9_-]+(?:@[a-zA-Z0-9_-]+)*$`)

func validRouteDomain(value string) bool {
	prefix, pattern, ok := strings.Cut(value, ":")
	if !ok {
		return len(value) <= 253 && assistantDomain.MatchString(value)
	}
	switch prefix {
	case "full", "domain":
		return len(pattern) <= 253 && assistantDomain.MatchString(pattern)
	case "keyword":
		return pattern != "" && !strings.ContainsAny(pattern, " /:\\")
	case "geosite":
		return routeGeoName.MatchString(pattern)
	case "regexp":
		_, err := regexp.Compile(pattern)
		return pattern != "" && err == nil
	}
	return false
}

func validRouteIP(value string) bool {
	if code, ok := strings.CutPrefix(value, "geoip:"); ok {
		return routeGeoName.MatchString(strings.TrimPrefix(code, "!")) && !strings.Contains(code, "@")
	}
	if a, err := netip.ParseAddr(value); err == nil {
		return a.Zone() == ""
	}
	prefix, err := netip.ParsePrefix(value)
	return err == nil && prefix == prefix.Masked()
}

func routeTerms(values []string, name string, valid func(string) bool) ([]string, error) {
	out := slices.Clone(values)
	for _, v := range out {
		if len(v) == 0 || len(v) > 256 || strings.TrimSpace(v) != v || strings.IndexFunc(v, unicode.IsControl) >= 0 || !valid(v) {
			return nil, fmt.Errorf("Invalid routing %s condition", name)
		}
	}
	slices.Sort(out)
	return slices.Compact(out), nil
}

func requestedRoute(s AssistantStep) (assistantRouteRule, error) {
	r := assistantRouteRule{Type: "field", Outbound: s.OutboundTag, Balancer: s.BalancerTag}
	if (r.Outbound == "") == (r.Balancer == "") {
		return r, errors.New("Choose exactly one routing outboundTag or balancerTag")
	}
	target := r.Outbound + r.Balancer
	if len(target) > 128 || strings.TrimSpace(target) != target || strings.IndexFunc(target, unicode.IsControl) >= 0 {
		return r, errors.New("Invalid routing target tag")
	}
	if n := len(s.Domains) + len(s.IPs) + len(s.Protocols); n < 1 || n > 64 {
		return r, errors.New("Provide 1–64 domain, IP or sniffed protocol conditions")
	}
	var err error
	if r.Domains, err = routeTerms(s.Domains, "domain", validRouteDomain); err != nil {
		return r, err
	}
	if r.IPs, err = routeTerms(s.IPs, "IP", validRouteIP); err != nil {
		return r, err
	}
	r.Protocols, err = routeTerms(s.Protocols, "protocol", func(v string) bool { return slices.Contains([]string{"http", "tls", "quic", "bittorrent"}, v) })
	return r, err
}

func routeConfigSource(s AssistantStep, multi bool) error {
	switch {
	case s.RoutingScope == "template" && s.ProfileID == 0:
		if multi {
			return errors.New("Select a worker profile in multi-node mode")
		}
	case s.RoutingScope == "profile" && s.ProfileID > 0:
		if s.Apply && !multi {
			return errors.New("This profile is not used by standalone Xray; choose save only")
		}
	default:
		return errors.New("Select the standalone template or an existing owned routing profile")
	}
	return nil
}

// Unknown conditions and metadata on an existing rule must not turn it into a match.
func sameRoute(raw json.RawMessage, want assistantRouteRule) (string, bool) {
	var r assistantRouteRule
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&r); err != nil || (r.Type != "" && r.Type != "field") {
		return "", false
	}
	for _, v := range [][]string{r.Domains, r.IPs, r.Protocols} {
		slices.Sort(v)
	}
	return r.Tag, r.Outbound == want.Outbound && r.Balancer == want.Balancer && slices.Equal(slices.Compact(r.Domains), want.Domains) &&
		slices.Equal(slices.Compact(r.IPs), want.IPs) && slices.Equal(slices.Compact(r.Protocols), want.Protocols)
}

type routePatch struct {
	config   string
	revision string
	ruleTag  string
}

// The revision includes the ordered rules and both sets of target definitions. A changed
// target behind the same tag requires a new preview. Only the digest leaves this helper.
func assistantRoutingRevision(raw string) (string, error) {
	var v struct {
		API       struct{ Tag string }
		Outbounds []json.RawMessage
		Routing   struct {
			Rules          []json.RawMessage
			Balancers      []json.RawMessage
			Script         string
			DomainStrategy string
		}
	}
	if err := json.Unmarshal([]byte(raw), &v); err != nil {
		return "", err
	}
	if v.Routing.Rules == nil {
		v.Routing.Rules = []json.RawMessage{}
	}
	b, err := json.Marshal(v)
	if err != nil {
		return "", err
	}
	return coreConfigContentHash(string(b)), nil
}

func insertAssistantRoute(raw string, s AssistantStep) (routePatch, error) {
	result := routePatch{config: raw}
	rule, err := requestedRoute(s)
	if err != nil {
		return result, err
	}
	var root map[string]json.RawMessage
	var meta struct {
		API       struct{ Tag string } `json:"api"`
		Outbounds []struct{ Tag string }
		Routing   struct {
			Script    string
			Balancers []struct{ Tag string }
			Rules     []json.RawMessage
		}
	}
	if json.Unmarshal([]byte(raw), &root) != nil || root == nil || json.Unmarshal([]byte(raw), &meta) != nil {
		return result, errors.New("Invalid stored Xray routing configuration")
	}
	if meta.Routing.Script != "" {
		return result, errors.New("Xray routing scripts cannot be combined with field rules")
	}
	reserved := func(t string) bool { return t != "" && (t == "api" || t == meta.API.Tag) }
	targets, t := meta.Outbounds, rule.Outbound
	if t == "" {
		targets, t = meta.Routing.Balancers, rule.Balancer
	}
	count := 0
	for _, c := range targets {
		if c.Tag == t {
			count++
		}
	}
	if count != 1 || reserved(t) {
		return result, errors.New("Select a unique configured routing target outside the Xray management API")
	}

	rules := meta.Routing.Rules
	i := s.Position - 1
	if i < 0 || i > len(rules) {
		return result, fmt.Errorf("Routing position must be between 1 and %d", len(rules)+1)
	}
	ruleBytes, _ := json.Marshal(rule)
	rule.Tag = "sharx-route-" + coreConfigContentHash(string(ruleBytes))[:20]
	result.revision, err = assistantRoutingRevision(raw)
	if err != nil {
		return result, err
	}
	if s.routingRevision != "" && s.routingRevision != result.revision && s.routingAfterRevision != result.revision {
		return result, errors.New("Routing targets or rules changed after preview; review their current order")
	}
	for pos, rawRule := range rules {
		var ref struct{ OutboundTag, RuleTag string }
		if err := json.Unmarshal(rawRule, &ref); err != nil {
			return result, errors.New("Invalid stored Xray routing rule")
		}
		if reserved(ref.OutboundTag) && pos >= i {
			return result, errors.New("Insert the rule after the management API rule")
		}
		if tag, ok := sameRoute(rawRule, rule); ok {
			if pos != i {
				return result, fmt.Errorf("Equivalent routing rule already exists at position %d", pos+1)
			}
			result.ruleTag = tag
			return result, nil
		}
		if ref.RuleTag == rule.Tag {
			return result, errors.New("A different rule already uses the generated rule tag")
		}
	}
	var routing map[string]json.RawMessage
	if b := root["routing"]; b != nil && json.Unmarshal(b, &routing) != nil {
		return result, errors.New("Invalid stored routing section")
	}
	if routing == nil {
		routing = map[string]json.RawMessage{}
	}
	ruleBytes, _ = json.Marshal(rule)
	rules = slices.Insert(rules, i, json.RawMessage(ruleBytes))
	routing["rules"], _ = json.Marshal(rules)
	root["routing"], _ = json.Marshal(routing)
	saved, err := json.Marshal(root)
	if err != nil {
		return result, err
	}
	result.config = string(saved)
	result.ruleTag = rule.Tag
	return result, (&XraySettingService{}).CheckXrayConfig(result.config)
}

func previewAssistantRouting(owner int, multi bool, s *AssistantStep, raw string) (string, error) {
	if err := routeConfigSource(*s, multi); err != nil {
		return "", err
	}
	if raw == "" {
		if s.ProfileID == 0 {
			var err error
			raw, err = (&SettingService{}).GetXrayConfigTemplate()
			if err != nil {
				return "", err
			}
		} else {
			var p model.XrayCoreConfigProfile
			if err := database.GetDB().Select("config_json").Where("id = ? AND user_id = ?", s.ProfileID, owner).Take(&p).Error; err != nil {
				return "", errors.New("Routing profile is unavailable")
			}
			raw = p.ConfigJson
		}
	}
	result, err := insertAssistantRoute(raw, *s)
	if err != nil {
		return "", err
	}
	s.routingRevision = result.revision
	s.routingAfterRevision, err = assistantRoutingRevision(result.config)
	return result.config, err
}

// The projected config row is read again under lock when the operator approves. Only the
// template value or profile config changes; other sections edited since preview are retained.
func saveAssistantRoute(ctx context.Context, owner int, s AssistantStep) (routePatch, error) {
	return saveAssistantRouteAs(ctx, owner, s, Actor{})
}
func saveAssistantRouteAs(ctx context.Context, owner int, s AssistantStep, actor Actor) (routePatch, error) {
	var result routePatch
	err := database.GetDB().WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		if err := revisionActor(tx, actor, 0); err != nil {
			return err
		}
		locked := tx.Clauses(clause.Locking{Strength: "UPDATE"})
		var source *gorm.DB
		var raw, column string
		if s.ProfileID == 0 {
			var row model.Setting
			if err := locked.Where("key = ?", "xrayTemplateConfig").First(&row).Error; err != nil {
				return err
			}
			raw, column, source = row.Value, "value", tx.Model(&row)
		} else {
			var row model.XrayCoreConfigProfile
			if err := locked.Select("id", "config_json").Where("id = ? AND user_id = ?", s.ProfileID, owner).Take(&row).Error; err != nil {
				return errors.New("Routing profile is unavailable")
			}
			raw, column, source = row.ConfigJson, "config_json", tx.Model(&row)
		}
		var err error
		result, err = insertAssistantRoute(raw, s)
		if err != nil || result.config == raw {
			return err
		}
		return source.Update(column, result.config).Error
	})
	return result, err
}
