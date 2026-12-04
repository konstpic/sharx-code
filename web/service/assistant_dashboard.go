package service

import (
	"context"
	"regexp"
	"slices"
)

// Geometry is resolved by the native board editor, which owns grid constraints and live tile labels.
type AssistantDashboardCommand struct {
	Action   string `json:"action"`
	Name     string `json:"name,omitempty"`
	Board    string `json:"board,omitempty"`
	Template string `json:"template,omitempty"`
	Tile     string `json:"tile,omitempty"`
	X        *int   `json:"x,omitempty"`
	Y        *int   `json:"y,omitempty"`
	W        *int   `json:"w,omitempty"`
	H        *int   `json:"h,omitempty"`
}

func (c *AssistantDashboardCommand) valid() bool {
	return c != nil && len([]rune(c.Board)) <= 60 && len(c.Tile) <= 256 && len([]rune(c.Name)) <= 60 && slices.Contains([]string{"list", "create", "rename", "duplicate", "switch", "arrange", "move", "resize"}, c.Action) && slices.Contains([]string{"", "monitoring", "network", "minimal", "nodes", "balancers", "classic", "v271"}, c.Template)
}

const assistantDashboardInstructions = `For the existing panel dashboard builder use kind dashboard with dashboard:{action,board?,name?,template?,tile?,x?,y?,w?,h?}. Actions list (boards and tile names), create (new board, exact requested name, optional template monitoring|network|minimal|nodes|balancers|classic|v271), rename or duplicate (name=new exact name, board=existing source), switch, arrange (auto-pack existing tiles), move and resize. Board omitted means current board for edits. Use exact user tile name; column x and row y are zero based. Size w,h are grid cells in a 12-column dashboard. List when asked what exists. Use ordinary screen tools for other edits. Never propose a write for read-only questions.`

var boardTopic = regexp.MustCompile(`(?i)дашборд|dashboard|плитк|\btile(s)?\b`)
var boardAction = regexp.MustCompile(`(?i)создай|создать|переимен|дублируй|скопируй|переключ|упорядоч|расстав|разлож|перемест|передвин|размер|перечисл|раскладк|\b(create|duplicate|rename|copy|switch|arrange|layout|move|resize|list)\b`)

func dashboardIntent(goal string, screen AssistantScreen) bool {
	return boardTopic.MatchString(goal) && boardAction.MatchString(goal) && !assistantFormHelp.MatchString(goal) && !assistantFormTopic.MatchString(goal) && slices.Contains(screen.Pages, "dashboard")
}

func dashboardCommandSchema() map[string]any {
	text := map[string]string{"type": "string"}
	number := map[string]any{"type": "integer", "minimum": 0}
	properties := map[string]any{
		"action":   map[string]any{"type": "string", "enum": []string{"list", "create", "rename", "duplicate", "switch", "arrange", "move", "resize"}},
		"template": map[string]any{"type": "string", "enum": []string{"monitoring", "network", "minimal", "nodes", "balancers", "classic", "v271"}},
		"board":    text, "name": text, "tile": text, "x": number, "y": number, "w": number, "h": number,
	}
	return map[string]any{"type": "object", "properties": properties, "required": []string{"action"}, "additionalProperties": false}
}

func dashboardDecision(ctx context.Context, endpoint assistantEndpoint, goal, lang string) (AssistantReply, bool, error) {
	schema := map[string]any{"type": "object", "properties": map[string]any{"kind": map[string]any{"type": "string", "enum": []string{"dashboard", "outside"}}, "dashboard": dashboardCommandSchema()}, "required": []string{"kind"}, "additionalProperties": false}
	d, err := assistantDecideSchema(ctx, endpoint, []AssistantMessage{{"system", assistantDashboardInstructions + " Return exactly one JSON decision. For compound or unsupported tasks use outside. Never invent a board or tile name. /no_think"}, {"user", goal}}, 180, "sharx_dashboard", schema, true)
	if err != nil {
		return AssistantReply{}, true, err
	}
	if d.Kind != "dashboard" || !d.Dashboard.valid() {
		return AssistantReply{}, false, nil
	}
	if d.Dashboard.Action != "list" && (assistantReadOnly.MatchString(goal) || assistantDraftOnly.MatchString(goal)) {
		return AssistantReply{Text: assistantText(lang, "Изменения не применены.", "No changes applied.")}, true, nil
	}
	return AssistantReply{Dashboard: d.Dashboard}, true, nil
}
