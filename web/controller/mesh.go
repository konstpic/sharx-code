package controller

import (
	"encoding/json"
	"net/http"

	"github.com/gin-gonic/gin"
	"github.com/konstpic/sharx-code/v2/web/service"
)

// Mesh routes inherit session/API-token authentication and RBAC from XUIController.
// The mode guard is separate: possessing a permission must not enable mesh in standalone mode.
func NewMeshController(g *gin.RouterGroup) {
	g.Use(requireMultiNode)
	g.Use(func(c *gin.Context) {
		u := dataUser(c)
		if u == nil || u.OrgId != nil {
			c.AbortWithStatusJSON(http.StatusForbidden, gin.H{"success": false, "msg": "Mesh относится к общей инфраструктуре панели"})
			return
		}
		c.Next()
	})
	g.GET("/status", func(c *gin.Context) {
		out, e := service.MeshAction(c.Request.Context(), "status", nil)
		jsonObj(c, out, e)
	})
	g.GET("/probe-presets", func(c *gin.Context) {
		out, e := service.MeshProbePresets(c.Request.Context())
		if e != nil {
			jsonMsg(c, e.Error(), e)
			return
		}
		jsonObj(c, out, nil)
	})
	g.POST("/inbound/create", func(c *gin.Context) {
		var req service.MeshInboundRequest
		if e := c.ShouldBindJSON(&req); e != nil {
			jsonMsg(c, "Неверные параметры", e)
			return
		}
		out, e := service.MeshCreateInbound(c.Request.Context(), req)
		if e != nil {
			jsonMsg(c, e.Error(), e)
			return
		}
		jsonObj(c, out, nil)
	})
	g.POST("/settings", func(c *gin.Context) {
		var settings service.MeshSettings
		if e := c.ShouldBindJSON(&settings); e != nil {
			jsonMsg(c, "Неверные настройки mesh", e)
			return
		}
		if e := service.SaveMeshConfig(settings); e != nil {
			jsonObj(c, settings, e)
			return
		}
		// The stored settings, not the request: a field the request left out
		// inherits the stored value, and the client must see what now applies.
		saved, e := service.MeshConfig()
		jsonObj(c, saved, e)
	})
	g.POST("/ssh-hostkey", func(c *gin.Context) {
		var q struct {
			NodeID int `json:"nodeId"`
			Port   int `json:"port"`
		}
		if e := c.ShouldBindJSON(&q); e != nil {
			jsonMsg(c, "Неверный запрос", e)
			return
		}
		n, e := (&service.NodeService{}).GetNode(q.NodeID)
		if e != nil {
			jsonMsg(c, "Нода не найдена", e)
			return
		}
		host := service.MeshNodeHost(n.Address)
		fp, kt, e := service.ProbeSSHHostKey(host, q.Port)
		jsonObj(c, gin.H{"fingerprint": fp, "keyType": kt, "host": host}, e)
	})
	g.POST("/action/:action", func(c *gin.Context) {
		action := c.Param("action")
		allowed := map[string]bool{"enroll": true, "bootstrap": true, "remove": true, "etcd": true, "flags": true, "relay": true, "probe": true, "pin": true}
		if !allowed[action] {
			c.AbortWithStatus(http.StatusNotFound)
			return
		}
		var body json.RawMessage
		if e := c.ShouldBindJSON(&body); e != nil {
			jsonMsg(c, "Неверный запрос mesh", e)
			return
		}
		out, e := service.MeshAction(c.Request.Context(), action, body)
		jsonObj(c, out, e)
	})
}
