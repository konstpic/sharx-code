package api

import (
	"bytes"
	"crypto/rand"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/golang-jwt/jwt/v5"
	"github.com/konstpic/sharx-code/v2/node/auth"
)

func TestUDPProbeAuthenticatedFixedSizeAndOneUse(t *testing.T) {
	var key [32]byte
	rand.Read(key[:])
	s := &Server{pairing: &auth.Bundle{AuthSecret: hex.EncodeToString(key[:])}}
	t.Cleanup(func() { s.Stop() })
	token, err := jwt.NewWithClaims(jwt.SigningMethodHS256, jwt.RegisteredClaims{Issuer: auth.JWTIssuer, Audience: jwt.ClaimStrings{auth.JWTAudience}, ExpiresAt: jwt.NewNumericDate(time.Now().Add(time.Minute))}).SignedString([]byte(s.pairing.AuthSecret))
	if err != nil {
		t.Fatal(err)
	}
	router := gin.New()
	router.Use(s.authMiddleware())
	router.POST("/api/v1/udp-probe", s.startUDPProbe)
	api := httptest.NewServer(router)
	defer api.Close()
	open := func(body string, authorized bool, want int) udpProbeTicket {
		t.Helper()
		req, _ := http.NewRequest(http.MethodPost, api.URL+"/api/v1/udp-probe", strings.NewReader(body))
		if authorized {
			req.Header.Set("Authorization", "Bearer "+token)
		}
		resp, e := api.Client().Do(req)
		if e != nil {
			t.Fatal(e)
		}
		defer resp.Body.Close()
		if resp.StatusCode != want {
			t.Fatalf("HTTP %d, want %d", resp.StatusCode, want)
		}
		var ticket udpProbeTicket
		if want == 200 {
			if resp.Header.Get("Cache-Control") != "no-store" || json.NewDecoder(resp.Body).Decode(&ticket) != nil {
				t.Fatal("invalid ticket")
			}
		}
		return ticket
	}
	open(`{"count":3}`, false, 401)
	for _, body := range []string{`{"count":0}`, `{"count":9}`, `{"count":2,"host":"127.0.0.1"}`, `{"count":2} {}`} {
		open(body, true, 400)
	}
	ticket := open(`{"count":3}`, true, 200)
	if ticket.Count != 3 || ticket.Port != api.Listener.Addr().(*net.TCPAddr).Port || time.Until(ticket.ExpiresAt) < 19*time.Second || time.Until(ticket.ExpiresAt) > 20*time.Second {
		t.Fatal("invalid listener lifetime or port")
	}
	open(`{"count":3}`, true, 409)
	secret, e := base64.RawURLEncoding.DecodeString(ticket.Token)
	if e != nil || len(secret) != 32 {
		t.Fatal("invalid token")
	}
	remote := &net.UDPAddr{IP: net.IPv4(127, 0, 0, 1), Port: ticket.Port}
	dial := func() *net.UDPConn {
		c, e := net.DialUDP("udp4", nil, remote)
		if e != nil {
			t.Fatal(e)
		}
		t.Cleanup(func() { c.Close() })
		return c
	}
	primary := dial()
	other := dial()
	test := func(c *net.UDPConn, packet []byte, reply bool) {
		t.Helper()
		if _, e := c.Write(packet); e != nil {
			t.Fatal(e)
		}
		deadline := 50 * time.Millisecond
		if reply {
			deadline = time.Second
		}
		c.SetReadDeadline(time.Now().Add(deadline))
		var response [128]byte
		n, e := c.Read(response[:])
		if !reply {
			if e == nil {
				t.Fatal("unexpected reply")
			}
			return
		}
		if e != nil || n != udpProbePacketSize || string(response[:4]) != "SXU2" || !bytes.Equal(response[4:n], packet[4:]) {
			t.Fatal("missing or invalid authenticated reply")
		}
	}
	packet := func(seq byte) []byte { return append(append([]byte("SXU1"), secret...), seq) }
	wrong := packet(0)
	wrong[5] ^= 1
	test(primary, wrong, false)
	test(primary, append(packet(0), 0), false)
	test(primary, packet(7), false)
	test(primary, packet(1), true)
	test(other, packet(2), false)
	test(primary, packet(1), false)
	test(primary, packet(0), true)
	test(primary, packet(2), true)
	waitIdle := func() {
		t.Helper()
		until := time.Now().Add(time.Second)
		for {
			s.udpProbe.mu.Lock()
			active := s.udpProbe.conn != nil
			s.udpProbe.mu.Unlock()
			if !active {
				return
			}
			if time.Now().After(until) {
				t.Fatal("UDP socket remained active")
			}
			time.Sleep(time.Millisecond)
		}
	}
	waitIdle()
	next := open(`{"count":1}`, true, 200)
	if next.Token == ticket.Token {
		t.Fatal("reused session token")
	}
	test(primary, packet(0), false)
	// Expiry releases an unfinished session too, without waiting twenty seconds.
	s.udpProbe.mu.Lock()
	e = s.udpProbe.conn.SetDeadline(time.Now())
	s.udpProbe.mu.Unlock()
	if e != nil {
		t.Fatal(e)
	}
	waitIdle()
	open(`{"count":1}`, true, 200)
	if err := s.Stop(); err != nil {
		t.Fatal(err)
	}
	waitIdle()
	open(`{"count":1}`, true, 503)

}
