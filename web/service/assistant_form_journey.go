package service

import (
	"regexp"
	"slices"
	"strings"
	"unicode"
)

// Dock continuations carry the original operator request and a trace of actual browser
// steps. Keep the trace separate from instructions, field labels and literal draft values.
func assistantBrowserGoal(message string) (goal, trace string) {
	if !strings.HasPrefix(message, "Continue the original request from the current screen.") && !strings.HasPrefix(message, "Only verify from current panel data.") {
		return message, ""
	}
	_, body, ok := strings.Cut(message, "\nOriginal request: ")
	if !ok {
		return message, ""
	}
	goal, trace, ok = strings.Cut(body, "\nBrowser steps: ")
	if !ok {
		return message, ""
	}
	return goal, trace
}

var assistantFormTopic = regexp.MustCompile(`(?i)форм[а-я]*|диалог|редактор|\b(?:form|dialog|editor|wizard)\b`)
var assistantNoOpen = regexp.MustCompile(`(?i)(?:не\s+(?:(?:надо|нужно|стоит)\s+)?откр(?:ыв|ыть|ой)|не\s+откро|без\s+открытия|(?:do not|don['’]t|never)\s+open|without opening)`)
var assistantNoFill = regexp.MustCompile(`(?i)(?:не\s+(?:(?:надо|нужно|стоит)\s+)?(?:заполн|заполня|ввод|встав|впис)|без\s+заполнения|(?:do not|don['’]t|never)\s+(?:fill|enter|type|edit)|without filling)`)
var assistantFormHelp = regexp.MustCompile(`(?i)(?:^\s*(?:как|где|зачем|почему|какая кнопка|можно ли|how|where|why|which button|can I)\s|(?:объясни(?:ть|те)?|расскажи(?:те)?|подскажи(?:те)?|покажи(?:те)?|скажи(?:те)?)[, ]+(?:пожалуйста[, ]+)?(?:как|где)\s|(?:explain|tell me|show me)\s+(?:how|where|why)\s)`)

func nativeFormInformation(goal string, s AssistantScreen, lang string) (AssistantReply, bool) {
	if !assistantFormTopic.MatchString(goal) {
		return AssistantReply{}, false
	}
	question := assistantFormHelp.MatchString(goal)
	if !question && !assistantNoOpen.MatchString(goal) && !(assistantNoFill.MatchString(goal) && !assistantOpenForm.MatchString(goal)) {
		return AssistantReply{}, false
	}
	if !question {
		return AssistantReply{Text: assistantText(lang, "Оставляю форму как есть.", "Leaving the form as it is.")}, true
	}
	need := nativeFormWords(goal)
	var matches []string
	for _, c := range s.Controls {
		kind, label, _ := strings.Cut(c, " · ")
		if (kind == "open-create" || kind == "open-edit") && nativeFormOverlap(need, label) > 0 {
			matches = append(matches, label)
		}
	}
	if len(matches) == 1 {
		return AssistantReply{Text: assistantText(lang, "В разделе «", "In “") + assistantPageName(lang, s.Page) + assistantText(lang, "» форму открывает кнопка «", "” open the form with “") + matches[0] + assistantText(lang, "».", "”.")}, true
	}
	return AssistantReply{}, false
}

var nativeUIAction = regexp.MustCompile(`(?i)(?:открой|открыть|перейди|заполни|введи|нажми|выбери|создай|добавь|отредактируй|\b(?:open|visit|fill|enter|click|select|create|add|edit)\b)`)

func nativeDraftControl(c string) bool {
	kind, _, _ := strings.Cut(c, " · ")
	return slices.Contains([]string{"open-create", "open-edit", "dismiss-intro", "field", "select", "toggle"}, kind)
}

var assistantIntroTopic = regexp.MustCompile(`(?i)обучени|подсказк|экскурси|справк|онбординг|(?:^|\W)(?:tour|intro|onboarding|tutorial|walkthrough|help)(?:$|\W)`)
var assistantFieldCommand = regexp.MustCompile(`(?i)(?:заполни(?:те|ть)?|задай(?:те)?|укажи(?:те)?|выставь|fill|set)\s+(?:(?:пол[ея]|the|field)\s+)*([^\n,;=]{1,80}?)\s*(?:\s+(?:значением|значение|равным|в значение|со значением|to|with(?: the value)?|value)\s*|\s*=\s*)(.+)$`)
var assistantIntoField = regexp.MustCompile(`(?i)(?:в\s+пол[ея]|into\s+(?:the\s+)?field)\s+([^\n,;=]{1,80}?)\s+(?:введи(?:те)?|впиши(?:те)?|укажи(?:те)?|поставь|enter|type)\s+(.+)$`)
var assistantSafeDraft = regexp.MustCompile(`^[\pL\pN _.,'’:/@+()-]{1,120}$`)
var assistantFormTail = regexp.MustCompile(`(?i)[,;.]?\s+(?:чтобы|(?:и|затем|потом|and|then)\s+(?:заполни|введи|сохран|созда|выбери|отправ|укажи|задай|fill|save|set|submit|choose)|so (?:that |I |we ))`)

