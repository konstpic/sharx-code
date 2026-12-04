package service

import (
	"encoding/json"
	"regexp"
	"strings"

	"github.com/konstpic/sharx-code/v2/database/model"
	"gorm.io/gorm"
)

var incidentProtocolNames = []struct {
	protocol model.Protocol
	name     *regexp.Regexp
}{
	{model.Telemt, regexp.MustCompile(`(?i)\b(?:telemt|mtproto|mtproxy)\b|телемт`)},
	{model.AmneziaWG, regexp.MustCompile(`(?i)\b(?:amnezia(?:[ -]?wg)?|awg)\b|амнези[яию]`)},
	{model.WireGuard, regexp.MustCompile(`(?i)\b(?:wire[ -]?guard|wg)\b|вайр?г[ау]ард|вайргар[дт]|ваергар[дт]`)},
	{model.VLESS, regexp.MustCompile(`(?i)\bvless\b|влесс`)},
}
var incidentXHTTP = regexp.MustCompile(`(?i)\b(?:xhttp|splithttp)\b|икс[ -]?хттп`)
var incidentPeerQuestion = regexp.MustCompile(`(?i)(?:когда|покажи|како[йев]|был ли|сколько|что с|show|when|how much).{0,80}(?:handshake|рукопожат|\bmtu\b|сч[её]тчик|байт|peer stats|peer counters)`)
var incidentCreate = regexp.MustCompile(`(?i)(?:создай|создать|добавь|разверни|назначь|create|provision|deploy)\s`)
var incidentProtocolCheck = regexp.MustCompile(`(?i)(?:скачивается|скачиваются|загружается|переда[её]тся|передаются|проходит|проходят|работает) ли|можно ли скачать|can (?:i|we|you) download|не (?:работа|подключ|загружа|открыва|доход)|нет (?:связи|трафика|рукопожатия)|проверь(?:те)? (?:туннель|передачу|связь|доступность|соединение|wireguard|amneziawg|awg|xhttp|telemt|вайргард|амнези|телемт)|диагностик|cannot connect|doesn.t work|no (?:traffic|handshake)|diagnose|test (?:the )?(?:tunnel|connection)`)

type incidentScope struct {
	protocols []model.Protocol
	xhttp     bool
}

func incidentProtocolScope(goal string) incidentScope {
	s := incidentScope{xhttp: incidentXHTTP.MatchString(goal)}
	for _, p := range incidentProtocolNames {
		if p.name.MatchString(goal) {
			s.protocols = append(s.protocols, p.protocol)
			goal = p.name.ReplaceAllString(goal, " ")
		}
	}
	return s
}
func (s incidentScope) asksForPeerStats(goal string) bool {
	for _, p := range s.protocols {
		if p == model.WireGuard || p == model.AmneziaWG {
			return incidentPeerQuestion.MatchString(goal)
		}
	}
	return false
}
func xhttpStream(raw string) bool {
	var stream struct{ Network string }
	if json.Unmarshal([]byte(raw), &stream) != nil {
		return false
	}
	return strings.EqualFold(stream.Network, "xhttp") || strings.EqualFold(stream.Network, "splithttp")
}
func (s incidentScope) restrict(q *gorm.DB) *gorm.DB {
	if !s.xhttp {
		if len(s.protocols) > 0 {
			return q.Where("i.protocol IN ?", s.protocols)
		}
		return q
	}
	// Inventory may contain legacy text or malformed JSON. Prefilter by name and
	// inspect the top-level transport in Go before selecting an inbound.
	rows, err := q.Session(&gorm.Session{}).Select("i.id,i.stream_settings").Where("lower(i.stream_settings) LIKE '%http%'").Rows()
	if err != nil {
		q.AddError(err)
		return q
	}
	defer rows.Close()
	var ids []int
	for rows.Next() {
		var id int
		var settings string
		if err := rows.Scan(&id, &settings); err != nil {
			q.AddError(err)
			return q
		}
		if xhttpStream(settings) {
			ids = append(ids, id)
		}
	}
	if err := rows.Err(); err != nil {
		q.AddError(err)
		return q
	}
	var others []model.Protocol
	for _, proto := range s.protocols {
		if proto != model.VLESS {
			others = append(others, proto)
		}
	}
	if len(others) > 0 {
		return q.Where("(i.protocol IN ? OR i.id IN ?)", others, ids)
	}
	if len(s.protocols) > 0 {
		return q.Where("i.protocol IN ? AND i.id IN ?", s.protocols, ids)
	}
	return q.Where("i.id IN ?", ids)
}
