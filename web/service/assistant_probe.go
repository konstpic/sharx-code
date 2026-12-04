package service

import (
	"context"
	"crypto/tls"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"net"
	"net/http"
	"net/http/httptrace"
	"net/url"
	"os"
	"os/exec"
	"slices"
	"strconv"
	"sync/atomic"
	"time"

	"github.com/google/uuid"
	"github.com/konstpic/sharx-code/v2/database/model"
	"github.com/konstpic/sharx-code/v2/xray"
)

// Exercise the actual authenticated data path. The model cannot select the HTTP destination or executable.
func assistantProbe(ctx context.Context, owner int, s AssistantStep) (time.Duration, error) {
	var elapsed time.Duration
	err := withAssistantProbeClient(ctx, owner, s, 18*time.Second, false, func(ctx context.Context, client *http.Client, finished <-chan struct{}, _ string) error {
		for {
			select {
			case <-ctx.Done():
			case <-finished:
				if ctx.Err() == nil {
					return errors.New("probe_process_exit: the local Xray client exited before the HTTPS check completed")
				}
			case <-time.After(300 * time.Millisecond):
				started := time.Now()
				retry, err := assistantProbeHTTPS(ctx, client)
				if err != nil {
					return err
				}
				if !retry {
					elapsed = time.Since(started)
					return nil
				}
				continue
			}
			if errors.Is(ctx.Err(), context.Canceled) {
				return errors.New("probe_canceled: check canceled before receiving HTTPS 204")
			}
			return errors.New("probe_timeout: no HTTPS response before the check deadline")
		}
	})
	return elapsed, err
}