func nativeFormWords(s string) []string {
	words := strings.FieldsFunc(strings.ToLower(s), func(r rune) bool { return !unicode.IsLetter(r) && !unicode.IsDigit(r) })
	var stems []string
	for _, w := range words {
		ru := []rune(w)
		if len(ru) < 3 {
			continue
		}
		if unicode.In(ru[0], unicode.Cyrillic) {
			if len(ru) > 3 && strings.ContainsRune("ыиауеюя", ru[len(ru)-1]) {
				ru = ru[:len(ru)-1]
			}
			w = string(ru[:min(5, len(ru))])
		} else {
			w = strings.TrimSuffix(w, "s")
		}
		if slices.Contains([]string{"форм", "form", "field", "пол", "the", "and", "для", "open", "show", "добав", "откро", "созда", "нов", "новог", "новой", "add", "create", "edit", "новую", "редак", "измен", "editor", "dialog", "покаж", "масте", "окно"}, w) {
			continue
		}
		if w == "имя" || w == "назва" || w == "name" || w == "имен" {
			w = "name"
		}
		if !slices.Contains(stems, w) {
			stems = append(stems, w)
		}
	}
	return stems
}
func nativeFormOverlap(need []string, text string) int {
	score := 0
	for _, w := range nativeFormWords(text) {
		if slices.Contains(need, w) {
			score++
		}
	}
	return score
}

func explicitDraftField(goal string) (field, value string, ok bool) {
	text := goal
	if loc := assistantDraftOnly.FindStringIndex(text); loc != nil {
		text = strings.TrimRight(strings.TrimSpace(text[:loc[0]]), ".,;! ")
	}
	for _, re := range []*regexp.Regexp{assistantFieldCommand, assistantIntoField} {
		m := re.FindStringSubmatch(text)
		if m == nil {
			continue
		}
		field = strings.Trim(strings.TrimSpace(m[1]), `«»“”"`)
		value = strings.TrimSpace(m[2])
		for _, quotes := range [][2]string{{"«", "»"}, {`"`, `"`}, {"“", "”"}, {"'", "'"}} {
			if strings.HasPrefix(value, quotes[0]) && strings.HasSuffix(value, quotes[1]) && len(value) >= len(quotes[0])+len(quotes[1]) {
				value = value[len(quotes[0]) : len(value)-len(quotes[1])]
				break
			}
		}
		if len(nativeFormWords(field)) > 0 && assistantSafeDraft.MatchString(value) && !assistantMoreFormActions.MatchString(value) {
			return field, value, true
		}
	}
	return "", "", false
}

func formControlReply(s AssistantScreen, id int, value, lang string) AssistantReply {
	return AssistantReply{Control: id, Value: value, Text: assistantText(lang, "Следующее действие", "Next action") + " · " + assistantControlLabel(s.Controls[id-1])}
}

