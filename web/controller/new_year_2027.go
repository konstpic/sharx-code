package controller

import (
	"errors"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/konstpic/sharx-code/v2/web/service"
	"github.com/konstpic/sharx-code/v2/web/session"
)

// Never use the shared data owner, an API token or an ID supplied by the browser.
func newYearSessionUser(c *gin.Context) int {
	p := currentPrincipal(c)
	if p == nil || !p.Enabled || session.CurrentSessionID(c) == "" || (p.MFARequired && !p.MFAEnrolled && !session.MFAExempt(c)) {
		return 0
	}
	return p.UserId
}

func claimNewYear2027(c *gin.Context) {
	c.Header("Cache-Control", "no-store")
	show, err := service.ClaimNewYear2027(c.Request.Context(), newYearSessionUser(c), time.Now())
	if err != nil {
		jsonMsg(c, "", errors.New("notification unavailable"))
		return
	}
	jsonObj(c, gin.H{"show": show}, nil)
}
