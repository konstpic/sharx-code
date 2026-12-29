package controller

import (
	"errors"
	"net/http"
	"strconv"

	"github.com/gin-gonic/gin"
	"github.com/konstpic/sharx-code/v2/web/service"
)

func listRevisions(c *gin.Context) {
	c.Header("Cache-Control", "no-store")
	before, err := strconv.ParseInt(c.DefaultQuery("before", "0"), 10, 64)
	if err != nil || before < 0 {
		c.AbortWithStatus(http.StatusBadRequest)
		return
	}
	list, err := service.ListConfigRevisions(dataUser(c).Id, before)
	if err != nil {
		jsonMsg(c, "", errors.New("cannot load configuration history"))
		return
	}
	jsonObj(c, list, nil)
}
func revisionDetail(c *gin.Context) {
	c.Header("Cache-Control", "no-store")
	id, err := strconv.ParseInt(c.Param("id"), 10, 64)
	if err != nil || id <= 0 {
		c.AbortWithStatus(http.StatusBadRequest)
		return
	}
	row, err := service.GetConfigRevision(dataUser(c).Id, id)
	if err != nil {
		c.AbortWithStatus(http.StatusNotFound)
		return
	}
	jsonObj(c, row, nil)
}

func restoreRevision(c *gin.Context) {
	c.Header("Cache-Control", "no-store")
	id, err := strconv.ParseInt(c.Param("id"), 10, 64)
	var input struct {
		CurrentHash string `json:"currentHash" binding:"required,len=64"`
	}
	if err != nil || id <= 0 || c.ShouldBindJSON(&input) != nil {
		c.AbortWithStatus(http.StatusBadRequest)
		return
	}
	row, err := service.RestoreConfigRevision(actorOf(c), dataUser(c).Id, id, input.CurrentHash)
	if errors.Is(err, service.ErrRevisionConflict) {
		c.AbortWithStatusJSON(http.StatusConflict, gin.H{"success": false, "msg": err.Error()})
		return
	}
	if err != nil {
		jsonMsg(c, "", errors.New("cannot restore configuration"))
		return
	}
	failed := false
	if row.ProfileID != nil {
		ids, e := (&service.XrayCoreConfigProfileService{}).GetNodesForProfile(*row.ProfileID)
		failed = e != nil || (&service.XrayService{}).ApplyWorkerConfigToNodeIDs(ids) != nil
	}
	jsonObj(c, gin.H{"syncFailed": failed}, nil)
}
