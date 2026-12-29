package service

import (
	"bytes"
	"context"
	"crypto/subtle"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"net"
	"net/http"
	"net/http/httptrace"
	"net/netip"
	"net/url"
	"strings"
	"time"

	"github.com/konstpic/sharx-code/v2/database"
	"github.com/konstpic/sharx-code/v2/database/model"
)

const nodeUDPSamples = 8

// NodeUDPSample is an observation at the panel. Nil RTT means no matching reply.
type NodeUDPSample struct {
	Sequence int       `json:"sequence"`
	SentAt   time.Time `json:"sentAt"`
	RTTMs    *float64  `json:"rttMs,omitempty"`
}

type NodeUDPMeasurement struct {
	udpRegisteredKey, udpPeerKey string
	NodeID                       int             `json:"nodeId"`
	StartedAt                    time.Time       `json:"startedAt"`
	Status                       string          `json:"status"`
	Sent                         int             `json:"sent"`
	Received                     int             `json:"received"`
	Unanswered                   int             `json:"unanswered"`
	Late                         int             `json:"late"`
	Duplicates                   int             `json:"duplicates"`
	Lost                         *int            `json:"lost,omitempty"`
	LossPercent                  *float64        `json:"lossPercent,omitempty"`
	MeanRTTVariationMs           *float64        `json:"meanRttVariationMs,omitempty"`
	RTTPairs                     int             `json:"rttPairs"`
	Samples                      []NodeUDPSample `json:"samples"`
}

type nodeUDPSession struct {
	token [32]byte
	peer  netip.AddrPort
	local netip.Addr
}

// MeasureNodeUDP measures the panel-to-worker UDP echo path. Hosts, ports and payloads
// cannot be supplied by the caller. A failed control request never sends a UDP packet.
func MeasureNodeUDP(ctx context.Context, nodeID int) (NodeUDPMeasurement, error) {
	result := NodeUDPMeasurement{NodeID: nodeID, Status: "control_error"}
	multi, e := (&SettingService{}).GetMultiNodeMode()
	if e != nil || !multi || nodeID <= 0 {
		return result, errors.New("udp_control_node_unavailable")
	}
	var node model.Node
	q := database.GetDB().WithContext(ctx).Select("id,address,address_ipv6,ip_version,use_tls,auth_mode,cert_path,key_path,ca_cert_pem,panel_client_cert_pem,panel_client_key_pem,insecure_tls").Where("id=? AND enable", nodeID).Take(&node)
	if q.Error != nil {
		return result, errors.New("udp_control_node_unavailable")
	}
	jwt, e := diagnosticNodeJWT(ctx)
	if e != nil {
		return result, errors.New("udp_control_pairing")
	}
	native, e := (&NodeService{}).createHTTPClient(&node, 3*time.Second)
	if e != nil {
		return result, errors.New("udp_control_transport")
	}
	session, e := openNodeUDPSession(ctx, native, nodeRequestBaseURL(&node), jwt)
	if e != nil {
		return result, e
	}
	result, e = collectNodeUDP(ctx, nodeID, session, 300*time.Millisecond, time.Second, 2*time.Second)
	result.udpRegisteredKey = udpRegistrationFingerprint(nodeRequestBaseURL(&node))
	result.udpPeerKey = udpObservedFingerprint(session.local, session.peer)
	return result, e
}

