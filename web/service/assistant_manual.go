package service

import (
	"fmt"
	"io/fs"
	"sort"
	"strings"
	"unicode"

	"github.com/konstpic/sharx-code/v2/docs/wiki"
)

// Resolve topics to the actual published chapter. Return the matching passage verbatim so
// a how-to cannot be mistaken for an action the assistant has already executed.
var assistantChapters = map[string]int{
	"dashboard": 3, "diagnostics": 3, "network-map": 5, "api-docs": 3, "db-inspector": 12, "nodes/mesh": 5, "inbounds": 4, "nodes": 5, "nodes/geography": 5, "nodes/statistics": 5,
	"hosts": 6, "clients": 7, "clients/statistics": 7, "groups": 8, "sub": 9,
	"outbounds": 10, "xray": 10, "xray/geo": 10, "xray-core-config-profiles": 10,
	"settings/general": 12, "settings/subscription": 12, "settings/grafana": 12, "settings/telegram": 12,
	"settings/security": 15, "access": 15, "bundles": 13, "nodes/balancers": 14,
}

func assistantManual(lang, page, query string) (string, error) {
	chapter, ok := assistantChapters[page]
	if !ok {
		return "", fmt.Errorf("No guide for this page")
	}
	paths, err := fs.Glob(wiki.Chapters, fmt.Sprintf("%s/%02d-*.md", assistantText(lang, "ru", "en"), chapter))
	if err != nil || len(paths) != 1 {
		return "", fmt.Errorf("Guide unavailable")
	}
	b, _ := wiki.Chapters.ReadFile(paths[0])
	lines := strings.Split(string(b), "\n")
	type passage struct {
		title, content string
		score          int
	}
	var parts []passage
	heading := strings.TrimPrefix(lines[0], "# ")
	for _, line := range lines[1:] {
		if strings.HasPrefix(line, "##") {
			heading = strings.TrimLeft(line, "# ")
			continue
		}
		if line == "" || strings.HasPrefix(line, "[") || strings.HasPrefix(line, ">") || line == "---" || strings.HasPrefix(line, "|-") {
			continue
		}
		if len(parts) == 0 || parts[len(parts)-1].title != heading {
			parts = append(parts, passage{title: heading})
		}
		p := &parts[len(parts)-1]
		if len([]rune(p.content)) < 1300 {
			p.content += line + "\n"
		}
	}
	if len(parts) == 0 {
		return "", fmt.Errorf("Empty guide")
	}
	for _, word := range strings.FieldsFunc(strings.ToLower(query), func(r rune) bool { return !unicode.IsLetter(r) && !unicode.IsNumber(r) }) {
		r := []rune(word)
		if len(r) < 3 {
			continue
		}
		if len(r) > 6 {
			word = string(r[:len(r)-2])
		}
		for i := range parts {
			if strings.Contains(strings.ToLower(parts[i].title), word) {
				parts[i].score += 5
			}
			if strings.Contains(strings.ToLower(parts[i].content), word) {
				parts[i].score++
			}
		}
	}
	sort.SliceStable(parts, func(i, j int) bool { return parts[i].score > parts[j].score })
	content := []rune(strings.TrimSpace(parts[0].content))
	if len(content) > 1300 {
		content = append(content[:1299], '…')
	}
	return assistantText(lang, "Руководство SharX · ", "SharX guide · ") + parts[0].title + "\n" + string(content), nil
}
