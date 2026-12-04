package service

import (
	"context"
	"crypto/sha256"
	"crypto/tls"
	"encoding/hex"
	"errors"
	"hash"
	"io"
	"maps"
	"net"
	"net/http"
	"net/http/httptrace"
	"runtime"
	"strings"
	"sync/atomic"
	"time"
)

// Immutable files from the Go 1.23.0 release. Both go through the subscription
// route and the same HTTPS host. Only lengths and digests enter reports.
const (
	transferArtifactRoot         = "https://raw.githubusercontent.com/golang/go/6885bad7dd86880be6929c02085e5c7a67ff2887/"
	transferArtifactBytes  int64 = 2618942
	transferArtifactSHA256       = "631caffe52d46bd18811e758694630314edff12abfef5058529668608e2861ef"
	transferProbeMSS             = 1160
	transferMinStall             = 3 * time.Second
)

type transferArtifact struct {
	path    string
	size    int64
	hash    string
	timeout time.Duration
}

var smallTransferArtifact = transferArtifact{"VERSION", 35, "25d9c61214be73dae95dd265b7d376879b0d175f6ed83080f5e0f7b9d47b3b56", 4 * time.Second}
var largeTransferArtifact = transferArtifact{"src/internal/trace/traceviewer/static/trace_viewer_full.html", transferArtifactBytes, transferArtifactSHA256, 12 * time.Second}

type assistantTransferFetch struct {
	Outcome, Phase      string
	Bytes               int64
	HTTPStatus          int
	Elapsed, NoProgress time.Duration
}

type assistantTransferAttempt struct {
	MSS          int
	Small, Large assistantTransferFetch
}
type assistantTransferMeasurement struct {
	Transport string
	Route     [32]byte
	Attempts  []assistantTransferAttempt
}

func transferComplete(a assistantTransferAttempt) bool {
	return a.Small.Outcome == "ok" && a.Large.Outcome == "ok"
}
func transferBodyInterrupted(a assistantTransferAttempt) bool {
	r := a.Large
	return a.Small.Outcome == "ok" && r.Phase == "body" && r.HTTPStatus == http.StatusOK && r.Bytes > 0 && r.Bytes < transferArtifactBytes && (r.Outcome == "network" || r.Outcome == "timeout" && r.NoProgress >= transferMinStall)
}

func (m assistantTransferMeasurement) supportsMSSRepair() bool {
	if m.Transport == "xhttp" || len(m.Attempts) != 4 {
		return false
	}
	a, b, c, d := m.Attempts[0], m.Attempts[1], m.Attempts[2], m.Attempts[3]
	return a.MSS == 0 && d.MSS == 0 && b.MSS == transferProbeMSS && c.MSS == transferProbeMSS && transferBodyInterrupted(a) && transferBodyInterrupted(d) && transferComplete(b) && transferComplete(c)
}
func (m assistantTransferMeasurement) stockVerified() bool {
	return len(m.Attempts) == 2 && m.Attempts[0].MSS == 0 && m.Attempts[1].MSS == 0 && transferComplete(m.Attempts[0]) && transferComplete(m.Attempts[1])
}

