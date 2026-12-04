package service

import (
	"bufio"
	"context"
	"crypto/tls"
	"errors"
	"io"
	"net"
	"net/http"
	"syscall"
	"time"

	"golang.org/x/net/proxy"
)

const idleProbeHost = "www.gstatic.com"
const idleProbePhaseTimeout = 5 * time.Second

type assistantIdleAttempt struct {
	Outcome                   string
	FirstStatus, SecondStatus int
}

type assistantIdleMeasurement struct {
	Pause    time.Duration
	Attempts []assistantIdleAttempt
}

// Test a known short idle policy using the assigned client's authenticated data
// path. Each attempt creates one fresh socket, then sends both requests on it.
func measureAssistantIdle(ctx context.Context, owner int, step AssistantStep, connIdleSeconds int) (assistantIdleMeasurement, error) {
	var result assistantIdleMeasurement
	if connIdleSeconds < 1 || connIdleSeconds > 3 {
		return result, errors.New("idle_probe: expected a configured idle timeout between 1 and 3 seconds")
	}
	// Xray checks activity once per idle period. The first check can consume
	// a pending activity signal; a second quiet period triggers the timeout.
	result.Pause = 2*time.Duration(connIdleSeconds)*time.Second + 250*time.Millisecond
	limit := 4*time.Second + 2*(3*idleProbePhaseTimeout+result.Pause)
	err := withAssistantProbeClient(ctx, owner, step, limit, true, func(ctx context.Context, client *http.Client, finished <-chan struct{}, local string) error {
		if err := waitAssistantProbeReady(ctx, local, finished); err != nil {
			return err
		}
		transport, ok := client.Transport.(*http.Transport)
		if !ok || transport.Proxy == nil {
			return errors.New("idle_probe: local authenticated proxy unavailable")
		}
		req, _ := http.NewRequest(http.MethodGet, "https://"+idleProbeHost+"/generate_204", nil)
		endpoint, err := transport.Proxy(req)
		if err != nil || endpoint == nil || endpoint.Scheme != "socks5" || endpoint.Host != local || endpoint.User == nil {
			return errors.New("idle_probe: local authenticated proxy unavailable")
		}
		password, ok := endpoint.User.Password()
		if !ok || password == "" {
			return errors.New("idle_probe: local authenticated proxy unavailable")
		}
		tunnel, err := proxy.SOCKS5("tcp", local, &proxy.Auth{User: endpoint.User.Username(), Password: password}, &net.Dialer{Timeout: idleProbePhaseTimeout})
		if err != nil {
			return errors.New("idle_probe: local authenticated proxy unavailable")
		}
		dial, ok := tunnel.(proxy.ContextDialer)
		if !ok {
			return errors.New("idle_probe: local proxy does not support cancellation")
		}
		for i := 0; i < 2; i++ {
			if ctx.Err() != nil {
				return errors.New("idle_probe: measurement interrupted")
			}
			select {
			case <-finished:
				return errors.New("idle_probe: local Xray process exited")
			default:
			}
			result.Attempts = append(result.Attempts, runIdleProbe(ctx, dial, result.Pause))
			if ctx.Err() != nil {
				return errors.New("idle_probe: measurement interrupted")
			}
		}
		return nil
	})
	return result, err
}

func runIdleProbe(ctx context.Context, dial proxy.ContextDialer, pause time.Duration) assistantIdleAttempt {
	connect, cancel := context.WithTimeout(ctx, idleProbePhaseTimeout)
	defer cancel()
	raw, err := dial.DialContext(connect, "tcp", idleProbeHost+":443")
	if err != nil {
		if ctx.Err() != nil {
			return assistantIdleAttempt{Outcome: "canceled"}
		}
		return assistantIdleAttempt{Outcome: "connect_failed"}
	}
	defer raw.Close()
	stop := context.AfterFunc(ctx, func() { raw.Close() })
	defer stop()
	secure := tls.Client(raw, &tls.Config{ServerName: idleProbeHost, MinVersion: tls.VersionTLS12, NextProtos: []string{"http/1.1"}})
	if err := secure.HandshakeContext(connect); err != nil {
		if ctx.Err() != nil {
			return assistantIdleAttempt{Outcome: "canceled"}
		}
		return assistantIdleAttempt{Outcome: "tls_failed"}
	}
	return exchangeIdleHTTPS(ctx, secure, pause)
}

// Use HTTP/1.1 directly: an HTTP Transport could transparently retry a GET on
// another connection after an idle close, hiding the event we are measuring.
func exchangeIdleHTTPS(ctx context.Context, conn net.Conn, pause time.Duration) assistantIdleAttempt {
	var result assistantIdleAttempt
	budget := &io.LimitedReader{R: conn}
	reader := bufio.NewReader(budget)
	req, _ := http.NewRequest(http.MethodGet, "https://"+idleProbeHost+"/generate_204", nil)
	for i := 0; i < 2; i++ {
		if ctx.Err() != nil {
			result.Outcome = "canceled"
			return result
		}
		budget.N = 32 << 10
		err := conn.SetDeadline(time.Now().Add(idleProbePhaseTimeout))
		if err == nil {
			err = req.Write(conn)
		}
		var resp *http.Response
		if err == nil {
			resp, err = http.ReadResponse(reader, req)
		}
		if err != nil {
			var timeout net.Error
			switch {
			case ctx.Err() != nil:
				result.Outcome = "canceled"
			case errors.As(err, &timeout) && timeout.Timeout():
				if i == 0 {
					result.Outcome = "first_timeout"
				} else {
					result.Outcome = "after_timeout"
				}
			case i == 0:
				result.Outcome = "first_io"
			case budget.N > 0 && (errors.Is(err, io.EOF) || errors.Is(err, io.ErrUnexpectedEOF) || errors.Is(err, syscall.EPIPE) || errors.Is(err, syscall.ECONNRESET) || errors.Is(err, io.ErrClosedPipe)):
				result.Outcome = "closed_after_idle"
			default:
				result.Outcome = "after_io"
			}
			return result
		}
		if i == 0 {
			result.FirstStatus = resp.StatusCode
		} else {
			result.SecondStatus = resp.StatusCode
		}
		if resp.StatusCode != http.StatusNoContent {
			conn.Close() // Avoid draining an arbitrary error response body.
			resp.Body.Close()
			if i == 0 {
				result.Outcome = "first_http_status"
			} else {
				result.Outcome = "second_http_status"
			}
			return result
		}
		resp.Body.Close()
		if i == 1 {
			result.Outcome = "survived"
			return result
		}
		if resp.Close {
			result.Outcome = "server_close"
			return result
		}
		select {
		case <-ctx.Done():
			result.Outcome = "canceled"
			return result
		case <-time.After(pause):
		}
	}
	return result
}
