package api

import (
	"crypto/rand"
	"crypto/subtle"
	"encoding/base64"
	"encoding/json"
	"io"
	"net"
	"net/http"
	"net/netip"
	"sync"
	"time"

	"github.com/gin-gonic/gin"
)

const udpProbeTTL = 20 * time.Second
const udpProbePacketSize = 37 // 4-byte marker, 32-byte session token, one sequence number

type udpProbeResponder struct {
	mu      sync.Mutex
	conn    *net.UDPConn
	stopped bool
}

type udpProbeTicket struct {
	Port      int       `json:"port"`
	Count     int       `json:"count"`
	Token     string    `json:"token"`
	ExpiresAt time.Time `json:"expiresAt"`
}

func (s *Server) startUDPProbe(c *gin.Context) {
	var request struct {
		Count int `json:"count"`
	}
	dec := json.NewDecoder(http.MaxBytesReader(c.Writer, c.Request.Body, 256))
	dec.DisallowUnknownFields()
	if c.Request.URL.RawQuery != "" || dec.Decode(&request) != nil || request.Count < 1 || request.Count > 8 || dec.Decode(&struct{}{}) != io.EOF {
		c.JSON(http.StatusBadRequest, gin.H{"error": "expected count between 1 and 8"})
		return
	}
	local, ok := c.Request.Context().Value(http.LocalAddrContextKey).(*net.TCPAddr)
	peer, err := netip.ParseAddrPort(c.Request.RemoteAddr)
	if !ok || err != nil || local.Port <= 0 || local.IP.IsUnspecified() || !peer.Addr().IsValid() {
		c.JSON(http.StatusServiceUnavailable, gin.H{"error": "control connection address unavailable"})
		return
	}
	responder := &s.udpProbe
	responder.mu.Lock()
	defer responder.mu.Unlock()
	if responder.stopped {
		c.Status(http.StatusServiceUnavailable)
		return
	}
	if responder.conn != nil {
		c.JSON(http.StatusConflict, gin.H{"error": "another UDP measurement is active"})
		return
	}

	family := "udp6"
	if local.IP.To4() != nil {
		family = "udp4"
	}
	conn, err := net.ListenUDP(family, &net.UDPAddr{IP: local.IP, Port: local.Port, Zone: local.Zone})
	if err != nil {
		c.JSON(http.StatusServiceUnavailable, gin.H{"error": "UDP is unavailable on the API port"})
		return
	}
	expires := time.Now().UTC().Add(udpProbeTTL)
	var token [32]byte
	rand.Read(token[:])
	if err := conn.SetDeadline(expires); err != nil {
		conn.Close()
		c.Status(http.StatusServiceUnavailable)
		return
	}
	responder.conn = conn
	go responder.serve(conn, peer.Addr().Unmap(), token, request.Count)
	c.Header("Cache-Control", "no-store")
	c.JSON(http.StatusOK, udpProbeTicket{Port: local.Port, Count: request.Count, Token: base64.RawURLEncoding.EncodeToString(token[:]), ExpiresAt: expires})
}

func (r *udpProbeResponder) serve(conn *net.UDPConn, peer netip.Addr, token [32]byte, count int) {
	defer func() {
		r.mu.Lock()
		defer r.mu.Unlock()
		conn.Close()
		r.conn = nil
	}()
	// One spare byte makes an oversized or truncated datagram distinguishable.
	var buf [udpProbePacketSize + 1]byte
	var seen [8]bool
	var source netip.AddrPort
	replies := 0
	for received := 0; received < 64 && replies < count; received++ {
		n, addr, err := conn.ReadFromUDPAddrPort(buf[:])
		if err != nil {
			return
		}
		if n != udpProbePacketSize || addr.Addr().Unmap() != peer || source.IsValid() && source != addr {
			continue
		}
		seq := int(buf[36])
		if string(buf[:4]) != "SXU1" || seq >= count || seen[seq] || subtle.ConstantTimeCompare(buf[4:36], token[:]) != 1 {
			continue
		}
		source = addr
		seen[seq] = true
		copy(buf[:4], "SXU2")
		if _, err = conn.WriteToUDPAddrPort(buf[:udpProbePacketSize], addr); err != nil {
			return
		}
		replies++
	}
}

func (r *udpProbeResponder) stop() {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.stopped = true
	if r.conn != nil {
		r.conn.Close()
	}
}