func withAssistantProbeClient(ctx context.Context, owner int, s AssistantStep, limit time.Duration, series bool, run func(context.Context, *http.Client, <-chan struct{}, string) error) error {
	ib, e := (&InboundService{}).GetInbound(s.InboundID)
	if e != nil {
		return errors.New("probe_assignment: could not read the assigned client and inbound")
	}
	cl, e := (&ClientService{}).GetClient(s.ClientID)
	if e != nil {
		return errors.New("probe_assignment: could not read the assigned client and inbound")
	}
	if ib.UserId != owner || cl.UserId != owner || !ib.Enable || !cl.Enable || !slices.Contains(cl.InboundIds, ib.Id) {
		return errors.New("probe_assignment: an enabled client and its assigned enabled inbound are required")
	}
	if series && !assistantProbeAccessCurrent(ib, cl, time.Now()) {
		return errors.New("probe_assignment: assigned client or inbound is expired, out of quota or lacks client credentials")
	}
	target := "127.0.0.1"
	multi, e := (&SettingService{}).GetMultiNodeMode()
	if e != nil {
		return errors.New("probe_node: could not read panel deployment mode")
	}
	if s.idleFeed != nil && multi != (s.NodeID > 0) {
		return errIdleFeed
	}
	if multi {
		nodes, e := (&NodeService{}).GetNodesForInbound(ib.Id)
		if e != nil {
			return errors.New("probe_node: could not read assigned nodes")
		}
		var node *model.Node
		for _, n := range nodes {
			if n.Enable && (n.Id == s.NodeID || len(nodes) == 1 && s.NodeID == 0) {
				node = n
				break
			}
		}
		if node == nil {
			return errors.New("probe_node: select an enabled registered node hosting this inbound")
		}
		u, e := url.Parse(node.Address)
		if e != nil || u.Hostname() == "" {
			return errors.New("probe_node: invalid registered node address")
		}
		target = u.Hostname()
	} else if s.NodeID != 0 {
		return errors.New("probe_node: remote node selected in standalone mode")
	} else if ib.Listen != "" && ib.Listen != "0.0.0.0" && ib.Listen != "::" {
		target = ib.Listen
	}
	outbound, e := probeOutboundForRoute(ib, cl, target, s.idleFeed)
	if e != nil {
		return fmt.Errorf("probe_config: %w", e)
	}

	local, e := net.Listen("tcp4", "127.0.0.1:0")
	if e != nil {
		return errors.New("probe_local_listener: could not allocate a loopback port")
	}
	port := local.Addr().(*net.TCPAddr).Port
	_ = local.Close()
	pw := uuid.NewString()
	config := map[string]any{"log": map[string]string{"loglevel": "none"}, "inbounds": []any{map[string]any{"listen": "127.0.0.1", "port": port, "protocol": "socks", "settings": map[string]any{"auth": "password", "accounts": []any{map[string]string{"user": "probe", "pass": pw}}}}}, "outbounds": []any{outbound}}
	f, e := os.CreateTemp("", "sharx-probe-*.json")
	if e != nil {
		return errors.New("probe_config_file: could not create the temporary client configuration")
	}
	defer os.Remove(f.Name())
	e = json.NewEncoder(f).Encode(config)
	ce := f.Close()
	if e != nil || ce != nil {
		return errors.New("probe_config_file: could not write the temporary client configuration")
	}
	ctx, cancel := context.WithTimeout(ctx, limit)
	defer cancel()
	cmd := exec.CommandContext(ctx, xray.GetBinaryPath(), "run", "-config", f.Name())
	if e = cmd.Start(); e != nil {
		return errors.New("probe_process_start: could not start the installed Xray client")
	}
	finished := make(chan struct{})
	go func() { _ = cmd.Wait(); close(finished) }()
	defer func() { cancel(); <-finished }()
	proxyURL := &url.URL{Scheme: "socks5", Host: net.JoinHostPort("127.0.0.1", strconv.Itoa(port)), User: url.UserPassword("probe", pw)}
	tr := &http.Transport{Proxy: http.ProxyURL(proxyURL), DisableKeepAlives: true}
	defer tr.CloseIdleConnections()
	client := http.Client{Transport: tr, Timeout: 5 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	return run(ctx, &client, finished, proxyURL.Host)
}

// A transient SOCKS or network error can occur while the local process is starting.
// Discard transport errors: they can contain credentials, certificate names and addresses.
func assistantProbeHTTPS(ctx context.Context, client *http.Client) (retry bool, err error) {
	sample := sampleAssistantHTTPS(ctx, client)
	switch sample.Outcome {
	case "ok":
		return false, nil
	case "tls":
		return false, errors.New("probe_tls: could not verify the HTTPS endpoint certificate")
	case "http_status":
		return false, fmt.Errorf("probe_http_status: HTTPS endpoint returned %d (expected 204)", sample.HTTPStatus)
	default:
		return true, nil
	}
}

type assistantProbeSample struct {
	StartedAt  time.Time
	Elapsed    time.Duration
	Outcome    string
	HTTPStatus int
	Phase      string
}

func sampleAssistantHTTPS(ctx context.Context, client *http.Client) assistantProbeSample {
	// Trace only the phase reached. TLS metadata, URLs and transport errors can
	// contain private connection details and must not enter the stored history.
	var phase atomic.Int32
	trace := &httptrace.ClientTrace{
		TLSHandshakeStart: func() { phase.Store(1) },
		TLSHandshakeDone: func(_ tls.ConnectionState, err error) {
			if err == nil {
				phase.Store(2)
			}
		},
	}
	req, _ := http.NewRequestWithContext(httptrace.WithClientTrace(ctx, trace), http.MethodGet, "https://www.gstatic.com/generate_204", nil)
	start := time.Now()
	resp, err := client.Do(req)
	sample := assistantProbeSample{StartedAt: start.UTC(), Elapsed: time.Since(start), Outcome: "network"}
	if err != nil {
		sample.Phase = [...]string{"proxy_connect", "destination_tls", "response_headers"}[phase.Load()]
		var cert *tls.CertificateVerificationError
		var timeout net.Error
		switch {
		case errors.Is(err, context.Canceled):
			sample.Outcome = "canceled"
		case errors.As(err, &timeout) && timeout.Timeout():
			sample.Outcome = "timeout"
		case errors.As(err, &cert):
			sample.Outcome = "tls"
		}
		return sample
	}
	defer resp.Body.Close()
	sample.HTTPStatus = resp.StatusCode
	sample.Outcome = "http_status"
	if resp.StatusCode == http.StatusNoContent {
		sample.Outcome = "ok"
	}
	return sample
}

func assistantProbeAccessCurrent(ib *model.Inbound, cl *model.ClientEntity, now time.Time) bool {
	expired := func(t int64) bool { return t > 0 && t <= now.UnixMilli() }
	if expired(ib.ExpiryTime) || expired(cl.ExpiryTime) || cl.Status == "expired_traffic" || cl.Status == "expired_time" {
		return false
	}
	if ib.Up < 0 || ib.Down < 0 || cl.Up < 0 || cl.Down < 0 || ib.Total < 0 || cl.TotalGB < 0 {
		return false
	}
	if ib.Total > 0 && uint64(ib.Up)+uint64(ib.Down) >= uint64(ib.Total) {
		return false
	}
	if cl.TotalGB > 0 && float64(uint64(cl.Up)+uint64(cl.Down)) >= math.Floor(cl.TotalGB*1073741824) {
		return false
	}
	return ib.Protocol == model.VLESS && cl.UUID != "" || ib.Protocol == model.Shadowsocks && cl.Password != ""
}

// Only the supervised local SOCKS endpoint is contacted while waiting for startup.
// This phase is outside measured samples and never requests the HTTPS destination.
func waitAssistantProbeReady(ctx context.Context, local string, finished <-chan struct{}) error {
	startup, cancel := context.WithTimeout(ctx, 3*time.Second)
	defer cancel()
	for {
		dialer := net.Dialer{Timeout: 100 * time.Millisecond}
		c, err := dialer.DialContext(startup, "tcp", local)
		if err == nil {
			c.Close()
			return nil
		}
		select {
		case <-finished:
			return errors.New("probe_process_exit: the local Xray client exited before sampling")
		case <-startup.Done():
			if ctx.Err() != nil {
				return errors.New("probe_series_interrupted: sampling context ended")
			}
			return errors.New("probe_local_listener: local Xray listener was not ready before sampling")
		case <-time.After(50 * time.Millisecond):
		}
	}
}

// The interval is a pause after each completed request. A failed request counts
// as one sample; no retries are hidden in a reported series.
func assistantProbeSeries(ctx context.Context, owner int, s AssistantStep, count int, interval time.Duration) ([]assistantProbeSample, error) {
	if count < 2 || count > 8 || interval < 0 || interval > 10*time.Second {
		return nil, errors.New("probe_series: invalid sample count or interval")
	}
	var samples []assistantProbeSample
	limit := 4*time.Second + time.Duration(count)*5*time.Second + time.Duration(count-1)*interval
	err := withAssistantProbeClient(ctx, owner, s, limit, true, func(ctx context.Context, client *http.Client, finished <-chan struct{}, local string) error {
		if err := waitAssistantProbeReady(ctx, local, finished); err != nil {
			return err
		}
		var err error
		samples, err = collectAssistantProbeSamples(ctx, client, finished, count, interval)
		return err
	})
	return samples, err
}

func collectAssistantProbeSamples(ctx context.Context, client *http.Client, finished <-chan struct{}, count int, interval time.Duration) ([]assistantProbeSample, error) {
	samples := make([]assistantProbeSample, 0, count)
	for i := 0; i < count; i++ {
		pause := time.Duration(0)
		if i > 0 {
			pause = interval
		}
		select {
		case <-time.After(pause):
		case <-ctx.Done():
		case <-finished:
		}
		if ctx.Err() != nil {
			return samples, errors.New("probe_series_interrupted: sampling context ended")
		}
		select {
		case <-finished:
			return samples, errors.New("probe_process_exit: the local Xray client exited while sampling")
		default:
		}
		samples = append(samples, sampleAssistantHTTPS(ctx, client))
		if samples[len(samples)-1].Outcome != "ok" {
			select {
			case <-finished:
				return samples, errors.New("probe_process_exit: the local Xray client exited while sampling")
			default:
			}
		}
		if ctx.Err() != nil {
			return samples, errors.New("probe_series_interrupted: sampling context ended")
		}
	}
	return samples, nil
}

func probeOutboundForRoute(ib *model.Inbound, cl *model.ClientEntity, target string, route *idleFeedRoute) (map[string]any, error) {
	if route == nil {
		return assistantProbeOutbound(ib, cl, target)
	}
	// Use the ordinary subscription's complete client configuration. Recheck
	// the assigned client and inbound transport after retrieving the feed.
	var saved struct{ Network string }
	if ib.Protocol != model.VLESS || json.Unmarshal([]byte(ib.StreamSettings), &saved) != nil || !sameFeedTransport(saved.Network, route.network()) {
		return nil, errIdleFeed
	}
	if route.network() == "xhttp" {
		if !xhttpShareableSettings(ib.StreamSettings) {
			return nil, errXHTTPFeedUnsupported
		}
	} else if _, err := assistantProbeOutbound(ib, cl, target); err != nil {
		// Preserve the native RAW/REALITY probe's existing prerequisites.
		return nil, err
	}
	credentials, _ := route.outbound["settings"].(map[string]any)
	if cl.UUID == "" || credentials["id"] != cl.UUID {
		return nil, errIdleFeed
	}
	return route.outbound, nil
}

func assistantProbeOutbound(ib *model.Inbound, cl *model.ClientEntity, target string) (map[string]any, error) {
	var stream struct {
		Network, Security string
		RealitySettings   struct {
			ServerNames, ShortIDs []string
			Settings              struct{ PublicKey, Fingerprint, SpiderX, Mldsa65Verify string }
		}
	}
	var cfg struct{ Method, Password, Encryption string }
	if json.Unmarshal([]byte(ib.Settings), &cfg) != nil || json.Unmarshal([]byte(ib.StreamSettings), &stream) != nil {
		return nil, errors.New("Invalid saved transport settings")
	}
	if stream.Network != "tcp" && stream.Network != "raw" {
		return nil, errors.New("This transport requires a different client probe")
	}
	settings := map[string]any{"address": target, "port": ib.Port}
	outbound := map[string]any{"protocol": ib.Protocol, "settings": settings}
	switch stream.Security {
	case "", "none":
	case "reality":
		r := stream.RealitySettings
		if ib.Protocol != model.VLESS || len(r.ServerNames) == 0 || r.ServerNames[0] == "" || len(r.ShortIDs) == 0 || r.Settings.PublicKey == "" || r.Settings.Fingerprint == "" {
			return nil, errors.New("Incomplete saved VLESS REALITY client settings")
		}
		reality := map[string]any{"serverName": r.ServerNames[0], "password": r.Settings.PublicKey, "shortId": r.ShortIDs[0], "fingerprint": r.Settings.Fingerprint, "spiderX": r.Settings.SpiderX}
		if r.Settings.Mldsa65Verify != "" {
			reality["mldsa65Verify"] = r.Settings.Mldsa65Verify
		}
		outbound["streamSettings"] = map[string]any{"network": stream.Network, "security": stream.Security, "realitySettings": reality}
	default:
		return nil, errors.New("This transport requires a different client probe")
	}
	switch ib.Protocol {
	case model.VLESS:
		settings["id"], settings["encryption"] = cl.UUID, cfg.Encryption
		if flow := VLESSEffectiveFlow(ib.Settings, ib.StreamSettings, ib.Protocol); flow != "" {
			settings["flow"] = flow
		}
	case model.Shadowsocks:
		if cfg.Method != assistantSS {
			return nil, errors.New("This cipher requires a different client probe")
		}
		outbound["settings"] = map[string]any{"servers": []any{map[string]any{"address": target, "port": ib.Port, "method": cfg.Method, "password": cfg.Password + ":" + cl.Password}}}
	default:
		return nil, errors.New("This protocol requires a different client probe")
	}
	return outbound, nil
}
