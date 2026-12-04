package service

import (
	"bufio"
	"context"
	"crypto/tls"
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
	"time"
)

func TestAssistantIdleProbeKeepsOneTLSConnection(t *testing.T) {
	for _, tc := range []struct {
		name                string
		first, second       int
		drop, explicitClose bool
		outcome             string
		calls               int32
	}{
		{"same TLS session", 204, 204, false, false, "survived", 2},
		{"after idle disconnect", 204, 0, true, false, "closed_after_idle", 1},
		{"first status", 503, 0, false, false, "first_http_status", 1},
		{"second status", 204, 503, false, false, "second_http_status", 2},
		{"explicit first close", 204, 0, false, true, "server_close", 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var calls, connections atomic.Int32
			srv := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.URL.Path != "/generate_204" || r.Host != idleProbeHost || r.Method != "GET" {
					t.Error("wrong target")
				}
				n := calls.Add(1)
				if n == 1 && tc.drop {
					conn, rw, err := w.(http.Hijacker).Hijack()
					if err != nil {
						t.Error(err)
						return
					}
					defer conn.Close()
					fmt.Fprint(rw, "HTTP/1.1 204 No Content\r\n\r\n")
					rw.Flush()
					time.Sleep(5 * time.Millisecond)
					return
				}
				if n == 1 {
					if tc.explicitClose {
						w.Header().Set("Connection", "close")
					}
					w.WriteHeader(tc.first)
				} else {
					w.WriteHeader(tc.second)
				}
			}))
			srv.Config.ConnState = func(_ net.Conn, st http.ConnState) {
				if st == http.StateNew {
					connections.Add(1)
				}
			}
			srv.StartTLS()
			defer srv.Close()
			tr := srv.Client().Transport.(*http.Transport)
			conn, err := tls.Dial("tcp", srv.Listener.Addr().String(), tr.TLSClientConfig.Clone())
			if err != nil {
				t.Fatal(err)
			}
			defer conn.Close()
			got := exchangeIdleHTTPS(context.Background(), conn, 40*time.Millisecond)
			if got.Outcome != tc.outcome || got.FirstStatus != tc.first || got.SecondStatus != tc.second || calls.Load() != tc.calls || connections.Load() != 1 {
				t.Fatal(got, calls.Load(), connections.Load())
			}
		})
	}
}

func TestAssistantIdleProbeCancellationAndInitialDisconnect(t *testing.T) {
	for _, cancelPause := range []bool{false, true} {
		ctx, cancel := context.WithCancel(context.Background())
		panel, server := net.Pipe()
		go func() {
			defer server.Close()
			if cancelPause {
				req, err := http.ReadRequest(bufio.NewReader(server))
				if err != nil {
					return
				}
				req.Body.Close()
				fmt.Fprint(server, "HTTP/1.1 204 No Content\r\n\r\n")
				cancel()
			}
		}()
		got := exchangeIdleHTTPS(ctx, panel, time.Second)
		cancel()
		panel.Close()
		if cancelPause && (got.Outcome != "canceled" || got.FirstStatus != 204) || !cancelPause && (got.Outcome != "first_io" || got.FirstStatus != 0) {
			t.Fatal(got)
		}
	}
}
