package controller

import (
	"errors"
	"net/http"
	"strconv"
	"strings"

	"github.com/gin-gonic/gin"
	"github.com/konstpic/sharx-code/v2/web/service"
)

func registerAssistant(api *gin.RouterGroup) {
	a := &service.Assistant{}
	g := api.Group("/assistant")
	g.Use(func(c *gin.Context) {
		if p := currentPrincipal(c); p == nil || !p.Super || p.OrgId != nil {
			c.AbortWithStatusJSON(http.StatusForbidden, gin.H{"success": false, "msg": "Administrator access required"})
			return
		}
		c.Header("Cache-Control", "no-store")
		var limit int64 = 32 << 10
		if strings.HasSuffix(c.FullPath(), "/assistant/chat") {
			limit = 128 << 10
		}
		c.Request.Body = http.MaxBytesReader(c.Writer, c.Request.Body, limit)
		c.Next()
	})
	g.GET("/status", func(c *gin.Context) {
		status, err := a.Status()
		jsonObj(c, status, err)
	})
	g.POST("/provider", func(c *gin.Context) {
		var body struct {
			service.AssistantConfig
			Key *string `json:"key"`
		}
		if err := c.ShouldBindJSON(&body); err != nil {
			jsonObj(c, nil, err)
			return
		}
		err := a.Configure(body.AssistantConfig, body.Key)
		if err == nil {
			service.Audit.Record(service.Actor{Principal: currentPrincipal(c), IP: getRemoteIp(c)}, "assistant.provider", "assistant", "", "", nil, nil, "success", "")
		}
		jsonObj(c, nil, err)
	})
	g.GET("/prepared-worker", func(c *gin.Context) {
		target, saved, err := a.PreparedWorkerSettings()
		jsonObj(c, gin.H{"target": target, "saved": saved}, err)
	})
	g.POST("/prepared-worker", func(c *gin.Context) {
		var body struct {
			Target         *service.AssistantWorkerConfig `json:"target"`
			UseEnvironment bool                           `json:"useEnvironment"`
		}
		if err := c.ShouldBindJSON(&body); err != nil {
			jsonObj(c, nil, err)
			return
		}
		if (body.Target == nil) != body.UseEnvironment {
			jsonMsg(c, "Choose a worker target or deployment defaults", errors.New("invalid prepared worker settings"))
			return
		}
		err := a.ConfigurePreparedWorker(body.Target)
		if err == nil {
			service.Audit.Record(service.Actor{Principal: currentPrincipal(c), IP: getRemoteIp(c)}, "assistant.prepared_worker", "assistant", "", "", nil, nil, "success", "")
		}
		jsonObj(c, nil, err)
	})
	g.POST("/test", func(c *gin.Context) { jsonObj(c, nil, a.TestProvider(c.Request.Context())) })
	g.POST("/enable", func(c *gin.Context) {
		var body struct {
			Enabled *bool `json:"enabled" binding:"required"`
		}
		if err := c.ShouldBindJSON(&body); err != nil {
			jsonObj(c, nil, err)
			return
		}
		err := a.Enable(*body.Enabled)
		if err == nil {
			service.Audit.Record(service.Actor{Principal: currentPrincipal(c), IP: getRemoteIp(c)}, "assistant.configure", "assistant", "", "", nil, *body.Enabled, "success", "")
		}
		jsonObj(c, nil, err)
	})
	g.POST("/chat", func(c *gin.Context) {
		var body struct {
			Screen   service.AssistantScreen    `json:"screen"`
			Lang     string                     `json:"lang"`
			Previous string                     `json:"previous"`
			Messages []service.AssistantMessage `json:"messages"`
		}
		if err := c.ShouldBindJSON(&body); err != nil {
			jsonObj(c, nil, err)
			return
		}
		r, err := a.Chat(c.Request.Context(), currentPrincipal(c).UserId, dataUser(c).Id, body.Messages, body.Previous, body.Lang, body.Screen)
		jsonObj(c, r, err)
	})
	g.POST("/theme", func(c *gin.Context) {
		var body struct {
			Before string `json:"before" binding:"required"`
			Value  string `json:"value" binding:"required"`
		}
		if err := c.ShouldBindJSON(&body); err != nil {
			jsonObj(c, nil, err)
			return
		}
		value, err := a.ApplyTheme(c.Request.Context(), body.Before, body.Value)
		if err == nil {
			service.Audit.Record(service.Actor{Principal: currentPrincipal(c), IP: getRemoteIp(c)}, "assistant.theme", "setting", "panelTheme", "", body.Before, value, "success", "")
		}
		jsonObj(c, gin.H{"value": value}, err)
	})
	g.POST("/step", func(c *gin.Context) {
		var body struct {
			ID    string `json:"id" binding:"required"`
			Index *int   `json:"index" binding:"required"`
		}
		if err := c.ShouldBindJSON(&body); err != nil {
			jsonObj(c, nil, err)
			return
		}
		r, executed, err := a.Step(c.Request.Context(), currentPrincipal(c).UserId, body.ID, *body.Index)
		if err == nil && executed {
			status := "success"
			if r.Error {
				status = "failure"
			}
			service.Audit.Record(service.Actor{Principal: currentPrincipal(c), IP: getRemoteIp(c)}, "assistant."+r.Tool, "assistant", strconv.Itoa(r.ID), "", nil, nil, status, "")
		}
		jsonObj(c, r, err)
	})
}
