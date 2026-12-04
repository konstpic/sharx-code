package service

import (
	"context"
	"crypto/tls"
	"net/http"
	"net/http/httptrace"
	"testing"
)

func TestTunnelSampleRecordsLastObservedPhaseAtTimeout(t *testing.T) {
	for i, phase := range []string{"proxy_connect", "destination_tls", "response_headers"} {
		t.Run(phase, func(t *testing.T) {
			client := &http.Client{Transport: probeTestTransport(func(req *http.Request) (*http.Response, error) {
				trace := httptrace.ContextClientTrace(req.Context())
				if i >= 1 {
					trace.TLSHandshakeStart()
				}
				if i >= 2 {
					trace.TLSHandshakeDone(tls.ConnectionState{}, nil)
				}
				return nil, context.DeadlineExceeded
			})}
			sample := sampleAssistantHTTPS(context.Background(), client)
			if sample.Outcome != "timeout" || sample.Phase != phase {
				t.Fatalf("unexpected sample: %+v", sample)
			}
		})
	}
}
