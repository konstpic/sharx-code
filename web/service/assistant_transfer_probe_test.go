package service

import (
	"context"
	"crypto/sha256"
	"crypto/tls"
	"fmt"
	"io"
	"net/http"
	"net/http/httptrace"
	"strings"
	"testing"
	"testing/iotest"
	"time"
)

func TestTransferPartialBodyAndSlowChannel(t *testing.T) {
	a := transferArtifact{"VERSION", 3, fmt.Sprintf("%x", sha256.Sum256([]byte("abc"))), time.Second}
	for _, tc := range []struct {
		name, data     string
		err            error
		code           int
		outcome, phase string
	}{
		{"verified", "abc", nil, 200, "ok", "body"},
		{"digest", "xxx", nil, 200, "digest", "body"},
		{"short", "a", nil, 200, "size", "body"},
		{"large", "abcd", nil, 200, "size", "body"},
		{"reset", "a", io.ErrUnexpectedEOF, 200, "network", "body"},
		{"slow", "a", context.DeadlineExceeded, 200, "timeout", "body"},
		{"redirect", "", nil, 302, "http_status", "response_headers"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			c := http.Client{Transport: probeTestTransport(func(req *http.Request) (*http.Response, error) {
				if req.URL.String() != transferArtifactRoot+"VERSION" || req.Header.Get("Accept-Encoding") != "identity" {
					t.Fatal("unexpected target or encoding")
				}
				var r io.Reader = strings.NewReader(tc.data)
				if tc.err != nil {
					r = io.MultiReader(r, iotest.ErrReader(tc.err))
				}
				return &http.Response{StatusCode: tc.code, ContentLength: -1, Header: http.Header{}, Body: io.NopCloser(r)}, nil
			})}
			f := fetchTransferArtifact(context.Background(), c, a)
			if f.Phase != tc.phase || f.Outcome != tc.outcome || f.HTTPStatus != tc.code || f.Bytes != int64(len(tc.data)) {
				t.Fatalf("%+v", f)
			}
			p := assistantTransferAttempt{Small: assistantTransferFetch{Outcome: "ok"}, Large: f}
			if tc.name == "slow" && transferBodyInterrupted(p) {
				t.Fatal("recent progress must not enable an MSS experiment")
			}
			if tc.name == "reset" && !transferBodyInterrupted(p) {
				t.Fatal("incomplete body with unexpected EOF")
			}
		})
	}
}
func TestTransferHandshakePhase(t *testing.T) {
	for i, phase := range []string{"proxy_connect", "target_tls", "response_headers"} {
		c := http.Client{Transport: probeTestTransport(func(req *http.Request) (*http.Response, error) {
			tr := httptrace.ContextClientTrace(req.Context())
			if i >= 1 {
				tr.TLSHandshakeStart()
			}
			if i >= 2 {
				tr.TLSHandshakeDone(tls.ConnectionState{}, nil)
			}
			return nil, context.DeadlineExceeded
		})}
		f := fetchTransferArtifact(context.Background(), c, smallTransferArtifact)
		if f.Phase != phase || f.Outcome != "timeout" || f.Bytes != 0 {
			t.Fatal(f)
		}
	}
}
func TestTransferRequiresRepeatedControls(t *testing.T) {
	ok := assistantTransferFetch{Outcome: "ok"}
	bad := assistantTransferFetch{Outcome: "timeout", Phase: "body", Bytes: 1500, HTTPStatus: 200, NoProgress: 3 * time.Second}
	a := assistantTransferAttempt{Small: ok, Large: bad}
	b := assistantTransferAttempt{MSS: transferProbeMSS, Small: ok, Large: ok}
	m := assistantTransferMeasurement{Attempts: []assistantTransferAttempt{a, b, b, a}}
	if !m.supportsMSSRepair() {
		t.Fatal("valid paired evidence rejected")
	}
	for _, edit := range []func(*assistantTransferAttempt){
		func(a *assistantTransferAttempt) { a.Large.NoProgress = transferMinStall - time.Millisecond },
		func(a *assistantTransferAttempt) { a.Large.Phase = "target_tls" },
		func(a *assistantTransferAttempt) { a.Large.Outcome = "size" },
		func(a *assistantTransferAttempt) { a.Large.Bytes = 0 },
		func(a *assistantTransferAttempt) { a.Small.Outcome = "digest" },
		func(a *assistantTransferAttempt) { a.Large.HTTPStatus = 206 },
	} {
		modified := a
		edit(&modified)
		m.Attempts[3] = modified
		if m.supportsMSSRepair() {
			t.Fatal(modified)
		}
	}
	b.MSS = 0
	if !(assistantTransferMeasurement{Attempts: []assistantTransferAttempt{b, b}}).stockVerified() {
		t.Fatal("two verified stock transfers required")
	}
}
func TestTransferVariantPreservesFeed(t *testing.T) {
	sock := map[string]any{"tcpFastOpen": true}
	stream := map[string]any{"network": "tcp", "security": "reality", "sockopt": sock}
	route := &idleFeedRoute{outbound: map[string]any{"protocol": "vless", "streamSettings": stream}}
	v, err := transferVariantRoute(route, transferProbeMSS)
	if err != nil {
		t.Fatal(err)
	}
	opts := v.outbound["streamSettings"].(map[string]any)["sockopt"].(map[string]any)
	if opts["tcpMaxSeg"] != 1160 || opts["tcpFastOpen"] != true || sock["tcpMaxSeg"] != nil {
		t.Fatal("unexpected stock or variant")
	}
	stream["network"] = "grpc"
	if _, err := transferVariantRoute(route, transferProbeMSS); err == nil {
		t.Fatal("unsupported network")
	}
}