// Resolve only grounded UI operations. An unrelated modal, duplicate opener or ambiguous
// field must never silently redirect an edit to another object, page, or form.
func assistantNativeFormReply(goal, trace string, s AssistantScreen, lang string) (AssistantReply, bool) {
	if r, done := nativeFormInformation(goal, s, lang); done {
		return r, true
	}
	if assistantFormTopic.MatchString(goal) && assistantFormHelp.MatchString(goal) {
		return AssistantReply{}, false
	}
	if s.Page == "" {
		return AssistantReply{}, false
	}
	if (assistantOpenForm.MatchString(goal) || nativeUIAction.MatchString(goal)) && !assistantIntroTopic.MatchString(goal) && !assistantStateQuestion.MatchString(goal) {
		intro := 0
		for i, c := range s.Controls {
			if strings.HasPrefix(c, "dismiss-intro · ") {
				if intro != 0 {
					return AssistantReply{}, false
				}
				intro = i + 1
			}
		}
		if intro > 0 {
			return formControlReply(s, intro, "", lang), true
		}
	}
	if !assistantOpenForm.MatchString(goal) {
		return AssistantReply{}, false
	}
	head := goal
	if at := assistantFormTail.FindStringIndex(head); at != nil {
		head = head[:at[0]]
	}
	need := nativeFormWords(head)
	prefix := "open-create · "
	if assistantEditForm.MatchString(head) {
		prefix = "open-edit · "
	} else if !assistantCreateForm.MatchString(head) {
		return AssistantReply{}, false
	}
	pageScore := func(page string) int {
		labels := panelPageNames[page]
		return max(nativeFormOverlap(need, labels[0]), nativeFormOverlap(need, labels[1]))
	}
	field, value, explicit := explicitDraftField(goal)
	if s.Dialog != "" {
		matched := nativeFormOverlap(need, s.Dialog) > 0 && (assistantCreateForm.MatchString(s.Dialog) || assistantEditForm.MatchString(s.Dialog) || strings.HasPrefix(strings.ToLower(s.Dialog), "добавить") || strings.HasPrefix(strings.ToLower(s.Dialog), "нов"))
		if !matched {
			matched = trace == s.Dialog || strings.HasSuffix(trace, " → "+s.Dialog) || strings.HasSuffix(trace, " / "+s.Dialog)
		}
		if !matched {
			return AssistantReply{}, false
		}
		if assistantNoFill.MatchString(goal) || !assistantMoreFormActions.MatchString(goal) && !explicit {
			return AssistantReply{Text: assistantText(lang, "Открыта форма", "Opened form") + " · " + s.Dialog}, true
		}
		if !explicit || !assistantDraftOnly.MatchString(goal) {
			return AssistantReply{}, false
		}
		words := nativeFormWords(field)
		id := 0
		score := 0
		for i, c := range s.Controls {
			if !strings.HasPrefix(c, "field · ") {
				continue
			}
			label, _, _ := strings.Cut(assistantControlLabel(c), " · ")
			rank := nativeFormOverlap(words, label)
			if rank <= 0 {
				continue
			}
			if rank == score {
				id = 0
			} else if rank > score {
				id = i + 1
				score = rank
			}
		}
		if id == 0 {
			return AssistantReply{}, false
		}
		if trace != "" && (s.VerifiedControl == id || slices.Contains(s.VerifiedControls, id)) {
			return AssistantReply{Text: assistantText(lang, "Проверено поле черновика", "Verified draft field") + " · " + assistantControlLabel(s.Controls[id-1])}, true
		}
		if observed, ok := s.observed(id); ok && observed.Value != nil && *observed.Value == value {
			return AssistantReply{Text: assistantText(lang, "В открытом черновике", "In the open draft") + " · " + assistantControlLabel(s.Controls[id-1]) + " = " + value}, true
		}
		if trace != "" {
			label, _, _ := strings.Cut(assistantControlLabel(s.Controls[id-1]), " · ")
			if strings.HasSuffix(trace, " → "+label) || strings.HasSuffix(trace, " / "+label) || trace == label {
				if observed, ok := s.observed(id); ok && observed.Value != nil {
					return AssistantReply{Text: assistantText(lang, "Интерфейс показывает другое значение в черновике", "The draft shows a different value") + " · " + label + " = " + observed.detail(lang)}, true
				}
				return AssistantReply{Text: assistantText(lang, "Черновик открыт. Интерфейс не передал значение для проверки", "The draft is open. The field value is unavailable for verification") + " · " + label}, true
			}
		}
		return formControlReply(s, id, value, lang), true
	}
	pages := s.Pages
	if len(pages) == 0 {
		pages = panelPages
	}
	best := 0
	candidate := ""
	for _, p := range pages {
		score := pageScore(p)
		if score > best {
			best, candidate = score, p
		} else if score == best && p != candidate {
			candidate = ""
		}
	}
	if best > pageScore(s.Page) && candidate != "" {
		return AssistantReply{Page: candidate, Inspect: true, Text: assistantPageName(lang, candidate)}, true
	}
	var opener int
	for i, c := range s.Controls {
		if !strings.HasPrefix(c, prefix) || nativeFormOverlap(need, assistantControlLabel(c)) == 0 {
			continue
		}
		if opener != 0 {
			return AssistantReply{}, false
		}
		opener = i + 1
	}
	if opener != 0 {
		return formControlReply(s, opener, "", lang), true
	}
	return AssistantReply{}, false
}
