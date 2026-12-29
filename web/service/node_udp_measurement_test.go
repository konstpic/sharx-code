package service

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"net/url"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/konstpic/sharx-code/v2/database/model"
	"github.com/konstpic/sharx-code/v2/database/testdb"
)

func TestNodeUDPMeasurementRegisteredLoopback(t *testing.T) {
	db := testdb.New(t)
	s := SettingService{}
	if e := s.setBool("multiNodeMode", true); e != nil {
		t.Fatal(e)
	}
	if e := db.Create(&model.PanelPairing{Id: 1, AuthSecret: "fixture-local-worker-pairing"}).Error; e != nil {
		t.Fatal(e)
	}
	token := bytes.Repeat([]byte{0x41}, 32)
	var calls atomic.Int32
	api := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var req struct{ Count int }
		if r.Method != "POST" || r.URL.RequestURI() != "/api/v1/udp-probe" || !strings.HasPrefix(r.Header.Get("Authorization"), "Bearer ") || json.NewDecoder(r.Body).Decode(&req) != nil || req.Count != 8 {
			t.Error("wrong control request")
		}
		calls.Add(1)
		// Represents the internal port of a NATed worker. The sender must always
		// use the observed TCP endpoint's external port, never the advertised one.
		_ = json.NewEncoder(w).Encode(map[string]any{"port": 1, "count": 8, "token": base64.RawURLEncoding.EncodeToString(token), "expiresAt": time.Now().UTC().Add(20 * time.Second)})
	}))
	defer api.Close()
	addr := api.Listener.Addr().(*net.TCPAddr)
	listener, e := net.ListenUDP("udp4", &net.UDPAddr{IP: addr.IP, Port: addr.Port})
	if e != nil {
		t.Fatal(e)
	}
	defer listener.Close()
	foreign, e := net.ListenUDP("udp4", &net.UDPAddr{IP: addr.IP})
	if e != nil {
		t.Fatal(e)
	}
	defer foreign.Close()
	node := model.Node{Name: "fixture", Address: "http://127.0.0.1:1", AddressIPv6: api.URL, IPVersion: model.IPVersionIPv6, Enable: true}
	if e := db.Create(&node).Error; e != nil {
		t.Fatal(e)
	}
	done := make(chan error, 1)
	go func() {
		_ = listener.SetReadDeadline(time.Now().Add(6 * time.Second))
		var sender netip.AddrPort
		var delayed []byte
		var later <-chan error
		for i := 0; i < 8; i++ {
			var buf [64]byte
			n, peer, e := listener.ReadFromUDPAddrPort(buf[:])
			if e != nil {
				done <- e
				return
			}
			if i == 0 {
				sender = peer
			}
			if n != 37 || peer != sender || string(buf[:4]) != "SXU1" || !bytes.Equal(buf[4:36], token) || buf[36] != byte(i) {
				done <- fmt.Errorf("packet format or peer changed")
				return
			}
			copy(buf[:4], "SXU2")
			switch i {
			case 2:
				// Wrong source, wrong token, echoed request marker, and oversized
				// datagram must all remain unanswered even with the right sequence.
				_, _ = foreign.WriteToUDPAddrPort(buf[:n], peer)
				buf[8] ^= 0xff
				_, _ = listener.WriteToUDPAddrPort(buf[:n], peer)
				buf[8] ^= 0xff
				buf[3] = '1'
				_, _ = listener.WriteToUDPAddrPort(buf[:n], peer)
				buf[3] = '2'
				_, _ = listener.WriteToUDPAddrPort(buf[:n+1], peer)
			case 4:
				_, _ = listener.WriteToUDPAddrPort(buf[:n], peer)
				_, _ = listener.WriteToUDPAddrPort(buf[:n], peer)
			case 5:
				delayed = append([]byte(nil), buf[:n]...)
				d := make(chan error, 1)
				later = d
				go func() {
					time.Sleep(1100 * time.Millisecond)
					_, err := listener.WriteToUDPAddrPort(delayed, sender)
					d <- err
				}()
			default:
				_, _ = listener.WriteToUDPAddrPort(buf[:n], peer)
			}
		}
		done <- <-later
	}()
	r, e := MeasureNodeUDP(context.Background(), node.Id)
	if e != nil {
		t.Fatal(e)
	}
	if e := <-done; e != nil {
		t.Fatal(e)
	}
	if r.Status != "complete" || r.Sent != 8 || r.Received != 7 || r.Unanswered != 1 || r.Lost == nil || *r.Lost != 1 || r.LossPercent == nil || *r.LossPercent != 12.5 || r.Duplicates != 1 || r.Late != 1 || r.RTTPairs != 5 || r.MeanRTTVariationMs == nil || r.Samples[2].RTTMs != nil || *r.Samples[5].RTTMs < 1000 {
		t.Fatalf("incorrect measurements %+v", r)
	}
	registered := udpRegistrationFingerprint(api.URL)
	if r.udpRegisteredKey != registered || r.udpPeerKey == "" {
		t.Fatal("missing saved route identity")
	}
	exposed, e := json.Marshal(r)
	if e != nil || bytes.Contains(exposed, []byte(r.udpPeerKey)) || bytes.Contains(exposed, []byte(registered)) {
		t.Fatal("private route identity exposed in JSON")
	}
	report := r.Report("ru")
	for _, word := range []string{"12.5%", "парам", "дубликатов 1", "#2 —", "300 мс"} {
		if !strings.Contains(report, word) {
			t.Fatal(report)
		}
	}
	if strings.Contains(report, api.URL) || strings.Contains(report, base64.RawURLEncoding.EncodeToString(token)) {
		t.Fatal("sensitive control details in the report")
	}
	if e := db.Model(&node).Update("enable", false).Error; e != nil {
		t.Fatal(e)
	}
	if r, e := MeasureNodeUDP(context.Background(), node.Id); e == nil || r.Sent != 0 || r.Status != "control_error" {
		t.Fatal(r, e)
	}
	if e := db.Model(&node).Update("enable", true).Error; e != nil {
		t.Fatal(e)
	}
	if e := s.setBool("multiNodeMode", false); e != nil {
		t.Fatal(e)
	}
	if r, e := MeasureNodeUDP(context.Background(), node.Id); e == nil || r.Sent != 0 || calls.Load() != 1 {
		t.Fatal(r, e, calls.Load())
	}
}

