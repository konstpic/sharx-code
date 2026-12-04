package controller

import (
	"net/http"
	"path"
	"strings"

	"github.com/gin-gonic/gin"
	"github.com/konstpic/sharx-code/v2/web/rbac"
	"github.com/konstpic/sharx-code/v2/web/service"
)

// Called after session/RBAC checks on panel routes or after worker authentication
// on push/pull routes. Keep saved node records for when the mode is enabled again.
func multiNodeAvailable(c *gin.Context) bool {
	on, err := (&service.SettingService{}).GetMultiNodeMode()
	if err != nil {
		c.AbortWithStatusJSON(http.StatusServiceUnavailable, gin.H{"success": false, "msg": "Could not read panel deployment mode"})
		return false
	}
	if !on {
		msg := "Enable multi-node mode in panel settings to manage workers"
		c.AbortWithStatusJSON(http.StatusConflict, gin.H{"success": false, "code": "multi_node_disabled", "msg": msg, "error": msg})
		return false
	}
	return true
}

func requireMultiNode(c *gin.Context) {
	if multiNodeAvailable(c) {
		c.Next()
	}
}

// A direct document request can bypass the menu. RSC payloads for a prefetched
// client route are handled by the corresponding Next layout guard.
func redirectStandaloneNodesPage(c *gin.Context) bool {
	route := strings.TrimPrefix(path.Clean(c.Request.URL.Path), webPanelURL(c))
	if route != "nodes" && !strings.HasPrefix(route, "nodes/") || strings.HasSuffix(route, ".txt") {
		return false
	}
	on, err := (&service.SettingService{}).GetMultiNodeMode()
	if err != nil {
		c.AbortWithStatus(http.StatusServiceUnavailable)
		return true
	}
	if on {
		return false
	}
	dest := "settings/security/"
	if can(c, rbac.SettingsRead) {
		dest = "settings/general/#multi-node-mode"
	}
	c.Header("Cache-Control", "no-store")
	c.Redirect(http.StatusFound, webPanelURL(c)+dest)
	return true
}
