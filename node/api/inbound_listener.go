package api

import (
	"net/http"
	"net/url"
	"strings"
	"unicode"

	"github.com/gin-gonic/gin"
)

func (s *Server) inboundListener(c *gin.Context) {
	query, err := url.ParseQuery(c.Request.URL.RawQuery)
	tags := query["tag"]
	if err != nil || len(query) != 1 || len(tags) != 1 || strings.TrimSpace(tags[0]) == "" || len(tags[0]) > 256 || strings.IndexFunc(tags[0], unicode.IsControl) >= 0 {
		c.JSON(http.StatusBadRequest, gin.H{"error": "one exact inbound tag is required"})
		return
	}
	c.JSON(http.StatusOK, s.xrayManager.InboundListener(tags[0]))
}
