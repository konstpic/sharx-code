package xray

import (
	"context"
	"fmt"
	"sort"
	"strings"

	"github.com/konstpic/sharx-code/v2/xray/sharx"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
)

// Flow is a single dispatch in a running core. IDs are local to that process.
type Flow struct {
	ID              uint64 `json:"id"`
	ConnectedAt     int64  `json:"connectedAt"`
	LastActivity    int64  `json:"lastActivity"`
	Up              int64  `json:"up"`
	Down            int64  `json:"down"`
	DownlinkPending bool   `json:"downlinkPending,omitempty"`
}

// Upstream eec28026 made the online map reference counted. Older cores can
// retain historical addresses, so unknown builds still use the recency filter.
func liveOnlineMap(version string) bool {
	var y, m, d int
	v := strings.TrimPrefix(strings.TrimSpace(version), "v")
	if _, err := fmt.Sscanf(v, "%d.%d.%d", &y, &m, &d); err != nil || m < 1 || m > 12 || d < 1 || d > 31 {
		return false
	}
	return y > 26 || y == 26 && (m > 3 || m == 3 && d >= 23)
}

func groupFlows(resp *sharx.ListResponse) []OnlineIPSession {
	byIP := make(map[string]*OnlineIPSession)
	for _, f := range resp.GetSessions() {
		if f.GetIp() == "" {
			continue
		}
		s := byIP[f.Ip]
		if s == nil {
			s = &OnlineIPSession{IP: f.Ip, Live: true, ConnectedAt: f.ConnectedAt}
			byIP[f.Ip] = s
		}
		s.ConnectedAt = min(s.ConnectedAt, f.ConnectedAt)
		s.LastSeen = max(s.LastSeen, f.ConnectedAt, f.LastActivity)
		s.Flows = append(s.Flows, Flow{ID: f.Id, ConnectedAt: f.ConnectedAt, LastActivity: f.LastActivity, Up: f.Uplink, Down: f.Downlink, DownlinkPending: f.DownlinkPending})
	}
	out := make([]OnlineIPSession, 0, len(byIP))
	for _, s := range byIP {
		sort.Slice(s.Flows, func(i, j int) bool { return s.Flows[i].ID < s.Flows[j].ID })
		out = append(out, *s)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].IP < out[j].IP })
	return out
}

// GetLiveSessions uses the read-only extension where available. Do not mask
// permission, transport or timeout errors as an empty list.
func (x *XrayAPI) GetLiveSessions(ctx context.Context, email, version string) ([]OnlineIPSession, error) {
	if x.grpcClient == nil {
		return nil, fmt.Errorf("xray api is not initialized")
	}
	resp, err := sharx.NewSessionServiceClient(x.grpcClient).ListSessions(ctx, &sharx.ListRequest{Email: email})
	if err == nil {
		return groupFlows(resp), nil
	}
	if status.Code(err) != codes.Unimplemented && status.Code(err) != codes.ResourceExhausted {
		return nil, err
	}
	rows, err := x.GetUserOnlineIPList(ctx, email, false)
	if liveOnlineMap(version) {
		for i := range rows {
			rows[i].Live = true
		}
	}
	return rows, err
}