func measureAssistantTransfer(ctx context.Context, owner int, s AssistantStep) (assistantTransferMeasurement, error) {
	return transferThroughFeed(ctx, owner, s, nil)
}
func verifyAssistantTransfer(ctx context.Context, owner int, s AssistantStep, expectedRoute [32]byte) (assistantTransferMeasurement, error) {
	return transferThroughFeed(ctx, owner, s, &expectedRoute)
}
func transferThroughFeed(ctx context.Context, owner int, s AssistantStep, expected *[32]byte) (assistantTransferMeasurement, error) {
	var result assistantTransferMeasurement
	route, err := readTransferFeed(ctx, owner, s)
	if err != nil {
		return result, err
	}
	result.Route = route.digest
	result.Transport = route.network()
	if expected != nil && *expected != route.digest {
		return result, errors.New("transfer_probe: ordinary subscription route changed")
	}
	variants := []int{0, transferProbeMSS, transferProbeMSS, 0}
	if result.Transport == "xhttp" {
		variants = []int{0}
	} else if expected != nil {
		variants = []int{0, 0}
	}
	for i, mss := range variants {
		f, e := measureTransferAttempt(ctx, owner, s, route, mss)
		if e != nil {
			return result, e
		}
		result.Attempts = append(result.Attempts, f)
		if ctx.Err() != nil {
			return result, errors.New("transfer_probe: check interrupted")
		}
		if expected == nil {
			// A reduced MSS cannot explain a bad status, a different file, or
			// a pre-body failure. Only pay for the A/B comparison after isolating
			// an interruption in the large body with a working small control.
			if i == 0 && (!transferBodyInterrupted(f) || runtime.GOOS != "linux") {
				break
			}
			if (i == 1 || i == 2) && !transferComplete(f) {
				break
			}
		}
	}
	current, e := readTransferFeed(ctx, owner, s)
	if e != nil || current.digest != route.digest {
		return result, errors.New("transfer_probe: could not confirm the same ordinary subscription after sampling")
	}
	return result, nil
}
func transferVariantRoute(route *idleFeedRoute, mss int) (*idleFeedRoute, error) {
	if route == nil {
		return nil, errIdleFeed
	}
	if mss == 0 {
		return route, nil
	}
	stream, ok := route.outbound["streamSettings"].(map[string]any)
	if !ok || mss != transferProbeMSS || route.outbound["protocol"] != "vless" || (stream["network"] != "raw" && stream["network"] != "tcp") {
		return nil, errors.New("transfer_probe: unsupported MSS variant")
	}
	stockSock, ok := stream["sockopt"].(map[string]any)
	if !ok && stream["sockopt"] != nil {
		return nil, errors.New("transfer_probe: unsupported socket options")
	}
	sock := maps.Clone(stockSock)
	if sock == nil {
		sock = map[string]any{}
	}
	sock["tcpMaxSeg"] = mss
	stream = maps.Clone(stream)
	stream["sockopt"] = sock
	outbound := maps.Clone(route.outbound)
	outbound["streamSettings"] = stream
	return &idleFeedRoute{outbound: outbound, digest: route.digest}, nil
}
func measureTransferAttempt(ctx context.Context, owner int, s AssistantStep, route *idleFeedRoute, mss int) (assistantTransferAttempt, error) {
	result := assistantTransferAttempt{MSS: mss}
	var err error
	s.idleFeed, err = transferVariantRoute(route, mss)
	if err != nil {
		return result, err
	}
	limit := 4*time.Second + smallTransferArtifact.timeout + largeTransferArtifact.timeout
	err = withAssistantProbeClient(ctx, owner, s, limit, true, func(ctx context.Context, client *http.Client, finished <-chan struct{}, local string) error {
		if err := waitAssistantProbeReady(ctx, local, finished); err != nil {
			return err
		}
		result.Small = fetchTransferArtifact(ctx, *client, smallTransferArtifact)
		if ctx.Err() != nil {
			return errors.New("transfer_probe: check interrupted")
		}
		result.Large = fetchTransferArtifact(ctx, *client, largeTransferArtifact)
		select {
		case <-finished:
			return errors.New("transfer_probe: local Xray process exited")
		default:
		}
		return nil
	})
	return result, err
}

type transferProgress struct {
	digest hash.Hash
	last   time.Time
}

func (p *transferProgress) Write(data []byte) (int, error) {
	n, err := p.digest.Write(data)
	if n > 0 {
		p.last = time.Now()
	}
	return n, err
}

func fetchTransferArtifact(ctx context.Context, client http.Client, a transferArtifact) (result assistantTransferFetch) {
	started := time.Now()
	defer func() { result.Elapsed = time.Since(started) }()
	var phase atomic.Int32
	trace := &httptrace.ClientTrace{
		TLSHandshakeStart: func() { phase.Store(1) },
		TLSHandshakeDone: func(_ tls.ConnectionState, err error) {
			if err == nil {
				phase.Store(2)
			}
		},
	}
	req, _ := http.NewRequestWithContext(httptrace.WithClientTrace(ctx, trace), http.MethodGet, transferArtifactRoot+a.path, nil)
	req.Header.Set("Accept-Encoding", "identity")
	client.Timeout = a.timeout
	client.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	resp, err := client.Do(req)
	if err == nil {
		defer resp.Body.Close()
		result.HTTPStatus = resp.StatusCode
		result.Phase = "response_headers"
		if resp.StatusCode != http.StatusOK {
			result.Outcome = "http_status"
			return
		}
		if enc := resp.Header.Get("Content-Encoding"); enc != "" && !strings.EqualFold(enc, "identity") {
			result.Outcome = "encoding"
			return
		}
		if resp.ContentLength >= 0 && resp.ContentLength != a.size {
			result.Outcome = "size"
			return
		}
		result.Phase = "body"
		progress := transferProgress{digest: sha256.New()}
		result.Bytes, err = io.Copy(&progress, io.LimitReader(resp.Body, a.size+1))
		if !progress.last.IsZero() {
			result.NoProgress = time.Since(progress.last)
		}
		if err == nil {
			switch {
			case result.Bytes != a.size:
				result.Outcome = "size"
			case hex.EncodeToString(progress.digest.Sum(nil)) != a.hash:
				result.Outcome = "digest"
			default:
				result.Outcome = "ok"
			}
			return
		}
	} else {
		result.Phase = [...]string{"proxy_connect", "target_tls", "response_headers"}[phase.Load()]
	}
	var timeout net.Error
	var cert *tls.CertificateVerificationError
	switch {
	case errors.Is(err, context.Canceled):
		result.Outcome = "canceled"
	case errors.As(err, &timeout) && timeout.Timeout():
		result.Outcome = "timeout"
	case errors.As(err, &cert):
		result.Outcome = "tls"
	default:
		result.Outcome = "network"
	}
	return
}
