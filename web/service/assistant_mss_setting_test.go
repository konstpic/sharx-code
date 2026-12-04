package service

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"

	"github.com/konstpic/sharx-code/v2/database/model"
)

func TestAssistantMSSSettingPatchesOnlySegmentOption(t *testing.T) {
	for _, tc := range []struct {
		raw, want string
		before    int
	}{
		{`{"network":"tcp","security":"none"}`, `{"network":"tcp","security":"none","sockopt":{"tcpMaxSeg":1160}}`, 0},
		{`{"network":"raw", "sockopt":{  }}`, `{"network":"raw", "sockopt":{  "tcpMaxSeg":1160}}`, 0},
		{`{"network":"raw", "x":9007199254740993, "sockopt":{"mark": 123} }`, `{"network":"raw", "x":9007199254740993, "sockopt":{"mark": 123,"tcpMaxSeg":1160} }`, 0},
		{`{"network":"tcp","sockopt":{"tcpMaxSeg": 1460,"mark":0}}`, `{"network":"tcp","sockopt":{"tcpMaxSeg": 1160,"mark":0}}`, 1460},
		{`{"network":"tcp","sockopt":null}`, `{"network":"tcp","sockopt":{"tcpMaxSeg":1160}}`, 0},
	} {
		before, changed, ok := mssSettings(tc.raw)
		if !ok || before != tc.before || changed != tc.want {
			t.Fatal(before, changed, ok, tc)
		}
	}
	for _, s := range []string{`{"network":"quic"}`, `{"network":"tcp","finalmask":{"tcp":[{}]}}`, `{"network":"tcp","sockopt":{"tcpMaxSeg":"1400"}}`, `{"network":"tcp","sockopt":{"tcpMaxSeg":2,"TcpMaxSeg":3}}`, `{"network":"tcp","sockopt":{"customSockopt":[{}]}}`, `{"network":"tcp","sockopt":{"tcpMaxSeg":-1}}`} {
		if _, _, ok := mssSettings(s); ok {
			t.Fatal("unsafe or malformed stream accepted", s)
		}
	}
}

func TestAssistantMSSSettingHonorsPlacement(t *testing.T) {
	f := seedIdlePolicy(t)
	ctx := context.Background()
	src, err := loadMSSSource(f.db, 7, f.s, false)
	w := src.worker()
	if err != nil || w.Id != f.n.Id || w.Name != f.n.Name || w.Address != f.n.Address {
		t.Fatal("native worker identity changed", err)
	}

	c, e := discoverMSSSetting(ctx, 7, f.s)
	if e != nil || c == nil || c.Before != 0 || c.After != 1160 {
		t.Fatal(c, e)
	}
	if c, e = discoverMSSSetting(ctx, 8, f.s); e != nil || c != nil {
		t.Fatal(c, e)
	}
	for _, tc := range []struct {
		column string
		v      any
	}{
		{"protocol", model.Trojan}, {"stream_settings", `{"network":"ws"}`}, {"stream_settings", `{"network":"tcp","sockopt":{"tcpMaxSeg":1100}}`},
	} {
		// Write through raw SQL so the fixture object's captured original is intact.
		if e := f.db.Model(&model.Inbound{}).Where("id=?", f.ib.Id).UpdateColumn(tc.column, tc.v).Error; e != nil {
			t.Fatal(e)
		}
		if c, e := discoverMSSSetting(ctx, 7, f.s); c != nil || e != nil {
			t.Fatal(c, e)
		}
		if e := f.db.Model(&model.Inbound{}).Where("id=?", f.ib.Id).Updates(map[string]any{"protocol": f.ib.Protocol, "stream_settings": f.ib.StreamSettings}).Error; e != nil {
			t.Fatal(e)
		}
	}
	worker := model.Node{Name: "second", Address: "http://127.0.0.1:1", Enable: true}
	if e := f.db.Create(&worker).Error; e != nil {
		t.Fatal(e)
	}
	if e := f.db.Create(&model.InboundNodeMapping{InboundId: f.ib.Id, NodeId: worker.Id}).Error; e != nil {
		t.Fatal(e)
	}
	for _, enabled := range []bool{true, false} {
		if e := f.db.Model(&worker).UpdateColumn("enable", enabled).Error; e != nil {
			t.Fatal(e)
		}
		if c, e := discoverMSSSetting(ctx, 7, f.s); c != nil || e != nil {
			t.Fatal("shared placement", c, e)
		}
	}
}

