package api

import (
	"encoding/json"
	"io"
	"net/http"

	"github.com/gin-gonic/gin"
	"github.com/konstpic/sharx-code/v2/node/amneziawg"
)

func (s *Server) setAWGMTU(c *gin.Context) {
	var req amneziawg.MTUChange
	dec := json.NewDecoder(http.MaxBytesReader(c.Writer, c.Request.Body, 2048))
	dec.DisallowUnknownFields()
	if dec.Decode(&req) != nil || dec.Decode(new(any)) != io.EOF || req.Tag == "" || len(req.Tag) > 256 {
		c.Status(http.StatusBadRequest)
		return
	}
	if err := s.amneziawgManager.ChangeMTU(c.Request.Context(), req); err != nil {
		c.Status(http.StatusConflict)
		return
	}
	c.JSON(http.StatusOK, gin.H{"mtu": req.To})
}