func openNodeUDPSession(ctx context.Context, native *http.Client, base, jwt string) (nodeUDPSession, error) {
	var session nodeUDPSession
	u, e := url.Parse(base)
	if e != nil || u.Hostname() == "" || (u.Scheme != "http" && u.Scheme != "https") || u.User != nil || u.RawQuery != "" || u.Fragment != "" {
		return session, errors.New("udp_control_address")
	}
	// Only the IP and port of the authenticated direct HTTP peer may receive UDP.
	// An HTTP proxy or a redirect could otherwise select another machine.
	baseTransport := native.Transport
	if baseTransport == nil {
		baseTransport = http.DefaultTransport
	}
	standard, ok := baseTransport.(*http.Transport)
	if !ok {
		return session, errors.New("udp_control_transport")
	}
	transport := standard.Clone()
	transport.Proxy = nil
	transport.DisableKeepAlives = true
	defer transport.CloseIdleConnections()
	client := http.Client{Transport: transport, Timeout: 3 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	peers := make(chan nodeUDPSession, 1)
	trace := &httptrace.ClientTrace{GotConn: func(info httptrace.GotConnInfo) {
		remote, ok := info.Conn.RemoteAddr().(*net.TCPAddr)
		local, okLocal := info.Conn.LocalAddr().(*net.TCPAddr)
		if ok && okLocal {
			observed := nodeUDPSession{peer: netip.AddrPortFrom(remote.AddrPort().Addr().Unmap(), uint16(remote.Port)), local: local.AddrPort().Addr().Unmap()}
			select {
			case peers <- observed:
			default:
			}
		}
	}}
	body, e := json.Marshal(struct {
		Count int `json:"count"`
	}{nodeUDPSamples})
	if e != nil {
		return session, errors.New("udp_control_request")
	}
	req, e := http.NewRequestWithContext(httptrace.WithClientTrace(ctx, trace), http.MethodPost, strings.TrimRight(base, "/")+"/api/v1/udp-probe", bytes.NewReader(body))
	if e != nil {
		return session, errors.New("udp_control_address")
	}
	req.Header.Set("Authorization", "Bearer "+jwt)
	req.Header.Set("Content-Type", "application/json")
	resp, e := client.Do(req)
	if e != nil {
		return session, errors.New("udp_control_connection")
	}
	defer resp.Body.Close()
	switch resp.StatusCode {
	case http.StatusOK:
	case http.StatusNotFound, http.StatusMethodNotAllowed:
		return session, errors.New("udp_control_unsupported")
	case http.StatusConflict:
		return session, errors.New("udp_control_busy")
	case http.StatusUnauthorized, http.StatusForbidden:
		return session, errors.New("udp_control_pairing")
	case http.StatusServiceUnavailable:
		return session, errors.New("udp_control_listener_unavailable")
	default:
		return session, errors.New("udp_control_http")
	}
	select {
	case session = <-peers:
	default:
		return session, errors.New("udp_control_invalid_response")
	}
	var payload struct {
		Count, Port int
		Token       string
		ExpiresAt   time.Time
	}
	data, e := io.ReadAll(io.LimitReader(resp.Body, 2049))
	if e != nil || len(data) > 2048 || json.Unmarshal(data, &payload) != nil || payload.Count != nodeUDPSamples || payload.Port < 1 || payload.Port > 65535 || !session.peer.IsValid() || !session.local.IsValid() {
		return session, errors.New("udp_control_invalid_response")
	}
	token, e := base64.RawURLEncoding.Strict().DecodeString(payload.Token)
	if e != nil || len(token) != len(session.token) {
		return session, errors.New("udp_control_invalid_response")
	}
	// A stale lease could otherwise look like a network loss. Refuse an unusable
	// interval if the panel or worker clock is substantially out of sync.
	if time.Until(payload.ExpiresAt) < 5*time.Second {
		return session, errors.New("udp_control_expiry")
	}
	copy(session.token[:], token)
	return session, nil
}

func collectNodeUDP(ctx context.Context, nodeID int, session nodeUDPSession, interval, late, drain time.Duration) (r NodeUDPMeasurement, err error) {
	r = NodeUDPMeasurement{NodeID: nodeID, StartedAt: time.Now().UTC(), Status: "interrupted", Samples: make([]NodeUDPSample, 0, nodeUDPSamples)}
	network := "udp6"
	if session.peer.Addr().Is4() {
		network = "udp4"
	}
	c, e := net.ListenUDP(network, net.UDPAddrFromAddrPort(netip.AddrPortFrom(session.local, 0)))
	if e != nil {
		return r, errors.New("udp_socket_unavailable")
	}
	defer c.Close()
	stop := context.AfterFunc(ctx, func() { _ = c.Close() })
	defer stop()
	// Keep monotonic local timestamps to compute RTT. Only UTC send times are exported.
	var started [nodeUDPSamples]time.Time
	next := time.Now()
	var until time.Time
	var packet [37]byte
	copy(packet[:4], "SXU1")
	copy(packet[4:36], session.token[:])
	var buf [38]byte // one extra byte rejects oversized/truncated packets
	reads := 0
	defer func() { r.summarize() }()
	for {
		if ctx.Err() != nil {
			return r, errors.New("udp_sample_canceled")
		}
		now := time.Now()
		if r.Sent < nodeUDPSamples && !now.Before(next) {
			seq := r.Sent
			packet[36] = byte(seq)
			if n, e := c.WriteToUDPAddrPort(packet[:], session.peer); e != nil || n != len(packet) {
				return r, errors.New("udp_sample_send")
			}
			started[seq] = now
			r.Sent++
			r.Samples = append(r.Samples, NodeUDPSample{Sequence: seq, SentAt: now.UTC()})
			next = now.Add(interval)
			if r.Sent == nodeUDPSamples {
				until = now.Add(drain)
			}
		}
		deadline := next
		if r.Sent == nodeUDPSamples {
			deadline = until
			if !now.Before(until) {
				r.Status = "complete"
				if r.Received == 0 {
					r.Status = "no_response"
				}
				return r, nil
			}
		}
		if e := c.SetReadDeadline(deadline); e != nil {
			return r, errors.New("udp_sample_socket")
		}
		n, source, e := c.ReadFromUDPAddrPort(buf[:])
		arrival := time.Now()
		if e != nil {
			if ctx.Err() != nil {
				return r, errors.New("udp_sample_canceled")
			}
			var ne net.Error
			if errors.As(e, &ne) && ne.Timeout() {
				continue
			}
			return r, errors.New("udp_sample_receive")
		}
		reads++
		if reads > 256 {
			return r, errors.New("udp_sample_excess_datagrams")
		}
		if n != 37 || source != session.peer || string(buf[:4]) != "SXU2" || subtle.ConstantTimeCompare(buf[4:36], session.token[:]) != 1 {
			continue
		}
		seq := int(buf[36])
		if seq >= r.Sent {
			continue
		}
		if r.Samples[seq].RTTMs != nil {
			r.Duplicates++
			continue
		}
		elapsed := arrival.Sub(started[seq])
		ms := float64(elapsed) / float64(time.Millisecond)
		r.Samples[seq].RTTMs = &ms
		r.Received++
		if elapsed > late {
			r.Late++
		}
	}
}

// A lost echo is a sent sequence unanswered within the complete observation
// window. Without any authenticated reply, reachability itself is unknown.
func (r *NodeUDPMeasurement) summarize() {
	r.Unanswered = r.Sent - r.Received
	if r.Status == "complete" && r.Received > 0 {
		lost := r.Unanswered
		pct := 100 * float64(lost) / float64(r.Sent)
		r.Lost, r.LossPercent = &lost, &pct
	}
	var sum float64
	for i := 1; i < len(r.Samples); i++ {
		prev, cur := r.Samples[i-1].RTTMs, r.Samples[i].RTTMs
		if prev != nil && cur != nil {
			sum += math.Abs(*cur - *prev)
			r.RTTPairs++
		}
	}
	if r.RTTPairs > 0 {
		mean := sum / float64(r.RTTPairs)
		r.MeanRTTVariationMs = &mean
	}
}

// Report renders only observations and public method parameters; session
// tokens, the worker URL and source addresses are never in the result.
func (r NodeUDPMeasurement) Report(lang string) string {
	if r.Status == "control_error" {
		return fmt.Sprintf(assistantText(lang, "Нода #%d: сеанс управления UDP не подтверждён, датаграммы не отправлялись.", "Worker #%d: the UDP control session was not established; no datagrams were sent."), r.NodeID)
	}
	lines := []string{fmt.Sprintf(assistantText(lang, "UDP-проверка панель → нода #%d · %s UTC.", "Panel → worker #%d UDP check · %s UTC."), r.NodeID, r.StartedAt.UTC().Format("2006-01-02 15:04:05")),
		fmt.Sprintf(assistantText(lang, "Отправлено %d, получено уникальных ответов %d, без ответа %d, поздних (>1 с) %d, дубликатов %d.", "Sent %d, unique replies %d, unanswered %d, late (>1 s) %d, duplicates %d."), r.Sent, r.Received, r.Unanswered, r.Late, r.Duplicates)}
	switch {
	case r.LossPercent != nil:
		lines = append(lines, fmt.Sprintf(assistantText(lang, "Доля UDP-проб без эха в окне %.1f%%. Утрата запроса и утрата ответа дают одинаковый результат.", "UDP probes without an echo within the observation window: %.1f%%. A lost request and a lost reply look the same."), *r.LossPercent))
	case r.Status == "no_response":
		lines = append(lines, assistantText(lang, "Ответов UDP нет. Проверьте публикацию UDP на том же внешнем порту, правила Docker/NAT и межсетевого экрана. По этой серии доступность UDP и процент потерь на пути неизвестны.", "No UDP echo returned. Check that UDP is exposed on the same external port, including Docker/NAT mappings and firewall rules. UDP reachability and path loss percentage are unknown."))
	case r.Status == "interrupted":
		lines = append(lines, assistantText(lang, "Серия прервана до конца окна; процент потерь не определён.", "The observation window was interrupted; loss percentage is unavailable."))
	}
	if r.MeanRTTVariationMs != nil {
		lines = append(lines, fmt.Sprintf(assistantText(lang, "Среднее |RTT[i] − RTT[i−1]|: %.2f мс по %d парам соседних отправленных пакетов с ответами (порядок sequence).", "Mean |RTT[i] − RTT[i−1]|: %.2f ms across %d adjacent send sequences with both replies."), *r.MeanRTTVariationMs, r.RTTPairs))
	} else {
		lines = append(lines, assistantText(lang, "Для изменения RTT нет двух соседних номеров с ответами.", "No adjacent sequence pair has two RTT observations."))
	}
	if len(r.Samples) > 0 {
		points := make([]string, 0, len(r.Samples))
		for _, p := range r.Samples {
			value := "—"
			if p.RTTMs != nil {
				value = fmt.Sprintf("%.2f", *p.RTTMs)
			}
			points = append(points, fmt.Sprintf("#%d %s", p.Sequence, value))
		}
		lines = append(lines, assistantText(lang, "RTT по порядку отправки, мс: ", "RTT in send order, ms: ")+strings.Join(points, ", "))
	}
	lines = append(lines, assistantText(lang, "Интервал отправки 300 мс. Сбор ответов заканчивается через 2 с после последней отправки. Проверяется путь между панелью и UDP-слушателем ноды.", "Datagrams are spaced 300 ms apart; replies are collected through 2 s after the last send. This measures the panel-to-worker UDP listener path."))
	return strings.Join(lines, "\n")
}
