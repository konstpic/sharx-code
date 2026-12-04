package service

import (
	"context"
	"crypto/tls"
	"errors"
	"io"
	"net/http"
	"strings"
	"testing"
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
