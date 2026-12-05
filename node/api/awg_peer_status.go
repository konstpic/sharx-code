package api

import (
	"encoding/hex"
	"net/http"
	"net/url"
	"strings"
	"unicode"

	"github.com/gin-gonic/gin"
)

func (s *Server) awgPeerStatus(c *gin.Context) {
	q, e := url.ParseQuery(c.Request.URL.RawQuery)
	tag, peer := q.Get("tag"), q.Get("peer")
	_, invalid := hex.DecodeString(peer)
	if e != nil || len(q) != 2 || len(q["tag"]) != 1 || len(q["peer"]) != 1 || len(peer) != 64 || invalid != nil || strings.TrimSpace(tag) == "" || len(tag) > 256 || strings.IndexFunc(tag, unicode.IsControl) >= 0 {
		c.Status(http.StatusBadRequest)
		return
	}
	c.Header("Cache-Control", "no-store")
	if c.Request.Method == http.MethodPost {
		c.JSON(http.StatusOK, s.amneziawgManager.ProbePeer(c.Request.Context(), tag, peer))
		return
	}
	c.JSON(http.StatusOK, s.amneziawgManager.PeerStatus(c.Request.Context(), tag, peer))
}

func (s *Server) wgInboundCounters(c *gin.Context) {
	q, err := url.ParseQuery(c.Request.URL.RawQuery)
	tag := q.Get("tag")
	if err != nil || len(q) != 1 || len(q["tag"]) != 1 || strings.TrimSpace(tag) == "" || len(tag) > 256 || strings.IndexFunc(tag, unicode.IsControl) >= 0 {
		c.Status(http.StatusBadRequest)
		return
	}
	c.Header("Cache-Control", "no-store")
	c.JSON(http.StatusOK, s.xrayManager.WGCounters(c.Request.Context(), tag))
}
