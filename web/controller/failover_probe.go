package controller

import (
	"encoding/json"
	"errors"
	"io"
	"net/http"

	"github.com/gin-gonic/gin"
	"github.com/konstpic/sharx-code/v2/web/service"
)

func (a *SettingController) getFailoverProbe(c *gin.Context) {
	probe, err := a.settingService.ReadFailoverProbe()
	jsonObj(c, probe, err)
}

func (a *SettingController) updateFailoverProbe(c *gin.Context) {
	var patch service.FailoverProbePatch
	decoder := json.NewDecoder(http.MaxBytesReader(c.Writer, c.Request.Body, 8192))
	decoder.DisallowUnknownFields()
	if decoder.Decode(&patch) != nil || decoder.Decode(new(any)) != io.EOF {
		jsonMsg(c, "Invalid failover probe settings", errors.New("expected a JSON object with destination, interval or timeout"))
		return
	}
	jsonMsg(c, "Failover probe settings", a.settingService.WithActor(actorOf(c)).UpdateFailoverProbe(patch))
}
