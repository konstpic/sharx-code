package api

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net"
	"net/http"
	"os"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/konstpic/sharx-code/v2/config"
	"github.com/konstpic/sharx-code/v2/mesh/embedded"
	"github.com/konstpic/sharx-code/v2/util/rollout"
)

// This route requires the normal panel authentication. No Docker API is exposed to the worker.
func (s *Server) dockerRollout(c *gin.Context) {
	serveRollout(c, s.rolloutHealth, callGuard)
}

func serveRollout(c *gin.Context, health func() rollout.Result, guard func(context.Context, rollout.Request) (rollout.Result, error)) {
	var request rollout.Request
	decoder := json.NewDecoder(http.MaxBytesReader(c.Writer, c.Request.Body, 2048))
	decoder.DisallowUnknownFields()
	if decoder.Decode(&request) != nil || decoder.Decode(new(any)) != io.EOF || !request.Valid() {
		c.Status(http.StatusBadRequest)
		return
	}
	// Sample locally immediately before confirmation. If a process dropped
	// since the panel's last poll, leave the rollback timer armed.
	result := health()
	version := result.Version
	if version == "" {
		c.Status(http.StatusServiceUnavailable)
		return
	}
	if ((request.Action == "start" || request.Action == "check") && !rollout.Upgrade(version, request.Target)) ||
		(request.Action == "confirm" && version != request.Target) {
		c.Status(http.StatusConflict)
		return
	}
	if request.Minimum != nil && !request.Minimum.SatisfiedBy(result) {
		c.Status(http.StatusConflict)
		return
	}
	confirmation, err := guard(c.Request.Context(), request)
	if err != nil || confirmation.State == "" || confirmation.JobID != request.JobID {
		c.Status(http.StatusServiceUnavailable)
		return
	}
	result.JobID, result.State = confirmation.JobID, confirmation.State
	c.JSON(http.StatusOK, result)
}

func (s *Server) rolloutHealth() rollout.Result {
	var result rollout.Result
	if s.mesh != nil {
		status, err := s.mesh.Call(context.Background(), embedded.Request{Operation: "status"})
		m, ok := status.(map[string]any)
		if err != nil || !ok {
			return result
		}
		enabled, _ := m["enabled"].(bool)
		result.Mesh, _ = m["agent_running"].(bool)
		result.Etcd, _ = m["etcd_running"].(bool)
		// Refuse to treat a failed configured mesh as a healthy standalone node.
		if enabled && !result.Mesh {
			return result
		}
	}
	result.Version = config.GetVersion()
	result.Xray, _ = s.xrayManager.GetStatus()["running"].(bool)
	if s.telemtManager != nil {
		result.Telemt = s.telemtManager.RunningCount()
	}
	if s.amneziawgManager != nil {
		result.AWG = s.amneziawgManager.RunningCount()
	}
	if s.telemtWebManager != nil {
		result.Web = s.telemtWebManager.RunningCount()
	}
	return result
}

func callGuard(ctx context.Context, request rollout.Request) (result rollout.Result, err error) {
	token, err := os.ReadFile(rollout.Token)
	if err != nil || len(token) != 64 {
		return
	}
	client := http.Client{
		Timeout: 5 * time.Second,
		Transport: &http.Transport{DisableKeepAlives: true, DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
			return (&net.Dialer{}).DialContext(ctx, "unix", rollout.Socket)
		}},
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}
	body, _ := json.Marshal(request)
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, "http://guard/rollout", bytes.NewReader(body))
	if err != nil {
		return
	}
	req.Header.Set("Authorization", "Bearer "+string(token))
	resp, err := client.Do(req)
	if err != nil {
		return
	}
	defer resp.Body.Close()
	if resp.StatusCode == http.StatusOK {
		err = json.NewDecoder(io.LimitReader(resp.Body, 2048)).Decode(&result)
	}
	return
}