func TestAssistantMSSSettingNativeRoundTrip(t *testing.T) {
	for _, mode := range []string{"verified", "old worker", "runtime drift", "failed transfer", "runtime mismatch after apply", "operator changed setting", "rollback unacknowledged"} {
		t.Run(mode, func(t *testing.T) {
			f := seedIdlePolicy(t)
			ctx := context.Background()
			var value atomic.Int32
			var calls []int
			var mu sync.Mutex
			api := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if !strings.HasPrefix(r.Header.Get("Authorization"), "Bearer ") {
					t.Error("missing auth")
				}
				switch r.URL.Path {
				case "/api/v1/inbound-listener":
					if r.Method != "GET" || r.URL.Query().Get("tag") != f.ib.Tag {
						t.Error("wrong inspected listener")
					}
					if mode == "old worker" {
						fmt.Fprint(w, `{"configStatus":"present","transport":"tcp"}`)
						return
					}
					fmt.Fprintf(w, `{"configStatus":"present","transport":"tcp","configuredTcpMaxSeg":%d}`, value.Load())
				case "/api/v1/update-inbound":
					var env map[string]json.RawMessage
					if r.Method != "POST" || json.NewDecoder(r.Body).Decode(&env) != nil || len(env) != 1 || len(env["inboundConfig"]) == 0 {
						t.Errorf("unexpected native update envelope")
						w.WriteHeader(400)
						return
					}
					var ib struct {
						Tag, Protocol            string
						StreamSettings, Settings json.RawMessage
					}
					if json.Unmarshal(env["inboundConfig"], &ib) != nil || ib.Tag != f.ib.Tag || ib.Protocol != "vless" || !idleClientLevelZero(ib.Settings, f.c, f.ib.Protocol) {
						t.Errorf("did not preserve selected listener/client")
						w.WriteHeader(400)
						return
					}
					v, _, ok := mssSettings(string(ib.StreamSettings))
					if !ok {
						t.Error("invalid stream")
						w.WriteHeader(400)
						return
					}
					mu.Lock()
					calls = append(calls, v)
					mu.Unlock()
					if mode == "rollback unacknowledged" && v == 0 {
						w.WriteHeader(503)
						return
					}
					if mode != "runtime mismatch after apply" || v == 0 {
						value.Store(int32(v))
					}
					fmt.Fprint(w, `{"message":"Inbound updated successfully"}`)
				default:
					t.Error("candidate touched unrelated routes", r.URL.Path)
					w.WriteHeader(404)
				}
			}))
			defer api.Close()
			if e := f.db.Model(&f.n).UpdateColumn("address", api.URL).Error; e != nil {
				t.Fatal(e)
			}
			c, e := discoverMSSSetting(ctx, 7, f.s)
			if e != nil || c == nil {
				t.Fatal(c, e)
			}
			if mode == "runtime drift" {
				value.Store(1420)
			}
			var called bool
			original := f.ib.StreamSettings
			_, changed, _ := mssSettings(original)
			foreign := `{"network":"tcp","security":"none","sockopt":{"tcpMaxSeg":1275}}`
			err := applyMSSSetting(ctx, 7, c, func(context.Context) error {
				called = true
				if mode == "failed transfer" || mode == "rollback unacknowledged" {
					return errors.New("private-callback")
				}
				if mode == "operator changed setting" {
					return f.db.Model(&model.Inbound{}).Where("id=?", f.ib.Id).UpdateColumn("stream_settings", foreign).Error
				}
				return nil
			})
			mu.Lock()
			seen := slices.Clone(calls)
			mu.Unlock()
			var live model.Inbound
			if e := f.db.First(&live, f.ib.Id).Error; e != nil {
				t.Fatal(e)
			}
			expects := func(code string, ops []int, verify bool, stored string) {
				t.Helper()
				if err == nil || !strings.Contains(err.Error(), code) || strings.Contains(err.Error(), "private") || !slices.Equal(seen, ops) || called != verify || live.StreamSettings != stored {
					t.Fatal(err, seen, called, live.StreamSettings)
				}
			}
			switch mode {
			case "verified":
				if err != nil || !called || !slices.Equal(seen, []int{1160}) || live.StreamSettings != changed || value.Load() != 1160 {
					t.Fatal(err, seen, called, live.StreamSettings)
				}
			case "old worker":
				expects("mss_worker_update_required", nil, false, original)
			case "runtime drift":
				expects("mss_runtime_mismatch", nil, false, original)
			case "failed transfer":
				expects("mss_rolled_back", []int{1160, 0}, true, original)
			case "runtime mismatch after apply":
				expects("mss_rolled_back", []int{1160, 0}, false, original)
			case "operator changed setting":
				expects("mss_rollback_conflict", []int{1160}, true, foreign)
			case "rollback unacknowledged":
				expects("mss_rollback_unverified", []int{1160, 0}, true, original)
			}
		})
	}
}
