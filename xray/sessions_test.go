package xray

import (
	"context"
	"net"
	"testing"
	"time"

	"github.com/konstpic/sharx-code/v2/xray/sharx"
	stock "github.com/xtls/xray-core/app/stats/command"
	"google.golang.org/grpc"
	"google.golang.org/grpc/credentials/insecure"
	"google.golang.org/grpc/test/bufconn"
)

type stockStats struct {
	stock.UnimplementedStatsServiceServer
}

func (stockStats) GetStatsOnlineIpList(_ context.Context, r *stock.GetStatsRequest) (*stock.GetStatsOnlineIpListResponse, error) {
	if r.Name != "user>>>alice>>>online" || r.Reset_ {
		return nil, context.Canceled
	}
	return &stock.GetStatsOnlineIpListResponse{Ips: map[string]int64{"192.0.2.1": 100}}, nil
}

type sessionStats struct {
	sharx.UnimplementedSessionServiceServer
}

func (sessionStats) ListSessions(_ context.Context, r *sharx.ListRequest) (*sharx.ListResponse, error) {
	if r.Email != "alice" {
		return nil, context.Canceled
	}
	return &sharx.ListResponse{Sessions: []*sharx.Session{
		{Id: 2, Ip: "192.0.2.1", ConnectedAt: 200, LastActivity: 300, Downlink: 22},
		{Id: 1, Ip: "192.0.2.1", ConnectedAt: 100, LastActivity: 500, Uplink: 11},
	}}, nil
}

func TestLiveSessionsCompatibility(t *testing.T) {
	for _, tc := range []struct {
		name, version   string
		extension, live bool
	}{
		{"old", "25.9.5", false, false}, {"unknown", "Unknown", false, false}, {"stock", "26.11.9", false, true}, {"fork", "Unknown", true, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			lis := bufconn.Listen(1 << 20)
			srv := grpc.NewServer()
			stock.RegisterStatsServiceServer(srv, stockStats{})
			if tc.extension {
				sharx.RegisterSessionServiceServer(srv, sessionStats{})
			}
			go srv.Serve(lis)
			defer srv.Stop()
			conn, err := grpc.NewClient("passthrough:///test", grpc.WithTransportCredentials(insecure.NewCredentials()), grpc.WithContextDialer(func(context.Context, string) (net.Conn, error) { return lis.Dial() }))
			if err != nil {
				t.Fatal(err)
			}
			defer conn.Close()
			stats := stock.NewStatsServiceClient(conn)
			client := XrayAPI{grpcClient: conn, StatsServiceClient: &stats}
			ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
			defer cancel()
			rows, err := client.GetLiveSessions(ctx, "alice", tc.version)
			if err != nil || len(rows) != 1 || rows[0].Live != tc.live {
				t.Fatalf("%+v %v", rows, err)
			}
			s := rows[0]
			if tc.extension {
				if len(s.Flows) != 2 || s.Flows[0].ID != 1 || s.Flows[1].Down != 22 || s.ConnectedAt != 100 || s.LastSeen != 500 {
					t.Fatal(s)
				}
			} else if s.LastSeen != 100 || len(s.Flows) != 0 {
				t.Fatal(s)
			}
		})
	}
}
