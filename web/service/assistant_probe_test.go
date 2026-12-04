package service

import (
	"context"
	"crypto/tls"
	"errors"
	"io"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/konstpic/sharx-code/v2/database/model"
	"github.com/konstpic/sharx-code/v2/database/testdb"
)

type probeTestTransport func(*http.Request) (*http.Response, error)

func (f probeTestTransport) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

func TestAssistantProbeHTTPSReportsObservedStage(t *testing.T) {
	for _, tc := range []struct {
		name         string
		status       int
		transportErr error
		wantRetry    bool
		want         string
	}{
		{name: "unauthorized endpoint", status: 403, want: "probe_http_status: HTTPS endpoint returned 403 (expected 204)"},
		{name: "certificate detail is private", transportErr: &tls.CertificateVerificationError{Err: errors.New("sensitive: private host")}, want: "probe_tls: could not verify the HTTPS endpoint certificate"},
		{name: "temporary transport detail is private", transportErr: errors.New("sensitive: SOCKS credentials"), wantRetry: true},
		{name: "expected response", status: 204},
	} {
		t.Run(tc.name, func(t *testing.T) {
			client := &http.Client{Transport: probeTestTransport(func(req *http.Request) (*http.Response, error) {
				if req.URL.String() != "https://www.gstatic.com/generate_204" {
					t.Fatal("unexpected probe endpoint")
				}
				if tc.transportErr != nil {
					return nil, tc.transportErr
				}
				return &http.Response{StatusCode: tc.status, Body: io.NopCloser(strings.NewReader("sensitive: response body"))}, nil
			})}
			retry, err := assistantProbeHTTPS(context.Background(), client)
			got := ""
			if err != nil {
				got = err.Error()
			}
			if retry != tc.wantRetry || got != tc.want {
				t.Fatalf("retry=%v detail=%q", retry, got)
			}
		})
	}
}

func TestAssistantProbeSeriesRecordsEachActualRequest(t *testing.T) {
	n := 0
	client := &http.Client{Transport: probeTestTransport(func(req *http.Request) (*http.Response, error) {
		n++
		if req.Method != "GET" || req.URL.String() != "https://www.gstatic.com/generate_204" {
			t.Fatal("unexpected target")
		}
		if n == 2 {
			return nil, context.DeadlineExceeded
		}
		status := http.StatusNoContent
		if n == 3 {
			status = http.StatusBadGateway
		}
		return &http.Response{StatusCode: status, Body: http.NoBody}, nil
	})}
	samples, err := collectAssistantProbeSamples(context.Background(), client, make(chan struct{}), 3, time.Millisecond)
	if err != nil || len(samples) != 3 || n != 3 {
		t.Fatal(samples, err)
	}
	for i, want := range []string{"ok", "timeout", "http_status"} {
		s := samples[i]
		if s.Outcome != want || s.StartedAt.IsZero() || s.Elapsed < 0 || i > 0 && !s.StartedAt.After(samples[i-1].StartedAt) {
			t.Fatal(i, s)
		}
	}
	if samples[0].HTTPStatus != 204 || samples[1].HTTPStatus != 0 || samples[2].HTTPStatus != 502 {
		t.Fatal(samples)
	}
}

func TestAssistantProbeSeriesStopsWithoutInventingSamples(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	client := &http.Client{Transport: probeTestTransport(func(req *http.Request) (*http.Response, error) {
		cancel()
		return nil, context.Canceled
	})}
	samples, err := collectAssistantProbeSamples(ctx, client, make(chan struct{}), 3, time.Second)
	if err == nil || len(samples) != 1 || samples[0].Outcome != "canceled" {
		t.Fatal(samples, err)
	}
	for _, n := range []int{1, 9} {
		if s, e := assistantProbeSeries(ctx, 0, AssistantStep{}, n, time.Second); s != nil || e == nil {
			t.Fatal(n, s, e)
		}
	}
}

func TestAssistantProbeAccessChecksCurrentQuotaAndExpiry(t *testing.T) {
	now := time.Now()
	ib := model.Inbound{Protocol: model.VLESS, Total: 512}
	cl := model.ClientEntity{UUID: "test-credential", TotalGB: 1}
	if !assistantProbeAccessCurrent(&ib, &cl, now) {
		t.Fatal("active assignment rejected")
	}
	cl.Down = 1 << 30
	if assistantProbeAccessCurrent(&ib, &cl, now) {
		t.Fatal("exhausted client accepted")
	}
	cl.Down = 0
	ib.ExpiryTime = now.UnixMilli()
	if assistantProbeAccessCurrent(&ib, &cl, now) {
		t.Fatal("expired inbound accepted")
	}
}

func TestAssistantMeasurementAllowsChatAndSerializesSamePlan(t *testing.T) {
	testdb.New(t)
	if err := (&SettingService{}).setBool("assistantEnabled", true); err != nil {
		t.Fatal(err)
	}
	a := &Assistant{plans: map[string]*AssistantPlan{}}
	for _, id := range []string{"a", "b"} {
		a.plans[id] = &AssistantPlan{actor: 2, owner: 2, expires: time.Now().Add(time.Minute), Steps: []AssistantStep{{Tool: "measure_tunnel"}, {Tool: "check_node"}}}
	}
	ctx := context.Background()
	measure, finish, err := a.beginWork(ctx, true, 2, "a", 0)
	if err != nil {
		t.Fatal(err)
	}
	defer finish()
	for _, request := range []struct {
		id    string
		index int
	}{{"a", 0}, {"a", 1}, {"b", 0}} {
		if _, end, e := a.beginWork(ctx, true, 2, request.id, request.index); e == nil {
			end()
			t.Fatal("overlapping measurement or step accepted")
		}
	}
	chat, finishChat, err := a.begin(ctx, true)
	if err != nil {
		t.Fatal("measurement blocked independent chat", err)
	}
	defer finishChat()
	if err := a.Enable(false); err != nil {
		t.Fatal(err)
	}
	if measure.Err() == nil || chat.Err() == nil {
		t.Fatal("disabling did not cancel both operations")
	}
}

func TestAssistantMeasurementKeepsAllEightTimeouts(t *testing.T) {
	client := &http.Client{Timeout: time.Millisecond, Transport: probeTestTransport(func(req *http.Request) (*http.Response, error) {
		<-req.Context().Done()
		return nil, req.Context().Err()
	})}
	samples, err := collectAssistantProbeSamples(context.Background(), client, make(chan struct{}), 8, time.Millisecond)
	if len(samples) != 8 || err != nil {
		t.Fatal(samples, err)
	}
	for _, sample := range samples {
		if sample.Outcome != "timeout" || sample.Elapsed < time.Millisecond {
			t.Fatal(sample)
		}
	}
}
