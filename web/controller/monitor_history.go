package controller

import (
	"errors"
	"net/http"
	"strconv"
	"time"

	"github.com/gin-gonic/gin"
	"gorm.io/gorm"
)

func (a *ServerController) monitorHistory(c *gin.Context) {
	c.Header("Cache-Control", "no-store")
	hours, err := strconv.Atoi(c.DefaultQuery("hours", "24"))
	if err != nil || (hours != 1 && hours != 6 && hours != 24 && hours != 168) {
		c.AbortWithStatus(http.StatusBadRequest)
		return
	}
	nodeID := 0
	if raw, ok := c.GetQuery("nodeId"); ok {
		v, err := strconv.ParseInt(raw, 10, 32)
		if err != nil || v <= 0 {
			c.AbortWithStatus(http.StatusBadRequest)
			return
		}
		nodeID = int(v)
	}
	h, err := a.serverService.MonitorHistory(c.Request.Context(), hours, nodeID, time.Now())
	if errors.Is(err, gorm.ErrRecordNotFound) {
		c.AbortWithStatus(http.StatusNotFound)
		return
	}
	if err != nil {
		jsonMsg(c, "", errors.New("monitor history unavailable"))
		return
	}
	jsonObj(c, h, nil)
}
