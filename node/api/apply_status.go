package api

import (
	"encoding/json"
	"errors"
	"net/http"
	"strings"

	"github.com/gin-gonic/gin"
	"github.com/konstpic/sharx-code/v2/logger"
	"github.com/konstpic/sharx-code/v2/node/telemt"
)

// Each requested component is independent. A failed sidecar must not prevent
// reconciliation of the others or hide that some changes already took effect.
type applyStatus struct {
	components map[string]string
	failures   []string
}

func (s *applyStatus) record(name, state, message string) {
	s.components[name] = state
	if message != "" {
		s.failures = append(s.failures, name+": "+message)
	}
}

func (s applyStatus) writeFailure(c *gin.Context) bool {
	if len(s.failures) == 0 {
		return false
	}
	code := http.StatusBadRequest
	for _, state := range s.components {
		if state == "failed" || state == "unavailable" {
			code = http.StatusInternalServerError
			break
		}
	}
	c.JSON(code, gin.H{
		"error":      strings.Join(s.failures, "; "),
		"components": s.components,
		"partial":    len(s.components) > len(s.failures),
	})
	return true
}

func applySidecar[T any](s *applyStatus, name string, raw json.RawMessage, available bool, apply func([]T) error) {
	if len(raw) == 0 || string(raw) == "null" {
		return
	}
	var payload []T
	if err := json.Unmarshal(raw, &payload); err != nil {
		s.record(name, "invalid", "invalid payload")
		return
	}
	if !available {
		s.record(name, "unavailable", "manager unavailable")
		return
	}
	if err := apply(payload); err != nil {
		// Sidecar errors may include a config fragment or an upstream response.
		// Keep details out of the panel's HTTP response and error history.
		logger.Warningf("%s: apply: %v", name, err)
		msg := "apply failed"
		if errors.Is(err, telemt.ErrExpirationUpdate) {
			msg = telemt.ErrExpirationUpdate.Error()
		}
		s.record(name, "failed", msg)
		return
	}
	s.record(name, "applied", "")
}
