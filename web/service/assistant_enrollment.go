package service

import (
	"net/netip"
	"net/url"
	"regexp"
	"strconv"
	"strings"
)

// The native wizard accepts these two public fields. It owns the pairing secret,
// performs registration on the operator's click and reports its own result.
type AssistantNodeEnrollment struct {
	Name    string `json:"name,omitempty"`
	Address string `json:"address,omitempty"`
}

var (
	nodeRegistrationCommand = regexp.MustCompile(`(?i)(?:^|[;.!\n]\s*|(?:затем|потом|then)\s+)(?:пожалуйста[, ]+|please\s+)?(?:подключи(?:те)?|зарегистрируй(?:те)?|добавь(?:те)?|register|enroll|connect|add)\s+(?:(?:подготовленную|готовую|новую|удал[её]нную|prepared|existing|new|the|a)\s+)*(?:ноду|узел|воркера|worker\b|node\b)`)
	nodeRegistrationName    = regexp.MustCompile(`(?i)^\s*(?:(?:с\s+именем|под\s+именем|с\s+названием|по\s+имени|имя|named|called|name)\s*[:=]?\s*)?["«“]([\pL\pN ._\-]+)["»”]`)
	// Without quotes, require an explicit name label or a labelled API address.
	nodeRegistrationLabelledName = regexp.MustCompile(`(?i)^\s*(?:с\s+именем|под\s+именем|имя|named|called|name)\s*[:=]?\s+([\pL\pN][\pL\pN _.-]*?)(?:,|;|\s+(?:https?://|по\s+адресу|адрес|API|at\b)|$)`)
	nodeRegistrationBareName     = regexp.MustCompile(`(?i)^\s+([\pL\pN][\pL\pN _.-]*?)(?:,\s*|\s+)(?:по\s+адресу|с\s+адресом|адрес(?:\s+API)?|API(?:\s+(?:адрес|URL|address))?|at)\s*[:=]?\s*https?://`)
	nodeRegistrationAddress      = regexp.MustCompile(`(?i)^\s*[,;:]?\s*(?:(?:по\s+адресу|с\s+адресом|адрес(?:\s+API)?|API(?:\s+(?:адрес|URL|address))?|at|on)\s*[:=]?\s*)?(https?://[^\s,;"«»“”<>]+)`)
	nodeRegistrationHost         = regexp.MustCompile(`^(?:[a-zA-Z0-9](?:[a-zA-Z0-9-]{0,61}[a-zA-Z0-9])?\.)*[a-zA-Z0-9](?:[a-zA-Z0-9-]{0,61}[a-zA-Z0-9])?$`)
)

func assistantPreparedNodeHandoff(userText, lang string) AssistantReply {
	draft := &AssistantNodeEnrollment{}
	reply := AssistantReply{Page: "nodes", NodeEnrollment: draft, Text: assistantText(lang,
		"Проверьте имя и адрес API в мастере добавления ноды и подтвердите регистрацию. Мастер проверит связь с воркером.",
		"Review the name and API address in the Add node wizard and confirm registration. The wizard will check the connection to the worker.")}
	matches := nodeRegistrationCommand.FindAllStringIndex(userText, 2)
	if len(matches) != 1 || provisioningCredentials.MatchString(userText) || assistantNoFill.MatchString(userText) {
		return reply
	}
	tail := userText[matches[0][1]:]
	if m := nodeRegistrationName.FindStringSubmatchIndex(tail); m != nil {
		draft.Name = strings.TrimSpace(tail[m[2]:m[3]])
		tail = tail[m[1]:]
	} else if m := nodeRegistrationLabelledName.FindStringSubmatchIndex(tail); m != nil {
		draft.Name = strings.TrimSpace(tail[m[2]:m[3]])
		tail = tail[m[3]:]
	} else if m := nodeRegistrationBareName.FindStringSubmatchIndex(tail); m != nil {
		name := strings.TrimSpace(tail[m[2]:m[3]])
		// If there is no name, an address label is not a suitable default.
		if direct := nodeRegistrationAddress.FindStringSubmatch(tail); direct == nil {
			draft.Name = name
			tail = tail[m[3]:]
		}
	}
	if len(draft.Name) > 50 {
		draft.Name = ""
	}
	if addr := nodeRegistrationAddress.FindStringSubmatch(tail); addr != nil {
		draft.Address = assistantExplicitNodeURL(strings.TrimSuffix(addr[1], "."))
	}
	return reply
}

func assistantExplicitNodeURL(raw string) string {
	u, err := url.Parse(raw)
	if err != nil || len(raw) > 300 || (u.Scheme != "https" && u.Scheme != "http") || u.User != nil ||
		(u.Path != "" && u.Path != "/") || u.RawQuery != "" || u.ForceQuery || strings.ContainsAny(raw, "#%\\") {
		return ""
	}
	port, err := strconv.Atoi(u.Port())
	if err != nil || port <= 0 || port > 65535 || strconv.Itoa(port) != u.Port() {
		return ""
	}
	host := u.Hostname()
	if ip, e := netip.ParseAddr(host); e == nil {
		if !ip.Unmap().IsGlobalUnicast() || ip.Unmap().IsLoopback() {
			return ""
		}
	} else if len(host) > 253 || !nodeRegistrationHost.MatchString(host) || strings.EqualFold(host, "localhost") ||
		strings.HasSuffix(strings.ToLower(host), ".localhost") || strings.Trim(host, "0123456789.") == "" {
		return ""
	}
	return strings.TrimSuffix(raw, "/")
}

func directPreparedNodeRequest(text string) bool {
	m := nodeRegistrationCommand.FindStringIndex(text)
	return m != nil && m[0] == 0 && !assistantFormHelp.MatchString(text) && !assistantReadOnly.MatchString(text) &&
		!assistantNoOpen.MatchString(text) && !provisioningListener.MatchString(text) && !strings.HasSuffix(strings.TrimSpace(text), "?")
}