func TestNodeUDPMeasurementNoResponseAndCancel(t *testing.T) {
	c, e := net.ListenUDP("udp4", &net.UDPAddr{IP: net.IPv4(127, 0, 0, 1)})
	if e != nil {
		t.Fatal(e)
	}
	defer c.Close()
	peer := c.LocalAddr().(*net.UDPAddr).AddrPort()
	s := nodeUDPSession{peer: netip.AddrPortFrom(peer.Addr().Unmap(), peer.Port()), local: netip.MustParseAddr("127.0.0.1")}
	r, e := collectNodeUDP(context.Background(), 3, s, time.Millisecond, time.Millisecond, 10*time.Millisecond)
	if e != nil || r.Sent != 8 || r.Received != 0 || r.Status != "no_response" || r.Unanswered != 8 || r.Lost != nil || r.LossPercent != nil || r.MeanRTTVariationMs != nil {
		t.Fatal(r, e)
	}
	text := r.Report("ru")
	if !strings.Contains(text, "Docker/NAT") || strings.Contains(text, "100.0%") {
		t.Fatal(text)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Millisecond)
	defer cancel()
	r, e = collectNodeUDP(ctx, 3, s, time.Millisecond, time.Second, 2*time.Second)
	if e == nil || r.Status != "interrupted" || r.Lost != nil || r.LossPercent != nil {
		t.Fatal(r, e)
	}
}

func TestNodeUDPControlErrorsAreSeparate(t *testing.T) {
	var leaked atomic.Bool
	redirect := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { leaked.Store(true) }))
	defer redirect.Close()
	for _, code := range []int{302, 401, 404, 409, 503, 200} {
		t.Run(fmt.Sprint(code), func(t *testing.T) {
			api := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				w.Header().Set("Location", redirect.URL)
				w.WriteHeader(code)
				_, _ = w.Write(bytes.Repeat([]byte("private-payload"), 300))
			}))
			defer api.Close()
			_, e := openNodeUDPSession(context.Background(), &http.Client{}, api.URL, "fixture")
			if e == nil || !strings.HasPrefix(e.Error(), "udp_control_") || strings.Contains(e.Error(), "private") || strings.Contains(e.Error(), api.URL) || leaked.Load() {
				t.Fatal(e, leaked.Load())
			}
		})
	}
}

func TestNodeUDPAdjacentRTTVariation(t *testing.T) {
	a, b, c, d := 5.0, 12.0, 42.0, 37.0
	r := NodeUDPMeasurement{Status: "complete", Sent: 5, Received: 4, Samples: []NodeUDPSample{{RTTMs: &a}, {RTTMs: &b}, {}, {RTTMs: &c}, {RTTMs: &d}}}
	r.summarize()
	if r.RTTPairs != 2 || r.MeanRTTVariationMs == nil || *r.MeanRTTVariationMs != 6 {
		t.Fatal(r)
	}
}

func TestNodeUDPControlNativeTLS(t *testing.T) {
	api := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.TLS == nil {
			t.Error("expected TLS control")
		}
		_ = json.NewEncoder(w).Encode(map[string]any{"port": 1, "count": 8, "token": base64.RawURLEncoding.EncodeToString(make([]byte, 32)), "expiresAt": time.Now().UTC().Add(20 * time.Second)})
	}))
	defer api.Close()
	if _, err := openNodeUDPSession(context.Background(), &http.Client{}, api.URL, "fixture"); err == nil {
		t.Fatal("untrusted CA accepted")
	}
	native := api.Client()
	transport := native.Transport.(*http.Transport).Clone()
	transport.Proxy = http.ProxyURL(&url.URL{Scheme: "http", Host: "127.0.0.1:1"})
	native = &http.Client{Transport: transport}
	peer, err := openNodeUDPSession(context.Background(), native, api.URL, "fixture")
	if err != nil || !peer.peer.IsValid() {
		t.Fatal(err)
	}
	if transport.Proxy == nil {
		t.Fatal("native transport was modified")
	}
}
