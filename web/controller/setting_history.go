package controller

import (
	"errors"
	"net/http"
	"strconv"

	"github.com/gin-gonic/gin"
	"github.com/konstpic/sharx-code/v2/web/service"
)

func (a *SettingController) settingHistory(c *gin.Context) {
	c.Header("Cache-Control", "no-store")
	rows, err := a.settingService.SettingHistory()
	if err != nil {
		jsonMsg(c, "", errors.New("settings history unavailable"))
		return
	}
	jsonObj(c, rows, nil)
}
func (a *SettingController) settingDetail(c *gin.Context) {
	c.Header("Cache-Control", "no-store")
	id, err := strconv.ParseInt(c.Param("id"), 10, 64)
	if err != nil || id <= 0 {
		c.AbortWithStatus(http.StatusBadRequest)
		return
	}
	detail, err := a.settingService.PreviewSettings(id)
	if err != nil {
		c.AbortWithStatus(http.StatusNotFound)
		return
	}
	jsonObj(c, detail, nil)
}
func (a *SettingController) restoreSettings(c *gin.Context) {
	c.Header("Cache-Control", "no-store")
	id, err := strconv.ParseInt(c.Param("id"), 10, 64)
	var input struct {
		CurrentHash string   `json:"currentHash" binding:"required,len=64"`
		Fields      []string `json:"fields" binding:"required,min=1,max=150,dive,required,max=120"`
	}
	c.Request.Body = http.MaxBytesReader(c.Writer, c.Request.Body, 32<<10)
	if err != nil || id <= 0 || c.ShouldBindJSON(&input) != nil {
		c.AbortWithStatus(http.StatusBadRequest)
		return
	}
	err = a.settingService.WithActor(actorOf(c)).RestoreSettings(id, input.CurrentHash, input.Fields)
	if errors.Is(err, service.ErrRevisionConflict) {
		c.AbortWithStatusJSON(http.StatusConflict, gin.H{"success": false, "msg": err.Error()})
		return
	}
	if err != nil {
		jsonMsg(c, "", errors.New("selected settings cannot be restored"))
		return
	}
	jsonObj(c, gin.H{"restored": len(input.Fields)}, nil)
}
