package service

import (
	"errors"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/google/uuid"
)

type AssistantQuestion struct {
	ID    string `json:"id"`
	Field string `json:"field"`
	Label string `json:"label"`
}
type assistantAnswer struct{ field, value string }
type assistantConversation struct {
	goal    string
	answers []assistantAnswer
}
type assistantPendingQuestion struct {
	task         assistantConversation
	field        string
	actor, owner int
	expires      time.Time
}

func askAssistant(field, label string) AssistantReply {
	return AssistantReply{Text: label, Question: &AssistantQuestion{Field: field, Label: label}}
}
func (q assistantConversation) answer(field string) string {
	for i := len(q.answers) - 1; i >= 0; i-- {
		if q.answers[i].field == field {
			return q.answers[i].value
		}
	}
	return ""
}
func (q assistantConversation) add(field, value string) assistantConversation {
	q.answers = slices.Clone(q.answers)
	for i, a := range q.answers {
		if a.field == field {
			q.answers[i].value = value
			return q
		}
	}
	if len(q.answers) < 12 {
		q.answers = append(q.answers, assistantAnswer{field: field, value: value})
	}
	return q
}
func (q assistantConversation) text() string {
	if len(q.answers) == 0 {
		return q.goal
	}
	var b strings.Builder
	b.WriteString(q.goal)
	b.WriteString("\nOperator clarification answers, in order:")
	for _, a := range q.answers {
		b.WriteByte('\n')
		b.WriteString(a.field)
		b.WriteString(" = ")
		b.WriteString(a.value)
	}
	return b.String()
}

var assistantCancelAnswer = regexp.MustCompile(`(?i)^\s*(?:отмен[аи]|отмени(?:\s+задачу)?|не продолжай|стоп|cancel|never mind|stop)[.! ]*$`)

func (a *Assistant) bindQuestion(actor, owner int, state assistantConversation, r *AssistantReply) {
	if r.Question == nil {
		return
	}
	if len(state.goal) > 12<<10 || provisioningCredentials.MatchString(state.text()) {
		r.Question = nil
		return
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	now := time.Now()
	for id, q := range a.questions {
		if now.After(q.expires) {
			delete(a.questions, id)
		}
	}
	if a.questions == nil {
		a.questions = map[string]assistantPendingQuestion{}
	}
	if len(a.questions) >= 128 {
		var oldest string
		var exp time.Time
		for k, q := range a.questions {
			if oldest == "" || q.expires.Before(exp) {
				oldest = k
				exp = q.expires
			}
		}
		delete(a.questions, oldest)
	}
	id := uuid.NewString()
	r.Question.ID = id
	if r.Question.Label == "" {
		r.Question.Label = r.Text
	}
	a.questions[id] = assistantPendingQuestion{task: state, field: r.Question.Field, actor: actor, owner: owner, expires: now.Add(30 * time.Minute)}
}

var legacyNameQuestion = regexp.MustCompile(`(?i)какое имя присвоить новому объекту|what name should the new object have|как назвать (?:новое )?подключение|what name should (?:the|this) (?:new )?(?:listener|inbound) have`)
var legacyPortQuestion = regexp.MustCompile(`(?i)какой TCP-порт использовать|which TCP port should I use`)
var legacyNodeQuestion = regexp.MustCompile(`(?i)какую (?:из зарегистрированных )?ноду|which (?:registered )?(?:worker|node) should`)

func (a *Assistant) taskForChat(actor, owner int, history []AssistantMessage, s AssistantScreen, previous string) (assistantConversation, error) {
	latest, _ := assistantBrowserGoal(history[len(history)-1].Content)
	plain := assistantConversation{goal: latest}
	if s.QuestionID != "" {
		a.mu.Lock()
		record, ok := a.questions[s.QuestionID]
		a.mu.Unlock()
		if !ok || record.actor != actor || record.owner != owner || time.Now().After(record.expires) {
			return plain, errors.New("This question has expired. Repeat the original request")
		}
		if len(latest) > 700 {
			return plain, errors.New("Provide a short answer to this question")
		}
		return record.task.add(record.field, latest), nil
	}
	if previous != "" && provisioningContinue.MatchString(latest) {
		a.mu.Lock()
		p := a.plans[previous]
		if p != nil && p.actor == actor && p.owner == owner && time.Now().Before(p.expires) && p.continuation.goal != "" {
			task := p.continuation
			a.mu.Unlock()
			return task, nil
		}
		a.mu.Unlock()
	}
	// Older Dock versions sent only chat lines. Recover a compact typed request across
	// UI trace lines, but only attach a brief answer to an identifiable question.
	var current assistantConversation
	pending := ""
	lastReply := ""
	applied := false
	for _, m := range history {
		if m.Role == "assistant" {
			if current.goal != "" {
				switch {
				case legacyNameQuestion.MatchString(m.Content):
					pending = "inboundName"
				case legacyPortQuestion.MatchString(m.Content):
					pending = "port"
				case legacyNodeQuestion.MatchString(m.Content):
					pending = "node"
				}
			}
			continue
		}
		goal, trace := assistantBrowserGoal(m.Content)
		if trace != "" && goal == lastReply && applied {
			continue
		}
		if assistantProvisioningGoal([]AssistantMessage{{"user", goal}}, AssistantScreen{}) != "" {
			if goal != current.goal {
				current = assistantConversation{goal: goal}
				pending = ""
				applied = false
			}
			continue
		}
		if pending != "" && len(goal) <= 300 && !provisioningVerb.MatchString(goal) && !assistantStateQuestion.MatchString(goal) && !assistantCancelAnswer.MatchString(goal) {
			current = current.add(pending, goal)
			pending = ""
			lastReply = goal
			applied = true
			continue
		}
		if goal != lastReply {
			current = assistantConversation{}
			pending = ""
			applied = false
		}
	}
	if applied && current.goal != "" {
		return current, nil
	}
	return plain, nil
}
