// Package service provides Node management service for multi-node architecture.
package service

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"github.com/konstpic/sharx-code/v2/util/xraycore"
	"io"
	"mime/multipart"
	"net/http"
	"net/url"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/google/uuid"
	"github.com/konstpic/sharx-code/v2/database"
	"github.com/konstpic/sharx-code/v2/database/model"
	"github.com/konstpic/sharx-code/v2/logger"
	"github.com/konstpic/sharx-code/v2/node/telemtweb"
	"github.com/konstpic/sharx-code/v2/util/common"
	"github.com/konstpic/sharx-code/v2/util/dockerupdater"
	"github.com/konstpic/sharx-code/v2/util/finalmask"
	"github.com/konstpic/sharx-code/v2/xray"

	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

// NodeService provides business logic for managing nodes in multi-node mode.
//
// sshProvisionMu/sshProvisionTasks back the in-memory task store for automatic SSH node
// installs (see node_ssh_provision.go) — mirrors ServerService's geofileTasks pattern. This
// only works as shared state when callers use the same long-lived NodeService instance (e.g.
// NodeController.nodeService); throwaway `NodeService{}` locals elsewhere in this package don't
// need it and are unaffected.
type NodeService struct {
	sshProvisionMu    sync.Mutex
	sshProvisionTasks map[string]*NodeSSHProvisionTask
}

const workerConfigRecoverMinInterval = 3 * time.Minute

var (
	workerConfigRecoverMu sync.Mutex
	workerConfigRecoverAt = make(map[int]time.Time)
)

// pinnedVersionRecoverMinInterval rate-limits automatic reinstalls so a node stuck at a version
// mismatch we can't fix (e.g. the pinned release was pulled from GitHub) doesn't get hammered
// with repeated downloads every health-check tick.
const pinnedVersionRecoverMinInterval = 10 * time.Minute

var (
	pinnedVersionRecoverMu sync.Mutex
	pinnedVersionRecoverAt = make(map[int]time.Time)
)

// ErrNodeNeedsReregistration is returned when the node is online but JWT auth to the node API fails.
type ErrNodeNeedsReregistration struct {
	NodeName string
}

func (e *ErrNodeNeedsReregistration) Error() string {
	return fmt.Sprintf("node '%s' needs to be re-paired (panel cannot authenticate to the node API)", e.NodeName)
}

// GetAllNodes retrieves all nodes from the database.
func (s *NodeService) GetAllNodes() ([]*model.Node, error) {
	db := database.GetDB()
	var nodes []*model.Node
	err := db.Order("sort_order ASC, id ASC").Find(&nodes).Error
	return nodes, err
}

// GetNodesByTrafficResetDay returns nodes configured to reset on the given day of month (1-31).
func (s *NodeService) GetNodesByTrafficResetDay(day int) ([]*model.Node, error) {
	if day < 1 || day > 31 {
		return nil, nil
	}
	db := database.GetDB()
	var nodes []*model.Node
	err := db.Where("traffic_reset_day = ?", day).Find(&nodes).Error
	return nodes, err
}

// WaitForEnabledNodesOnline polls worker health until every enabled node is online or ctx expires.
func (s *NodeService) WaitForEnabledNodesOnline(ctx context.Context, pollEvery time.Duration) error {
	if pollEvery <= 0 {
		pollEvery = 3 * time.Second
	}

	for {
		nodes, err := s.GetAllNodes()
		if err != nil {
			return err
		}

		pending := 0
		for _, node := range nodes {
			if node == nil || !node.Enable {
				continue
			}
			status, _, err := s.CheckNodeStatus(node)
			if err != nil || status != "online" {
				pending++
				logger.Debugf("Docker update: waiting for node %s (status=%s err=%v)", node.Name, status, err)
			}
		}

		if pending == 0 {
			return nil
		}

		select {
		case <-ctx.Done():
			return fmt.Errorf("timeout waiting for %d worker(s) to come online: %w", pending, ctx.Err())
		case <-time.After(pollEvery):
		}
	}
}

// GetNode retrieves a node by ID.
func (s *NodeService) GetNode(id int) (*model.Node, error) {
	db := database.GetDB()
	var node model.Node
	err := db.First(&node, id).Error
	if err != nil {
		return nil, err
	}
	return &node, nil
}

var pushAddressPortRe = regexp.MustCompile(`:(\d+)(?:/|$)`)

func extractPortForPush(address string) string {
	matches := pushAddressPortRe.FindStringSubmatch(address)
	if len(matches) > 1 {
		return matches[1]
	}
	return ""
}

// FindNodeByPushAddress matches a node row by the URL the worker sends in log/geo push.
// Strategy:
// 1) Exact normalized URL match
// 2) Port-only fallback ONLY when it uniquely identifies one node
//
// Returning the first node by port is unsafe in multi-node setups where many workers
// use the same API port (e.g. 8080) and can collapse all pushes to node id=1.
func (s *NodeService) FindNodeByPushAddress(nodeAddress string) (*model.Node, error) {
	nodes, err := s.GetAllNodes()
	if err != nil {
		return nil, err
	}
	reqAddr := strings.TrimSuffix(strings.TrimSpace(nodeAddress), "/")
	reqPort := extractPortForPush(reqAddr)

	// Exact match first.
	for _, n := range nodes {
		nodeAddr := strings.TrimSuffix(strings.TrimSpace(n.Address), "/")
		if nodeAddr == reqAddr {
			return n, nil
		}
	}

	// Port fallback only when unambiguous.
	if reqPort != "" {
		var byPort []*model.Node
		for _, n := range nodes {
			nodeAddr := strings.TrimSuffix(strings.TrimSpace(n.Address), "/")
			nodePort := extractPortForPush(nodeAddr)
			if nodePort != "" && nodePort == reqPort {
				byPort = append(byPort, n)
			}
		}
		if len(byPort) == 1 {
			return byPort[0], nil
		}
		if len(byPort) > 1 {
			logger.Warningf("node push address %q matched %d nodes by port %s; exact address match required",
				reqAddr, len(byPort), reqPort)
		}
	}
	return nil, nil
}

// UpdateNodeGeography updates approximate lat/lon from an IP lookup (node worker or future refresh).
func (s *NodeService) UpdateNodeGeography(id int, lat, lng float64, source string) error {
	now := time.Now().Unix()
	return database.GetDB().Model(&model.Node{}).Where("id = ?", id).Updates(map[string]interface{}{
		"geo_lat":        lat,
		"geo_lng":        lng,
		"geo_updated_at": now,
		"geo_source":     source,
	}).Error
}

// nodeRequestBaseURL is the base URL the panel uses for requests to a node.
// With ip_version=ipv6 and a configured AddressIPv6 the IPv6 URL is used; every
// other preference keeps the primary Address (the subscription-facing address).
func nodeRequestBaseURL(n *model.Node) string {
	if n == nil {
		return ""
	}
	raw := strings.TrimSpace(n.Address)
	if model.NormalizeIPVersion(n.IPVersion) == model.IPVersionIPv6 {
		if v6 := strings.TrimSpace(n.AddressIPv6); v6 != "" {
			raw = v6
		}
	}
	if raw == "" {
		return ""
	}
	// Parse host:port as an authority. Without a scheme url.Parse rejects
	// bracketed IPv6 and mistakes a DNS hostname followed by ':' for a scheme.
	if !strings.Contains(raw, "://") {
		scheme := "http://"
		if n.UseTLS {
			scheme = "https://"
		}
		raw = scheme + raw
	}
	u, err := url.Parse(raw)
	if err != nil {
		return raw
	}
	trim := func(s string) string { return strings.TrimRight(s, "/") }

	if n.IsPairingMode() {
		return trim(u.String())
	}
	if n.UseTLS && u.Scheme == "http" {
		u.Scheme = "https"
	} else if !n.UseTLS && u.Scheme == "https" {
		u.Scheme = "http"
	}
	return trim(u.String())
}

// AddNode creates a new node (pairing-only; use PrepareNodePairing before insert).
func (s *NodeService) AddNode(node *model.Node) error {
	// Validate node name length (spaces count as characters)
	if len(node.Name) > 50 {
		return common.NewError("Node name exceeds maximum length of 50 characters (spaces count as characters)")
	}

	// Trim whitespace from name
	node.Name = strings.TrimSpace(node.Name)
	node.AddressIPv6 = strings.TrimSpace(node.AddressIPv6)
	node.IPVersion = model.NormalizeIPVersion(node.IPVersion)

	db := database.GetDB()
	return db.Create(node).Error
}

func (s *NodeService) setNodeAuthHeader(node *model.Node, req *http.Request) error {
	tok, err := s.bearerTokenForNode(node)
	if err != nil {
		return err
	}
	req.Header.Set("Authorization", "Bearer "+tok)
	return nil
}

func authDebugPrefix(_ *model.Node) string {
	return "jwt"
}

// UpdateNode updates an existing node.
// Only updates fields that are provided (non-empty for strings, non-zero for integers).
func (s *NodeService) UpdateNode(node *model.Node) error {
	defer TriggerHostSync()
	db := database.GetDB()

	// Get existing node to preserve fields that are not being updated
	existingNode, err := s.GetNode(node.Id)
	if err != nil {
		return fmt.Errorf("failed to get existing node: %w", err)
	}

	// Update only provided fields
	updates := make(map[string]interface{})

	if node.Name != "" {
		// Validate node name length (spaces count as characters)
		if len(node.Name) > 50 {
			return common.NewError("Node name exceeds maximum length of 50 characters (spaces count as characters)")
		}
		// Trim whitespace from name
		updates["name"] = strings.TrimSpace(node.Name)
	}

	if node.Address != "" {
		updates["address"] = node.Address
	}
	// Dual-stack API addressing: an empty IPVersion means "not provided" (partial
	// updates keep the stored value). address_ipv6 is written only when the caller
	// provided the field (AddressIPv6Set): an omitted field keeps the stored value, an
	// empty provided value clears it. Requested values are written as is, never compared
	// against the earlier read (existingNode): a value that matches the stale snapshot
	// must still be written, otherwise a concurrent save would silently win.
	if v := strings.TrimSpace(node.IPVersion); v != "" {
		updates["ip_version"] = model.NormalizeIPVersion(v)
	}
	if node.AddressIPv6Set {
		updates["address_ipv6"] = strings.TrimSpace(node.AddressIPv6)
	}

	// Update TLS settings if provided
	updates["use_tls"] = node.UseTLS
	// Compare against the row being updated, not an earlier read. Omitted
	// addresses are unchanged, and an unrelated edit keeps the last check.
	updates["ip_check"] = gorm.Expr(
		"CASE WHEN (? OR address = ?) AND (? OR address_ipv6 = ?) AND use_tls = ? THEN ip_check ELSE '' END",
		node.Address == "", node.Address, !node.AddressIPv6Set, strings.TrimSpace(node.AddressIPv6), node.UseTLS)
	if node.CertPath != "" {
		updates["cert_path"] = node.CertPath
	}
	if node.KeyPath != "" {
		updates["key_path"] = node.KeyPath
	}
	updates["insecure_tls"] = node.InsecureTLS

	// Update traffic limit if provided (can be 0 for unlimited)
	if node.TrafficLimitGB >= 0 && node.TrafficLimitGB != existingNode.TrafficLimitGB {
		updates["traffic_limit_gb"] = node.TrafficLimitGB
	}
	if node.TrafficResetDay >= 0 && node.TrafficResetDay <= 31 && node.TrafficResetDay != existingNode.TrafficResetDay {
		updates["traffic_reset_day"] = node.TrafficResetDay
	}

	// Update declared uplink bandwidth if provided (0 = unknown, excludes the node from load-based auto-weighting).
	if node.BandwidthMbps >= 0 && node.BandwidthMbps != existingNode.BandwidthMbps {
		updates["bandwidth_mbps"] = node.BandwidthMbps
	}

	// Update status, response_time, and last_check if provided (these are usually set by health checks, not user edits)
	if node.Status != "" && node.Status != existingNode.Status {
		updates["status"] = node.Status
	}

	if node.ResponseTime > 0 && node.ResponseTime != existingNode.ResponseTime {
		updates["response_time"] = node.ResponseTime
	} else if node.ResponseTime == 0 && existingNode.ResponseTime > 0 {
		// Allow resetting to 0 (e.g., on error)
		updates["response_time"] = 0
	}

	if node.LastCheck > 0 && node.LastCheck != existingNode.LastCheck {
		updates["last_check"] = node.LastCheck
	}

	// If no fields to update, return early
	if len(updates) == 0 {
		return nil
	}

	// Update only the specified fields
	return db.Model(existingNode).Updates(updates).Error
}

// DeleteNode deletes a node by ID.
// This will cascade delete all InboundNodeMapping entries for this node.
func (s *NodeService) DeleteNode(id int) error {
	if e := meshDeletionGuard(fmt.Sprint("node-", id)); e != nil {
		return e
	}
	defer TriggerHostSync()
	db := database.GetDB()

	// Delete all node mappings for this node (cascade delete)
	err := db.Where("node_id = ?", id).Delete(&model.InboundNodeMapping{}).Error
	if err != nil {
		return err
	}

	// Delete the node itself
	if err := db.Delete(&model.Node{}, id).Error; err != nil {
		return err
	}
	resetNodeHealthTgHysteresis(id)
	nodeCoreAlerts.resetNode(id)
	return nil
}

// SetNodeEnabled sets the node's enabled flag in the database.
// Column `enable` is BOOLEAN (migration 0033); use bool — pgx cannot encode int into bool.
func (s *NodeService) SetNodeEnabled(id int, enable bool) error {
	return database.GetDB().Model(&model.Node{}).Where("id = ?", id).Update("enable", enable).Error
}

// SetNodeXrayState persists worker Xray state (running | stopped | error | unknown).
func (s *NodeService) SetNodeXrayState(id int, state string) error {
	st := strings.TrimSpace(strings.ToLower(state))
	switch st {
	case model.NodeXrayRunning, model.NodeXrayStopped, model.NodeXrayError, model.NodeXrayUnknown:
	default:
		st = model.NodeXrayUnknown
	}
	return database.GetDB().Model(&model.Node{}).Where("id = ?", id).Update("xray_state", st).Error
}

// SetNodeXrayVersion persists the cached Xray version string from the worker.
// Pass an empty string to clear (e.g. when the node goes offline).
func (s *NodeService) SetNodeXrayVersion(id int, version string) error {
	return database.GetDB().Model(&model.Node{}).Where("id = ?", id).Update("xray_version", version).Error
}

// SetNodeXrayBuild persists the Xray release the worker reports as installed (empty = not reported).
func (s *NodeService) SetNodeXrayBuild(id int, build string) error {
	return database.GetDB().Model(&model.Node{}).Where("id = ?", id).Update("xray_build", build).Error
}

// SetNodeWorkerVersion persists the cached SharX worker build string from the node API (sharxVersion).
func (s *NodeService) SetNodeWorkerVersion(id int, version string) error {
	return database.GetDB().Model(&model.Node{}).Where("id = ?", id).Update("worker_version", version).Error
}

// SetNodeTelemtVersion persists the cached Telemt version string from the worker.
func (s *NodeService) SetNodeTelemtVersion(id int, version string) error {
	return database.GetDB().Model(&model.Node{}).Where("id = ?", id).Update("telemt_version", version).Error
}

// SetNodeXrayPinnedVersion records the Xray version an admin explicitly installed, so it can be
// re-asserted if the worker ever reports something else (e.g. after losing its bin volume on an
// image update). Pass an empty string to unpin (worker keeps whatever it already has).
func (s *NodeService) SetNodeXrayPinnedVersion(id int, version string) error {
	return database.GetDB().Model(&model.Node{}).Where("id = ?", id).Update("xray_pinned_version", version).Error
}

// SetNodeTelemtPinnedVersion records the Telemt version an admin explicitly installed; see
// SetNodeXrayPinnedVersion.
func (s *NodeService) SetNodeTelemtPinnedVersion(id int, version string) error {
	return database.GetDB().Model(&model.Node{}).Where("id = ?", id).Update("telemt_pinned_version", version).Error
}

// SetNodeTelemtState persists worker Telemt sidecar state (running | stopped | unknown).
func (s *NodeService) SetNodeTelemtState(id int, state string) error {
	st := strings.TrimSpace(strings.ToLower(state))
	switch st {
	case model.NodeTelemtRunning, model.NodeTelemtStopped, model.NodeTelemtUnknown:
	default:
		st = model.NodeTelemtUnknown
	}
	return database.GetDB().Model(&model.Node{}).Where("id = ?", id).Update("telemt_state", st).Error
}

func statusMapRunning(v interface{}) bool {
	switch x := v.(type) {
	case bool:
		return x
	case float64:
		return x != 0
	default:
		return false
	}
}

// SetNodeAmneziaWgState persists worker AmneziaWG sidecar state (running | stopped | unknown).
func (s *NodeService) SetNodeAmneziaWgState(id int, state string) error {
	st := strings.TrimSpace(strings.ToLower(state))
	switch st {
	case model.NodeAmneziaWgRunning, model.NodeAmneziaWgStopped, model.NodeAmneziaWgUnknown:
	default:
		st = model.NodeAmneziaWgUnknown
	}
	return database.GetDB().Model(&model.Node{}).Where("id = ?", id).Update("amneziawg_state", st).Error
}

func statusMapAmneziaWgRunning(st map[string]interface{}) bool {
	if st == nil {
		return false
	}
	if v, ok := st["amneziawgRunning"]; ok {
		return statusMapRunning(v)
	}
	if v, ok := st["amneziawgCount"]; ok {
		switch x := v.(type) {
		case float64:
			return x > 0
		case int:
			return x > 0
		case int64:
			return x > 0
		}
	}
	return false
}

// RefreshNodeAmneziaWgStateFromWorker sets amneziawg_state from GET /api/v1/status (or unknown on old workers / errors).
func (s *NodeService) RefreshNodeAmneziaWgStateFromWorker(node *model.Node) error {
	if node == nil {
		return nil
	}
	if !node.Enable {
		return s.SetNodeAmneziaWgState(node.Id, model.NodeAmneziaWgStopped)
	}
	st, err := s.GetNodeStatus(node)
	if err != nil {
		return s.SetNodeAmneziaWgState(node.Id, model.NodeAmneziaWgUnknown)
	}
	_, hasTR := st["amneziawgRunning"]
	_, hasTC := st["amneziawgCount"]
	if !hasTR && !hasTC {
		return s.SetNodeAmneziaWgState(node.Id, model.NodeAmneziaWgUnknown)
	}
	if statusMapAmneziaWgRunning(st) {
		return s.SetNodeAmneziaWgState(node.Id, model.NodeAmneziaWgRunning)
	}
	return s.SetNodeAmneziaWgState(node.Id, model.NodeAmneziaWgStopped)
}

// StopAmneziaWgOnNode stops AmneziaWG sidecars on the worker without stopping Xray.
func (s *NodeService) StopAmneziaWgOnNode(node *model.Node) (err error) {
	defer logNodeAction(node, "amneziawg", "stop", time.Now())(&err)
	if node == nil {
		return fmt.Errorf("node is nil")
	}
	client, err := s.createHTTPClient(node, 30*time.Second)
	if err != nil {
		return err
	}
	url := fmt.Sprintf("%s/api/v1/stop-amneziawg", nodeRequestBaseURL(node))
	req, err := http.NewRequest("POST", url, nil)
	if err != nil {
		return err
	}
	if err := s.setNodeAuthHeader(node, req); err != nil {
		return err
	}
	resp, err := client.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	body, _ := io.ReadAll(resp.Body)
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("stop-amneziawg: HTTP %d: %s", resp.StatusCode, string(body))
	}
	_ = s.SetNodeAmneziaWgState(node.Id, model.NodeAmneziaWgStopped)
	return nil
}

// RestartAmneziaWgOnNode restarts AmneziaWG sidecars on the worker (last applied payloads).
func (s *NodeService) RestartAmneziaWgOnNode(node *model.Node) (err error) {
	defer logNodeAction(node, "amneziawg", "restart", time.Now())(&err)
	if node == nil {
		return fmt.Errorf("node is nil")
	}
	client, err := s.createHTTPClient(node, 60*time.Second)
	if err != nil {
		return err
	}
	url := fmt.Sprintf("%s/api/v1/restart-amneziawg", nodeRequestBaseURL(node))
	req, err := http.NewRequest("POST", url, nil)
	if err != nil {
		return err
	}
	if err := s.setNodeAuthHeader(node, req); err != nil {
		return err
	}
	resp, err := client.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	body, _ := io.ReadAll(resp.Body)
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("restart-amneziawg: HTTP %d: %s", resp.StatusCode, string(body))
	}
	_ = s.RefreshNodeAmneziaWgStateFromWorker(node)
	return nil
}

func statusMapTelemtRunning(st map[string]interface{}) bool {
	if st == nil {
		return false
	}
	if v, ok := st["telemtRunning"]; ok {
		return statusMapRunning(v)
	}
	if v, ok := st["telemtCount"]; ok {
		switch x := v.(type) {
		case float64:
			return x > 0
		case int:
			return x > 0
		case int64:
			return x > 0
		}
	}
	return false
}

func extractNodeXrayVersion(status map[string]interface{}) string {
	if status == nil {
		return ""
	}
	tryVersion := func(v interface{}) string {
		s, ok := v.(string)
		if !ok {
			return ""
		}
		s = strings.TrimSpace(s)
		if s == "" || strings.EqualFold(s, "unknown") {
			return ""
		}
		return s
	}
	if v := tryVersion(status["version"]); v != "" {
		return v
	}
	if v := tryVersion(status["xrayVersion"]); v != "" {
		return v
	}
	return ""
}

func extractNodeWorkerVersion(status map[string]interface{}) string {
	if status == nil {
		return ""
	}
	for _, key := range []string{"sharxVersion", "workerVersion"} {
		v, ok := status[key].(string)
		if !ok {
			continue
		}
		v = strings.TrimSpace(v)
		if v != "" && !strings.EqualFold(v, "unknown") {
			return v
		}
	}
	return ""
}

func extractNodeTelemtVersion(status map[string]interface{}) string {
	if status == nil {
		return ""
	}
	v, ok := status["telemtVersion"].(string)
	if !ok {
		return ""
	}
	v = strings.TrimSpace(v)
	if v == "" || strings.EqualFold(v, "unknown") {
		return ""
	}
	return v
}

// RefreshNodeXrayStateFromWorker sets xray_state (and caches xray_version, worker_version) from GET /api/v1/status on the worker.
func (s *NodeService) RefreshNodeXrayStateFromWorker(node *model.Node) error {
	if node == nil {
		return nil
	}
	if !node.Enable {
		_ = s.SetNodeXrayVersion(node.Id, "")
		_ = s.SetNodeWorkerVersion(node.Id, "")
		return s.SetNodeXrayState(node.Id, model.NodeXrayStopped)
	}
	st, err := s.GetNodeStatus(node)
	if err != nil {
		if node.Status == "online" {
			return s.SetNodeXrayState(node.Id, model.NodeXrayError)
		}
		return s.SetNodeXrayState(node.Id, model.NodeXrayUnknown)
	}

	// Cache version from /api/v1/status (and keep compatibility with alternate payload keys).
	version := extractNodeXrayVersion(st)
	health, hErr := s.GetNodePublicHealth(node)
	if hErr != nil {
		health = nil
	}
	if version == "" && health != nil {
		// Fallback to public /health payload for older/newer worker payload variants.
		v := strings.TrimSpace(health.XrayVersion)
		if v != "" && !strings.EqualFold(v, "unknown") {
			version = v
		}
	}
	_ = s.SetNodeXrayVersion(node.Id, version)
	if health != nil {
		// Workers that predate the field send nothing: the build stays empty and is never enforced.
		_ = s.SetNodeXrayBuild(node.Id, strings.TrimSpace(health.XrayBuild))
	}
	_ = s.SetNodeWorkerVersion(node.Id, extractNodeWorkerVersion(st))
	// Interface addresses reported by the worker (IPv4/IPv6), shown next to the node's IP check.
	s.SetNodeInterfacesFromStatus(node.Id, st)

	if statusMapRunning(st["running"]) {
		return s.SetNodeXrayState(node.Id, model.NodeXrayRunning)
	}
	return s.SetNodeXrayState(node.Id, model.NodeXrayStopped)
}

// RefreshNodeTelemtStateFromWorker sets telemt_state from GET /api/v1/status (or unknown on old workers / errors).
func (s *NodeService) RefreshNodeTelemtStateFromWorker(node *model.Node) error {
	if node == nil {
		return nil
	}
	if !node.Enable {
		_ = s.SetNodeTelemtVersion(node.Id, "")
		return s.SetNodeTelemtState(node.Id, model.NodeTelemtStopped)
	}
	st, err := s.GetNodeStatus(node)
	if err != nil {
		return s.SetNodeTelemtState(node.Id, model.NodeTelemtUnknown)
	}
	telemtVersion := extractNodeTelemtVersion(st)
	_, hasTR := st["telemtRunning"]
	_, hasTC := st["telemtCount"]
	if !hasTR && !hasTC {
		_ = s.SetNodeTelemtVersion(node.Id, telemtVersion)
		return s.SetNodeTelemtState(node.Id, model.NodeTelemtUnknown)
	}
	if statusMapTelemtRunning(st) {
		_ = s.SetNodeTelemtVersion(node.Id, telemtVersion)
		return s.SetNodeTelemtState(node.Id, model.NodeTelemtRunning)
	}
	_ = s.SetNodeTelemtVersion(node.Id, telemtVersion)
	return s.SetNodeTelemtState(node.Id, model.NodeTelemtStopped)
}

// StopXrayOnNode stops the Xray core on the worker via stop-xray. Telemt status is refreshed from the node (Telemt keeps running unless stopped separately).
func (s *NodeService) StopXrayOnNode(node *model.Node) (err error) {
	defer logNodeAction(node, "xray", "stop", time.Now())(&err)
	if node == nil {
		return fmt.Errorf("node is nil")
	}
	client, err := s.createHTTPClient(node, 30*time.Second)
	if err != nil {
		return err
	}
	url := fmt.Sprintf("%s/api/v1/stop-xray", nodeRequestBaseURL(node))
	req, err := http.NewRequest("POST", url, nil)
	if err != nil {
		return err
	}
	if err := s.setNodeAuthHeader(node, req); err != nil {
		return err
	}
	resp, err := client.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	body, _ := io.ReadAll(resp.Body)
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("stop-xray: HTTP %d: %s", resp.StatusCode, string(body))
	}
	_ = s.SetNodeXrayState(node.Id, model.NodeXrayStopped)
	_ = s.RefreshNodeTelemtStateFromWorker(node)
	_ = s.RefreshNodeAmneziaWgStateFromWorker(node)
	return nil
}

// StopTelemtOnNode stops Telemt sidecars on the worker without stopping Xray.
func (s *NodeService) StopTelemtOnNode(node *model.Node) (err error) {
	defer logNodeAction(node, "telemt", "stop", time.Now())(&err)
	if node == nil {
		return fmt.Errorf("node is nil")
	}
	client, err := s.createHTTPClient(node, 30*time.Second)
	if err != nil {
		return err
	}
	url := fmt.Sprintf("%s/api/v1/stop-telemt", nodeRequestBaseURL(node))
	req, err := http.NewRequest("POST", url, nil)
	if err != nil {
		return err
	}
	if err := s.setNodeAuthHeader(node, req); err != nil {
		return err
	}
	resp, err := client.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	body, _ := io.ReadAll(resp.Body)
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("stop-telemt: HTTP %d: %s", resp.StatusCode, string(body))
	}
	_ = s.SetNodeTelemtState(node.Id, model.NodeTelemtStopped)
	return nil
}

// RestartTelemtOnNode restarts Telemt sidecars on the worker (last applied payloads).
func (s *NodeService) RestartTelemtOnNode(node *model.Node) (err error) {
	defer logNodeAction(node, "telemt", "restart", time.Now())(&err)
	if node == nil {
		return fmt.Errorf("node is nil")
	}
	client, err := s.createHTTPClient(node, 60*time.Second)
	if err != nil {
		return err
	}
	url := fmt.Sprintf("%s/api/v1/restart-telemt", nodeRequestBaseURL(node))
	req, err := http.NewRequest("POST", url, nil)
	if err != nil {
		return err
	}
	if err := s.setNodeAuthHeader(node, req); err != nil {
		return err
	}
	resp, err := client.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	body, _ := io.ReadAll(resp.Body)
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("restart-telemt: HTTP %d: %s", resp.StatusCode, string(body))
	}
	_ = s.RefreshNodeTelemtStateFromWorker(node)
	_ = s.RefreshNodeAmneziaWgStateFromWorker(node)
	return nil
}

// RestartXrayOnNode force-reloads Xray on the worker (same as panel “restart” for local core).
func (s *NodeService) RestartXrayOnNode(node *model.Node) (err error) {
	defer logNodeAction(node, "xray", "restart", time.Now())(&err)
	if node == nil {
		return fmt.Errorf("node is nil")
	}
	if err := s.ForceReloadNode(node); err != nil {
		return err
	}
	_ = s.RefreshNodeXrayStateFromWorker(node)
	return nil
}

// TriggerDockerUpdaterOnNode asks the worker to call its configured Docker sidecar updater (Watchtower), same env as the panel.
// Retries a couple of times on a bare transport-level failure (connection reset/EOF/etc. before
// any HTTP response) — observed in practice in the short window right after the panel container
// itself restarts, when several brand-new outbound connections fired at once can hit a transient
// reset that a lone sequential request wouldn't. An actual HTTP error response (4xx/5xx) is a
// real rejection from the worker and is never retried.
func (s *NodeService) TriggerDockerUpdaterOnNode(ctx context.Context, node *model.Node) error {
	if node == nil {
		return fmt.Errorf("node is nil")
	}
	if !node.Enable {
		return fmt.Errorf("node is disabled")
	}
	const maxAttempts = 3
	retryDelays := []time.Duration{2 * time.Second, 4 * time.Second}

	var lastErr error
	for attempt := 0; attempt < maxAttempts; attempt++ {
		if attempt > 0 {
			select {
			case <-ctx.Done():
				return ctx.Err()
			case <-time.After(retryDelays[attempt-1]):
			}
		}
		err := s.triggerDockerUpdaterOnNodeOnce(ctx, node)
		if err == nil {
			return nil
		}
		lastErr = err
		if _, transient := err.(*transientTriggerError); !transient {
			return err
		}
		logger.Warningf("[Node: %s] docker-updater trigger: transient error (attempt %d/%d): %v", node.Name, attempt+1, maxAttempts, err)
	}
	return lastErr
}

// transientTriggerError marks a failure that happened before any HTTP response was received
// (dial/TLS/EOF/connection reset), as opposed to a clean HTTP error status from the worker.
type transientTriggerError struct{ err error }

func (e *transientTriggerError) Error() string { return e.err.Error() }
func (e *transientTriggerError) Unwrap() error { return e.err }

var errRolloutManaged = errors.New("worker uses staged updates")

func (s *NodeService) triggerDockerUpdaterOnNodeOnce(ctx context.Context, node *model.Node) error {
	client, err := s.createHTTPClient(node, 3*time.Minute+15*time.Second)
	if err != nil {
		return err
	}
	urlStr := fmt.Sprintf("%s/api/v1/docker-updater/trigger", nodeRequestBaseURL(node))
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, urlStr, nil)
	if err != nil {
		return err
	}
	if err := s.setNodeAuthHeader(node, req); err != nil {
		return err
	}
	resp, err := client.Do(req)
	if err != nil {
		return &transientTriggerError{err: err}
	}
	defer resp.Body.Close()
	body, _ := io.ReadAll(io.LimitReader(resp.Body, 4096))
	if resp.StatusCode == http.StatusConflict {
		var reply struct{ Code string }
		if json.Unmarshal(body, &reply) == nil && reply.Code == dockerupdater.RolloutManagedCode {
			return errRolloutManaged
		}
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		msg := strings.TrimSpace(string(body))
		if msg == "" {
			msg = resp.Status
		}
		return fmt.Errorf("HTTP %d: %s", resp.StatusCode, msg)
	}
	return nil
}

// TriggerDockerUpdaterOnAllNodes invokes the docker updater on every enabled node. Returns human-readable errors (empty if all succeeded).
func (s *NodeService) TriggerDockerUpdaterOnAllNodes(ctx context.Context) []string {
	settingSvc := SettingService{}
	multi, err := settingSvc.GetMultiNodeMode()
	if err != nil || !multi {
		return nil
	}
	nodes, err := s.GetAllNodes()
	if err != nil {
		return []string{fmt.Sprintf("list nodes: %v", err)}
	}
	var out []string
	for _, node := range nodes {
		if node == nil || !node.Enable {
			continue
		}
		if err := s.TriggerDockerUpdaterOnNode(ctx, node); err != nil && !errors.Is(err, errRolloutManaged) {
			logger.Warningf("[Node: %s] docker-updater trigger: %v", node.Name, err)
			out = append(out, fmt.Sprintf("%s: %v", node.Name, err))
		}
	}
	return out
}

// updateNodeHealth persists only the fields a health check owns (status,
// response_time, last_check). The snapshot a health check holds was loaded before
// dialing the node and may be stale, so writing it through UpdateNode could revert
// a concurrent edit of the node configuration (address, ip_version, address_ipv6,
// limits). Health checks must never write configuration columns.
func (s *NodeService) updateNodeHealth(id int, status string, responseTime, lastCheck int64) error {
	return database.GetDB().Model(&model.Node{}).Where("id = ?", id).Updates(map[string]any{
		"status":        status,
		"response_time": responseTime,
		"last_check":    lastCheck,
	}).Error
}

// CheckNodeHealth checks if a node is online and updates its status and response time.
func (s *NodeService) CheckNodeHealth(node *model.Node) error {
	if node != nil && !node.Enable {
		resetNodeHealthTgHysteresis(node.Id)
		nodeCoreAlerts.resetNode(node.Id)
		_ = s.SetNodeXrayState(node.Id, model.NodeXrayStopped)
		_ = s.SetNodeXrayVersion(node.Id, "")
		_ = s.SetNodeWorkerVersion(node.Id, "")
		_ = s.SetNodeTelemtState(node.Id, model.NodeTelemtStopped)
		_ = s.SetNodeAmneziaWgState(node.Id, model.NodeAmneziaWgStopped)
		return nil
	}
	// Get previous status before checking (to detect status changes)
	previousStatus := node.Status

	status, responseTime, err := s.CheckNodeStatus(node)
	if err != nil {
		node.Status = "error"
		nodeCoreAlerts.suspendNode(node.Id)
		node.ResponseTime = 0 // Set to 0 on error
		node.LastCheck = time.Now().Unix()
		if updateErr := s.updateNodeHealth(node.Id, node.Status, node.ResponseTime, node.LastCheck); updateErr != nil {
			logger.Errorf("[Node: %s] Failed to update node status: %v", node.Name, updateErr)
		}
		_ = s.SetNodeXrayState(node.Id, model.NodeXrayError)
		_ = s.SetNodeXrayVersion(node.Id, "")
		_ = s.SetNodeWorkerVersion(node.Id, "")
		_ = s.SetNodeTelemtState(node.Id, model.NodeTelemtUnknown)
		_ = s.SetNodeAmneziaWgState(node.Id, model.NodeAmneziaWgUnknown)
		sendDown, _, downFrom := nodeHealthTgHysteresisAfterCheck(node.Id, true, previousStatus)
		if sendDown {
			if downFrom == "" {
				downFrom = previousStatus
			}
			s.notifyNodeStatusChange(node, downFrom, "error")
		}
		return err
	}

	node.Status = status
	node.ResponseTime = responseTime
	node.LastCheck = time.Now().Unix()
	logger.Debugf("[Node: %s] Health check: status=%s, responseTime=%d ms", node.Name, status, responseTime)
	if updateErr := s.updateNodeHealth(node.Id, node.Status, node.ResponseTime, node.LastCheck); updateErr != nil {
		logger.Errorf("[Node: %s] Failed to update node with response time: %v", node.Name, updateErr)
		return updateErr
	}
	_, sendUp, _ := nodeHealthTgHysteresisAfterCheck(node.Id, false, previousStatus)
	if sendUp {
		// A "down" alert was open; we require 2 OK checks before confirming recovery in Telegram.
		s.notifyNodeStatusChange(node, "error", "online")
	}
	if fresh, gErr := s.GetNode(node.Id); gErr == nil && fresh.Enable {
		_ = s.RefreshNodeXrayStateFromWorker(fresh)
		_ = s.RefreshNodeTelemtStateFromWorker(fresh)
		_ = s.RefreshNodeAmneziaWgStateFromWorker(fresh)
		if observed, obsErr := s.GetNode(node.Id); obsErr == nil {
			s.maybeNotifyNodeCoreHealth(observed)
		} else {
			nodeCoreAlerts.suspendNode(node.Id)
		}
		s.MaybePushWorkerConfigIfCoresDown(fresh)
		if reconciled, rErr := s.GetNode(node.Id); rErr == nil {
			s.MaybeReinstallPinnedCoreVersions(reconciled)
		}
	}
	return nil
}

func normCoreVersion(v string) string { return xraycore.NormVersion(v) }

// xrayBuildMismatch reports whether the core a worker says it runs is a different build than the one pinned
// on the node: the stock core where the SharX fork is pinned (or the other way round), or another fork release.
// A fork build and the stock core report the same version number, so comparing versions alone never notices
// that a recreated worker went back to its bundled stock binary. Unknown on either side (no pin, or a worker
// that does not report its build) is not a mismatch.
func xrayBuildMismatch(pinned, build string) bool {
	pin := strings.TrimPrefix(strings.TrimSpace(pinned), "v")
	b := strings.TrimPrefix(strings.TrimSpace(build), "v")
	if pin == "" || b == "" {
		return false
	}
	pinFork, buildFork := xraycore.IsForkTag(pin), xraycore.IsForkTag(b)
	if pinFork != buildFork {
		return true
	}
	return pinFork && pin != b
}

// newNodeCoreWindow is how long after creation a node without pins is considered "new" and is
// brought to the panel-wide core versions. Older nodes are never touched implicitly.
const newNodeCoreWindow = 6 * time.Hour

// effectiveNodePins returns the Xray/Telemt versions to enforce on a node: its own pin or, for a
// node just created and still without one (it runs the cores its image bundles), the version
// recorded on the panel (settings xrayPinnedVersion/telemtPinnedVersion).
func effectiveNodePins(node *model.Node, ss SettingService, now time.Time) (xray, telemt string) {
	xray, telemt = normCoreVersion(node.XrayPinnedVersion), normCoreVersion(node.TelemtPinnedVersion)
	if node.CreatedAt == 0 || now.Sub(time.Unix(node.CreatedAt, 0)) > newNodeCoreWindow {
		return xray, telemt
	}
	if xray == "" {
		if v, err := ss.GetXrayPinnedVersion(); err == nil {
			xray = normCoreVersion(v)
		}
		if xray == "" {
			xray = fleetPinnedVersion("xray_pinned_version", node.Id)
		}
	}
	if telemt == "" {
		if v, err := ss.GetTelemtPinnedVersion(); err == nil {
			telemt = normCoreVersion(v)
		}
		if telemt == "" {
			telemt = fleetPinnedVersion("telemt_pinned_version", node.Id)
		}
	}
	return xray, telemt
}

// coreVersionLess compares dotted numeric versions ("26.9.9" < "26.10.1"); non-numeric parts count as 0.
func coreVersionLess(a, b string) bool {
	pa, pb := strings.Split(normCoreVersion(a), "."), strings.Split(normCoreVersion(b), ".")
	for i := 0; i < len(pa) || i < len(pb); i++ {
		var x, y int
		if i < len(pa) {
			x, _ = strconv.Atoi(pa[i])
		}
		if i < len(pb) {
			y, _ = strconv.Atoi(pb[i])
		}
		if x != y {
			return x < y
		}
	}
	return false
}

// fleetPinnedVersion is the version most existing nodes are pinned to (ties: the higher one),
// used when the panel itself has no recorded version. Empty when no other node has a pin.
func fleetPinnedVersion(column string, exceptNodeID int) string {
	var vs []string
	if err := database.GetDB().Model(&model.Node{}).
		Where("id <> ? AND "+column+" <> ''", exceptNodeID).Pluck(column, &vs).Error; err != nil {
		return ""
	}
	count, best := map[string]int{}, ""
	for _, v := range vs {
		v = normCoreVersion(v)
		count[v]++
		if best == "" || count[v] > count[best] || (count[v] == count[best] && coreVersionLess(best, v)) {
			best = v
		}
	}
	return best
}

// adoptReportedCoreVersions records the versions an existing node already runs as its pins, so
// nothing is ever reinstalled (and no node restarts) just because a pin was missing.
func (s *NodeService) adoptReportedCoreVersions(node *model.Node, xrayPin, telemtPin string) {
	if node.XrayPinnedVersion == "" && xrayPin == "" && node.XrayVersion != "" {
		// Keep the installed release tag when the worker reports one (a SharX fork build and the stock core
		// share a version number); otherwise the stock core would later be enforced over the fork.
		adopted := normCoreVersion(node.XrayVersion)
		if b := strings.TrimPrefix(strings.TrimSpace(node.XrayBuild), "v"); b != "" && !strings.EqualFold(b, "bundled") && normCoreVersion(b) == adopted {
			adopted = b
		}
		_ = s.SetNodeXrayPinnedVersion(node.Id, adopted)
	}
	if node.TelemtPinnedVersion == "" && telemtPin == "" && node.TelemtVersion != "" {
		_ = s.SetNodeTelemtPinnedVersion(node.Id, normCoreVersion(node.TelemtVersion))
	}
}

// MaybeReinstallPinnedCoreVersions re-asserts an admin-pinned Xray/Telemt version when the
// worker is reporting something else — e.g. a Docker image update recreated the container
// without its persistent bin volume, or the volume was lost/recreated. A node the admin never
// explicitly pinned a version on follows the panel-wide pin (see effectiveNodePins); with no pin
// anywhere it keeps whatever version its own bin volume/image already has.
func (s *NodeService) MaybeReinstallPinnedCoreVersions(node *model.Node) {
	if node == nil || !node.Enable || node.Status != "online" {
		return
	}
	xrayPin, telemtPin := effectiveNodePins(node, SettingService{}, time.Now())
	xrayMismatch := xrayPin != "" && node.XrayVersion != "" && normCoreVersion(node.XrayVersion) != normCoreVersion(xrayPin)
	buildMismatch := xrayBuildMismatch(node.XrayPinnedVersion, node.XrayBuild)
	if buildMismatch {
		xrayMismatch = true
		// Re-install the exact release the admin chose (it carries the SharX fork marker), not its bare version.
		xrayPin = strings.TrimPrefix(strings.TrimSpace(node.XrayPinnedVersion), "v")
	}
	telemtMismatch := telemtPin != "" && node.TelemtVersion != "" && normCoreVersion(node.TelemtVersion) != normCoreVersion(telemtPin)
	s.adoptReportedCoreVersions(node, xrayPin, telemtPin)
	if !xrayMismatch && !telemtMismatch {
		return
	}

	pinnedVersionRecoverMu.Lock()
	if t, ok := pinnedVersionRecoverAt[node.Id]; ok && time.Since(t) < pinnedVersionRecoverMinInterval {
		pinnedVersionRecoverMu.Unlock()
		return
	}
	pinnedVersionRecoverAt[node.Id] = time.Now()
	pinnedVersionRecoverMu.Unlock()

	if xrayMismatch {
		logger.Warningf("[Node: %s] Xray pinned to %s but worker reports %s; reinstalling pinned version", node.Name, xrayPin, node.XrayVersion)
		if err := s.InstallXrayVersion(node, xrayPin); err != nil {
			logger.Warningf("[Node: %s] Failed to re-assert pinned Xray version %s: %v", node.Name, node.XrayPinnedVersion, err)
		}
	}
	if telemtMismatch {
		logger.Warningf("[Node: %s] Telemt pinned to %s but worker reports %s; reinstalling pinned version", node.Name, telemtPin, node.TelemtVersion)
		if err := s.InstallTelemtVersion(node, telemtPin); err != nil {
			logger.Warningf("[Node: %s] Failed to re-assert pinned Telemt version %s: %v", node.Name, telemtPin, err)
		}
	}
}

// MaybePushWorkerConfigIfCoresDown pushes full apply-config when the worker is reachable but Xray or Telemt is down.
// Covers restarts/updates where startup pull-xray-config failed (401, panel not ready) and no inbound change triggered apply.
func (s *NodeService) MaybePushWorkerConfigIfCoresDown(node *model.Node) {
	if node == nil || !node.Enable || node.Status != "online" {
		return
	}
	workerConfigRecoverMu.Lock()
	if t, ok := workerConfigRecoverAt[node.Id]; ok && time.Since(t) < workerConfigRecoverMinInterval {
		workerConfigRecoverMu.Unlock()
		return
	}
	workerConfigRecoverAt[node.Id] = time.Now()
	workerConfigRecoverMu.Unlock()

	health, err := s.GetNodePublicHealth(node)
	if err != nil {
		logger.Debugf("[Node: %s] Worker config recover: health: %v", node.Name, err)
		return
	}
	inbounds, err := s.GetInboundsForNode(node.Id)
	if err != nil || len(inbounds) == 0 {
		return
	}
	needsTelemt := false
	needsAwg := false
	for _, ib := range inbounds {
		if ib == nil {
			continue
		}
		switch model.NormalizeProtocol(ib.Protocol) {
		case model.Telemt:
			needsTelemt = true
		case model.AmneziaWG:
			needsAwg = true
		}
	}
	telemtOK := health.TelemtRunning || health.TelemtCount > 0
	awgOK := health.AmneziaWgRunning || health.AmneziaWgCount > 0
	if health.XrayRunning && (!needsTelemt || telemtOK) && (!needsAwg || awgOK) {
		return
	}

	n := node
	go func() {
		xs := NewXrayService()
		cfgJSON, coreH, berr := xs.BuildWorkerXrayConfigForNodeWithMeta(n)
		if berr != nil {
			logger.Warningf("[Node: %s] Worker config recover: build xray: %v", n.Name, berr)
			return
		}
		ibs, _ := xs.InboundsForWorkerNode(n)
		telm, awg, webv, terr := BuildWorkerSidecarPayloadsForNode(n, ibs)
		if terr != nil {
			logger.Warningf("[Node: %s] Worker config recover: build sidecars: %v", n.Name, terr)
		}
		meta := NewApplyWorkerConfigMeta(cfgJSON, coreH)
		// NAT intents ride the same envelope so a node-container restart also
		// restores the udphop REDIRECT rules, not just xray/telemt. The list is
		// re-read under the per-node push lock (this is a background ticker, so
		// a stale list here must never land after a newer instant push).
		if err := s.applyConfigToNodeWithFreshUDPHopNat(n, cfgJSON, &telm, &awg, &webv, meta); err != nil {
			logger.Warningf("[Node: %s] Worker config recover: apply-config: %v", n.Name, err)
			return
		}
		logger.Infof("[Node: %s] Worker config recover: pushed full config (xrayRunning=%v telemtRunning=%v telemtCount=%d)",
			n.Name, health.XrayRunning, health.TelemtRunning, health.TelemtCount)
	}()
}

// notifyNodeStatusChange sends a Telegram notification when a node's status changes.
func (s *NodeService) notifyNodeStatusChange(node *model.Node, oldStatus, newStatus string) {
	if newStatus == "online" {
		nodeLog(node, "health").Infof("[Node: %s] status %s -> online", node.Name, oldStatus)
	} else {
		nodeLog(node, "health").Warningf("[Node: %s] status %s -> %s", node.Name, oldStatus, newStatus)
	}
	// Check if multi-node mode is enabled
	settingService := SettingService{}
	multiMode, err := settingService.GetMultiNodeMode()
	if err != nil || !multiMode {
		return // Skip if multi-node mode is not enabled
	}

	// Check if Telegram bot is running
	tgbotService := Tgbot{}
	if !tgbotService.IsRunning() {
		return // Skip if bot is not running
	}

	// Build notification message
	var msg string
	if newStatus == "online" {
		msg = tgbotService.I18nBot("tgbot.messages.nodeOnline")
		msg += tgbotService.I18nBot("tgbot.messages.nodeName", "Name=="+node.Name)
		msg += tgbotService.I18nBot("tgbot.messages.nodeAddress", "Address=="+node.Address)
		msg += tgbotService.I18nBot("tgbot.messages.previousStatus", "Status=="+oldStatus)
		msg += tgbotService.I18nBot("tgbot.messages.currentStatus", "Status=="+newStatus)
		msg += tgbotService.I18nBot("tgbot.messages.responseTime", "Time=="+fmt.Sprintf("%d", node.ResponseTime))
		msg += tgbotService.I18nBot("tgbot.messages.time", "Time=="+time.Now().Format("2006-01-02 15:04:05"))
	} else if newStatus == "offline" || newStatus == "error" {
		msg = tgbotService.I18nBot("tgbot.messages.nodeOffline")
		msg += tgbotService.I18nBot("tgbot.messages.nodeName", "Name=="+node.Name)
		msg += tgbotService.I18nBot("tgbot.messages.nodeAddress", "Address=="+node.Address)
		msg += tgbotService.I18nBot("tgbot.messages.previousStatus", "Status=="+oldStatus)
		msg += tgbotService.I18nBot("tgbot.messages.currentStatus", "Status=="+newStatus)
		msg += tgbotService.I18nBot("tgbot.messages.time", "Time=="+time.Now().Format("2006-01-02 15:04:05"))
	} else {
		return // Don't notify for other status changes
	}

	// Send notification to all admins
	tgbotService.SendMsgToTgbotAdmins(msg)
}

// createHTTPClient returns an HTTP client for panel→node calls (JWT auth, no mTLS).
func (s *NodeService) createHTTPClient(node *model.Node, timeout time.Duration) (*http.Client, error) {
	_ = node
	return &http.Client{Timeout: timeout}, nil
}

// CheckNodeStatus performs a health check on a given node and measures response time.
// If the node answers /health but JWT to /api/v1/status fails, returns ErrNodeNeedsReregistration.
func (s *NodeService) CheckNodeStatus(node *model.Node) (string, int64, error) {
	client, err := s.createHTTPClient(node, 5*time.Second)
	if err != nil {
		return "error", 0, err
	}

	url := fmt.Sprintf("%s/health", nodeRequestBaseURL(node))

	// Measure response time
	startTime := time.Now()
	resp, err := client.Get(url)
	responseTime := time.Since(startTime).Milliseconds()

	if err != nil {
		return "offline", 0, err
	}
	defer resp.Body.Close()

	if resp.StatusCode == http.StatusOK {
		statusURL := fmt.Sprintf("%s/api/v1/status", nodeRequestBaseURL(node))
		statusReq, err := http.NewRequest("GET", statusURL, nil)
		if err == nil {
			if err := s.setNodeAuthHeader(node, statusReq); err == nil {
				statusResp, statusErr := client.Do(statusReq)
				if statusErr == nil {
					statusResp.Body.Close()
					if statusResp.StatusCode == http.StatusUnauthorized {
						return "error", responseTime, &ErrNodeNeedsReregistration{NodeName: node.Name}
					}
				}
			}
		}
		return "online", responseTime, nil
	}
	return "error", 0, fmt.Errorf("node returned status code %d", resp.StatusCode)
}

// CheckAllNodesHealth checks health of all nodes and waits for all checks to complete.
func (s *NodeService) CheckAllNodesHealth() {
	nodes, err := s.GetAllNodes()
	if err != nil {
		logger.Errorf("Failed to get nodes for health check: %v", err)
		return
	}

	if len(nodes) == 0 {
		return
	}

	// Use WaitGroup to wait for all health checks to complete
	var wg sync.WaitGroup
	for _, node := range nodes {
		if !node.Enable {
			continue
		}
		n := node // Capture loop variable
		wg.Add(1)
		go func() {
			defer wg.Done()
			s.CheckNodeHealth(n)
		}()
	}
	wg.Wait()
}

// GetNodeForInbound returns the node assigned to an inbound, or nil if not assigned.
// Deprecated: Use GetNodesForInbound for multi-node support.
func (s *NodeService) GetNodeForInbound(inboundId int) (*model.Node, error) {
	db := database.GetDB()
	var mapping model.InboundNodeMapping
	err := db.Where("inbound_id = ?", inboundId).First(&mapping).Error
	if err != nil {
		return nil, err // Not found is OK, means inbound is not assigned to any node
	}

	return s.GetNode(mapping.NodeId)
}

// GetNodesForInbound returns all nodes assigned to an inbound.
func (s *NodeService) GetNodesForInbound(inboundId int) ([]*model.Node, error) {
	db := database.GetDB()
	var mappings []model.InboundNodeMapping
	err := db.Where("inbound_id = ?", inboundId).Order("sort_order ASC, id ASC").Find(&mappings).Error
	if err != nil {
		return nil, err
	}

	nodes := make([]*model.Node, 0, len(mappings))
	for _, mapping := range mappings {
		node, err := s.GetNode(mapping.NodeId)
		if err == nil && node != nil {
			nodes = append(nodes, node)
		}
	}
	return nodes, nil
}

// GetInboundsForNode returns all inbounds assigned to a node.
func (s *NodeService) GetInboundsForNode(nodeId int) ([]*model.Inbound, error) {
	db := database.GetDB()
	var mappings []model.InboundNodeMapping
	err := db.Where("node_id = ?", nodeId).Find(&mappings).Error
	if err != nil {
		return nil, err
	}

	inbounds := make([]*model.Inbound, 0, len(mappings))
	for _, mapping := range mappings {
		var inbound model.Inbound
		err := db.First(&inbound, mapping.InboundId).Error
		if err == nil {
			inbounds = append(inbounds, &inbound)
		}
	}
	return inbounds, nil
}

// NodeStatsResponse represents the response from node stats API.
type NodeStatsResponse struct {
	BatchID       string               `json:"batchId,omitempty"`
	Traffic       []*NodeTraffic       `json:"traffic"`
	ClientTraffic []*NodeClientTraffic `json:"clientTraffic"`
	OnlineClients []string             `json:"onlineClients"`
}

// NodeTraffic represents traffic statistics from a node.
type NodeTraffic struct {
	IsInbound  bool   `json:"isInbound"`
	IsOutbound bool   `json:"isOutbound"`
	Tag        string `json:"tag"`
	Up         int64  `json:"up"`
	Down       int64  `json:"down"`
}

// NodeClientTraffic represents client traffic statistics from a node.
type NodeClientTraffic struct {
	Email string `json:"email"`
	Up    int64  `json:"up"`
	Down  int64  `json:"down"`
}

// NodePublicHealth is a subset of the node worker's GET /health (no auth).
type NodePublicHealth struct {
	Status           string `json:"status"`
	Service          string `json:"service"`
	XrayRunning      bool   `json:"xrayRunning"`
	XrayVersion      string `json:"xrayVersion"`
	XrayBuild        string `json:"xrayBuild"`
	XrayUptime       int64  `json:"xrayUptime"`
	TelemtRunning    bool   `json:"telemtRunning"`
	TelemtCount      int    `json:"telemtCount"`
	AmneziaWgRunning bool   `json:"amneziawgRunning"`
	AmneziaWgCount   int    `json:"amneziawgCount"`
}

// isExpectedNodeStatsFailure returns true for errors that are normal when Xray is not up yet.
func isExpectedNodeStatsFailure(err error) bool {
	if err == nil {
		return false
	}
	s := err.Error()
	if strings.Contains(s, "XRAY is not running") {
		return true
	}
	if strings.Contains(s, "XRAY_NOT_READY") {
		return true
	}
	if strings.Contains(s, "status code 404") {
		return true
	}
	if strings.Contains(s, "status code 500") {
		return true
	}
	if strings.Contains(s, "status code 503") {
		return true
	}
	if strings.Contains(s, "context deadline exceeded") ||
		strings.Contains(s, "timeout") ||
		strings.Contains(s, "Client.Timeout") {
		return true
	}
	return false
}

func (h *NodePublicHealth) hasStatsSource() bool {
	return h.XrayRunning || h.TelemtRunning || h.TelemtCount > 0 || h.AmneziaWgRunning || h.AmneziaWgCount > 0
}

// GetNodePublicHealth fetches the node /health response (xrayRunning, no auth).
func (s *NodeService) GetNodePublicHealth(node *model.Node) (*NodePublicHealth, error) {
	client, err := s.createHTTPClient(node, 5*time.Second)
	if err != nil {
		return nil, err
	}
	url := fmt.Sprintf("%s/health", nodeRequestBaseURL(node))
	resp, err := client.Get(url)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(resp.Body)
	if err != nil {
		return nil, err
	}
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("node health: status %d: %s", resp.StatusCode, string(body))
	}
	// Backward compatible: if xrayRunning is absent (old node binary), do not treat as "not running"
	var outer map[string]json.RawMessage
	if err := json.Unmarshal(body, &outer); err != nil {
		return nil, err
	}
	_, hasXray := outer["xrayRunning"]
	if !hasXray {
		return &NodePublicHealth{Status: "ok", XrayRunning: true}, nil
	}
	var h NodePublicHealth
	if err := json.Unmarshal(body, &h); err != nil {
		return nil, err
	}
	return &h, nil
}

// GetNodeStats retrieves traffic and online clients statistics from a node.
func (s *NodeService) GetNodeStats(node *model.Node, reset bool) (*NodeStatsResponse, error) {
	// Calculate adaptive timeout based on node's response time history
	// For high-load nodes, use longer timeouts and more retries
	baseTimeout := 10 * time.Second // Default timeout
	maxTimeout := 30 * time.Second  // Default max timeout

	// Detect high-load nodes: response time > 5 seconds or timeout history
	isHighLoad := false
	if node.ResponseTime > 5000 { // > 5 seconds
		isHighLoad = true
		maxTimeout = 60 * time.Second // Increase max timeout to 60s for high-load nodes
	}

	if node.ResponseTime > 0 {
		// Convert response time from milliseconds to duration
		responseTime := time.Duration(node.ResponseTime) * time.Millisecond
		// Use 5x response time + 3 second buffer for high-load nodes, 3x + 2s for normal
		multiplier := 3
		buffer := 2 * time.Second
		if isHighLoad {
			multiplier = 5
			buffer = 3 * time.Second
		}
		calculatedTimeout := responseTime*time.Duration(multiplier) + buffer
		if calculatedTimeout < 5*time.Second {
			baseTimeout = 5 * time.Second
		} else if calculatedTimeout > maxTimeout {
			baseTimeout = maxTimeout
		} else {
			baseTimeout = calculatedTimeout
		}
	}

	url := fmt.Sprintf("%s/api/v1/stats", nodeRequestBaseURL(node))
	if reset {
		url += "?reset=true&delivery=replay&ack=" + node.StatsBatchID
	}

	logger.Debugf("[Node: %s] Getting stats from %s (reset=%v, timeout=%v, highLoad=%v)",
		node.Name, url, reset, baseTimeout, isHighLoad)

	// Retry logic: more attempts for high-load nodes
	maxRetries := 3
	if isHighLoad {
		maxRetries = 5 // More retries for high-load nodes
	}

	var lastErr error
	for attempt := 0; attempt < maxRetries; attempt++ {
		if attempt > 0 {
			// Exponential backoff with longer delays for high-load nodes
			baseBackoff := 500 * time.Millisecond
			if isHighLoad {
				baseBackoff = 1 * time.Second // Start with 1s for high-load nodes
			}
			backoff := baseBackoff * time.Duration(1<<uint(attempt-1))
			// Cap backoff at 5s for normal nodes, 10s for high-load
			maxBackoff := 5 * time.Second
			if isHighLoad {
				maxBackoff = 10 * time.Second
			}
			if backoff > maxBackoff {
				backoff = maxBackoff
			}
			logger.Debugf("[Node: %s] Retrying stats request (attempt %d/%d) after %v", node.Name, attempt+1, maxRetries, backoff)
			time.Sleep(backoff)

			// Increase timeout on retry for high-load nodes (adaptive timeout)
			if isHighLoad && attempt > 1 {
				baseTimeout = baseTimeout + 5*time.Second
				if baseTimeout > maxTimeout {
					baseTimeout = maxTimeout
				}
				logger.Debugf("[Node: %s] Increased timeout to %v for retry attempt %d", node.Name, baseTimeout, attempt+1)
			}
		}

		client, err := s.createHTTPClient(node, baseTimeout)
		if err != nil {
			lastErr = fmt.Errorf("failed to create HTTP client: %w", err)
			continue
		}

		req, err := http.NewRequest("GET", url, nil)
		if err != nil {
			lastErr = fmt.Errorf("failed to create request: %w", err)
			continue
		}

		if err := s.setNodeAuthHeader(node, req); err != nil {
			lastErr = err
			continue
		}

		resp, err := client.Do(req)
		if err != nil {
			lastErr = err
			// Check if error is retryable (timeout, network errors, transient close/reset)
			errMsg := err.Error()
			isRetryable := errors.Is(err, io.EOF) ||
				strings.Contains(errMsg, "context deadline exceeded") ||
				strings.Contains(errMsg, "timeout") ||
				strings.Contains(errMsg, "Client.Timeout") ||
				strings.Contains(errMsg, "connection refused") ||
				strings.Contains(errMsg, "no such host") ||
				strings.Contains(errMsg, "network is unreachable") ||
				strings.Contains(errMsg, "connection reset") ||
				strings.Contains(errMsg, "broken pipe") ||
				strings.Contains(errMsg, "use of closed network connection")

			if !isRetryable || attempt == maxRetries-1 {
				// Non-retryable error or last attempt
				if strings.Contains(errMsg, "context deadline exceeded") ||
					strings.Contains(errMsg, "timeout") ||
					strings.Contains(errMsg, "Client.Timeout") {
					logger.Debugf("[Node: %s] Stats request timeout after %d attempts: %v (URL: %s)", node.Name, attempt+1, err, url)
				} else {
					logger.Errorf("[Node: %s] Failed to request stats after %d attempts: %v (URL: %s)", node.Name, attempt+1, err, url)
				}
				return nil, fmt.Errorf("failed to request node stats: %w", err)
			}
			// Retryable error, continue to next attempt
			continue
		}
		defer resp.Body.Close()

		if resp.StatusCode != http.StatusOK {
			body, _ := io.ReadAll(resp.Body)
			sbody := string(body)
			// 503 with Xray not started is expected; do not burn retries
			if resp.StatusCode == 503 && (strings.Contains(sbody, "XRAY_NOT_READY") || strings.Contains(sbody, "XRAY is not running")) {
				return nil, fmt.Errorf("node returned status code 503: %s", sbody)
			}
			// Retry on 500/503 (transient) and 429 (rate limit) for high-load nodes
			if (resp.StatusCode == 500 || resp.StatusCode == 503 || (resp.StatusCode == 429 && isHighLoad)) && attempt < maxRetries-1 {
				lastErr = fmt.Errorf("node returned status code %d: %s", resp.StatusCode, sbody)
				continue
			}
			return nil, fmt.Errorf("node returned status code %d: %s", resp.StatusCode, sbody)
		}

		var stats NodeStatsResponse
		if err := json.NewDecoder(resp.Body).Decode(&stats); err != nil {
			lastErr = fmt.Errorf("failed to decode response: %w", err)
			// Don't retry on decode errors
			return nil, lastErr
		}

		// Success
		if attempt > 0 {
			logger.Debugf("[Node: %s] Stats request succeeded on attempt %d/%d", node.Name, attempt+1, maxRetries)
		}
		return &stats, nil
	}

	// All retries exhausted
	return nil, fmt.Errorf("failed to request node stats after %d attempts: %w", maxRetries, lastErr)
}

// ClientTrafficPerNodeColumn describes one node column in the client traffic matrix UI.
type ClientTrafficPerNodeColumn struct {
	Id         int    `json:"id"`
	Name       string `json:"name"`
	Status     string `json:"status"`
	Fetch      string `json:"fetch"` // ok | skipped | error
	FetchError string `json:"fetchError,omitempty"`
}

// ClientTrafficPerNodeCell is one user's traffic snapshot on one node.
type ClientTrafficPerNodeCell struct {
	Up     int64 `json:"up"`
	Down   int64 `json:"down"`
	Online bool  `json:"online"`
	OK     bool  `json:"ok"`
}

// ClientTrafficPerNodeRow is one user row aligned with nodes order.
type ClientTrafficPerNodeRow struct {
	Email  string                     `json:"email"`
	Values []ClientTrafficPerNodeCell `json:"values"`
}

// ClientTrafficPerNodeResponse is returned by GET /panel/node/client-traffic-per-node.
type ClientTrafficPerNodeResponse struct {
	MultiNode bool                         `json:"multiNode"`
	Nodes     []ClientTrafficPerNodeColumn `json:"nodes"`
	Rows      []ClientTrafficPerNodeRow    `json:"rows"`
}

// perNodeClientDelta is one client's traffic delta (Xray user stats) observed on a node during one CollectNodeStats run.
type perNodeClientDelta struct {
	NodeId int
	Email  string
	Up     int64
	Down   int64
}

// loadClientNodeTrafficForUser returns LOWER(name) -> nodeId -> up/down (bytes, Xray orientation) from DB.
func loadClientNodeTrafficForUser(userId int) (map[string]map[int]struct{ Up, Down int64 }, error) {
	db := database.GetDB()
	type trRow struct {
		Email  string
		NodeId int
		Up     int64
		Down   int64
	}
	var trRows []trRow
	err := db.Table("client_node_traffics AS cnt").
		Select("LOWER(TRIM(ce.name)) AS email, cnt.node_id, cnt.up, cnt.down").
		Joins("INNER JOIN client_entities AS ce ON ce.id = cnt.client_id").
		Where("ce.user_id = ?", userId).
		Scan(&trRows).Error
	if err != nil {
		return nil, err
	}
	out := make(map[string]map[int]struct{ Up, Down int64 })
	for _, r := range trRows {
		em := strings.ToLower(strings.TrimSpace(r.Email))
		if out[em] == nil {
			out[em] = make(map[int]struct{ Up, Down int64 })
		}
		out[em][r.NodeId] = struct{ Up, Down int64 }{Up: r.Up, Down: r.Down}
	}
	return out, nil
}

func resolveClientIdOnNode(db *gorm.DB, nodeId int, email string) (int, error) {
	var id int
	q := `
SELECT ce.id
FROM client_entities AS ce
INNER JOIN client_inbound_mappings AS cim ON cim.client_id = ce.id
INNER JOIN inbound_node_mappings AS inm ON inm.inbound_id = cim.inbound_id AND inm.node_id = ?
WHERE (LOWER(TRIM(ce.name)) = LOWER(TRIM(?)) OR LOWER(ce.password) = LOWER(?) OR LOWER(ce.uuid) = LOWER(?))
LIMIT 1`
	if err := db.Raw(q, nodeId, email, email, email).Scan(&id).Error; err != nil {
		return 0, err
	}
	if id <= 0 {
		return 0, nil
	}
	return id, nil
}

// applyClientNodeTrafficDeltas accumulates per-node client stats (multi-node) in the same transaction as AddClientTraffic.
func applyClientNodeTrafficDeltas(tx *gorm.DB, deltas []perNodeClientDelta, history *trafficHistoryBatch) error {
	if len(deltas) == 0 {
		return nil
	}
	now := time.Now().Unix()
	for _, d := range deltas {
		if d.Up == 0 && d.Down == 0 {
			continue
		}
		clientId, err := resolveClientIdOnNode(tx, d.NodeId, d.Email)
		if err != nil {
			return err
		}
		if clientId == 0 {
			continue
		}
		var row model.ClientNodeTraffic
		err = tx.Where("client_id = ? AND node_id = ?", clientId, d.NodeId).First(&row).Error
		if err != nil && !errors.Is(err, gorm.ErrRecordNotFound) {
			return err
		}
		if history != nil {
			if history.Nodes[clientId] == nil {
				history.Nodes[clientId] = make(map[int]TrafficHistoryBytes)
			}
			previous := history.Nodes[clientId][d.NodeId]
			history.Nodes[clientId][d.NodeId] = trafficBytes(previous.Upload+d.Down, previous.Download+d.Up)
			history.Origins = append(history.Origins, model.TrafficHistoryOrigin{Kind: "client", EntityID: clientId, NodeID: d.NodeId, Up: row.Down, Down: row.Up, StartedAt: history.At})
		}
		if errors.Is(err, gorm.ErrRecordNotFound) {
			row = model.ClientNodeTraffic{
				ClientId: clientId, NodeId: d.NodeId, Up: d.Up, Down: d.Down, UpdatedAt: now,
			}
			if err := tx.Create(&row).Error; err != nil {
				return err
			}
			continue
		}
		row.Up += d.Up
		row.Down += d.Down
		row.UpdatedAt = now
		if err := tx.Save(&row).Error; err != nil {
			return err
		}
	}
	return nil
}

const localTrafficColumnName = "Local"

// GetClientTrafficPerNodeMatrix returns per-user traffic per node (live worker /stats, reset=false) or a single Local column in single-node mode.
func (s *NodeService) GetClientTrafficPerNodeMatrix(userId int) (*ClientTrafficPerNodeResponse, error) {
	snapshot, err := s.ClientTrafficSnapshot()
	if err != nil {
		return nil, err
	}
	return snapshot.ForUser(userId)
}

// ClientTrafficSnapshot contains a single cycle of live worker readings.
// ForUser applies account ownership when building rows, including fallback traffic.
type ClientTrafficSnapshot struct {
	multi bool
	cols  []ClientTrafficPerNodeColumn
	aggs  map[int]*nodeAgg
}

type nodeAgg struct {
	traffic map[string]*struct{ up, down int64 }
	online  map[string]bool
	fetch   string
	errMsg  string
}

func (s *NodeService) ClientTrafficSnapshot() (*ClientTrafficSnapshot, error) {
	multi, err := (&SettingService{}).GetMultiNodeMode()
	if err != nil {
		return nil, err
	}
	if !multi {
		return &ClientTrafficSnapshot{}, nil
	}
	var nodesWithInbounds []*model.Node
	err = database.GetDB().Where("enable = ? AND EXISTS (SELECT 1 FROM inbound_node_mappings m JOIN inbounds i ON i.id=m.inbound_id WHERE m.node_id=nodes.id)", true).Order("id ASC").Find(&nodesWithInbounds).Error
	if err != nil {
		return nil, err
	}
	type fetchResult struct {
		node  *model.Node
		stats *NodeStatsResponse
		err   error
		skip  bool
	}
	ch := make(chan fetchResult, len(nodesWithInbounds))
	for _, n := range nodesWithInbounds {
		node := n
		go func() {
			if h, hErr := s.GetNodePublicHealth(node); hErr == nil && !h.hasStatsSource() {
				ch <- fetchResult{node: node, skip: true}
				return
			}
			stats, err := s.GetNodeStats(node, false)
			ch <- fetchResult{node: node, stats: stats, err: err}
		}()
	}

	// per node: email -> up/down; email -> online
	aggs := make(map[int]*nodeAgg, len(nodesWithInbounds))

	for i := 0; i < len(nodesWithInbounds); i++ {
		fr := <-ch
		na := &nodeAgg{
			traffic: make(map[string]*struct{ up, down int64 }),
			online:  make(map[string]bool),
		}
		if fr.skip {
			na.fetch = "skipped"
			aggs[fr.node.Id] = na
			continue
		}
		if fr.err != nil {
			na.fetch = "error"
			na.errMsg = fr.err.Error()
			if isExpectedNodeStatsFailure(fr.err) {
				na.errMsg = ""
			}
			aggs[fr.node.Id] = na
			continue
		}
		if fr.stats == nil {
			na.fetch = "error"
			aggs[fr.node.Id] = na
			continue
		}
		na.fetch = "ok"
		for _, nct := range fr.stats.ClientTraffic {
			el := strings.ToLower(RemapTelemtUsername(nct.Email))
			if na.traffic[el] == nil {
				na.traffic[el] = new(struct{ up, down int64 })
			}
			na.traffic[el].up += nct.Up
			na.traffic[el].down += nct.Down
		}
		for _, em := range fr.stats.OnlineClients {
			if em != "" {
				na.online[strings.ToLower(RemapTelemtUsername(em))] = true
			}
		}
		aggs[fr.node.Id] = na
	}

	cols := make([]ClientTrafficPerNodeColumn, 0, len(nodesWithInbounds))
	for _, n := range nodesWithInbounds {
		a := aggs[n.Id]
		fetch := "error"
		errMsg := ""
		if a != nil {
			fetch = a.fetch
			if fetch == "error" && a.errMsg != "" {
				errMsg = a.errMsg
			}
		}
		cols = append(cols, ClientTrafficPerNodeColumn{
			Id:         n.Id,
			Name:       n.Name,
			Status:     n.Status,
			Fetch:      fetch,
			FetchError: errMsg,
		})
	}

	return &ClientTrafficSnapshot{multi: true, cols: cols, aggs: aggs}, nil
}

func (snap *ClientTrafficSnapshot) ForUser(userId int) (*ClientTrafficPerNodeResponse, error) {
	db := database.GetDB()
	var clients []*model.ClientEntity
	if err := db.Select("id", "name", "up", "down", "total_gb", "expiry_time", "status", "enable", "comment").Where("user_id = ?", userId).Find(&clients).Error; err != nil {
		return nil, err
	}
	for _, client := range clients {
		refreshClientExpiry(db, client)
	}
	if !snap.multi {
		onlineGlobal := make(map[string]bool)
		for _, e := range getPanelOnlineClients() {
			if e != "" {
				onlineGlobal[strings.ToLower(e)] = true
			}
		}

		out := &ClientTrafficPerNodeResponse{
			MultiNode: false,
			Nodes: []ClientTrafficPerNodeColumn{{
				Id:     0,
				Name:   localTrafficColumnName,
				Status: "ok",
				Fetch:  "ok",
			}},
			Rows: make([]ClientTrafficPerNodeRow, 0, len(clients)),
		}
		for _, c := range clients {
			if c == nil {
				continue
			}
			out.Rows = append(out.Rows, ClientTrafficPerNodeRow{
				Email: c.Name,
				Values: []ClientTrafficPerNodeCell{{
					Up:     c.Up,
					Down:   c.Down,
					Online: onlineGlobal[strings.ToLower(c.Name)],
					OK:     true,
				}},
			})
		}
		totals := make(map[string]int64, len(clients))
		for _, cl := range clients {
			if cl != nil {
				totals[strings.ToLower(cl.Name)] = cl.Up + cl.Down
			}
		}
		sort.Slice(out.Rows, func(i, j int) bool {
			return totals[strings.ToLower(out.Rows[i].Email)] > totals[strings.ToLower(out.Rows[j].Email)]
		})
		return out, nil
	}

	cols, aggs := snap.cols, snap.aggs
	if len(cols) == 0 {
		return &ClientTrafficPerNodeResponse{MultiNode: true}, nil
	}
	dbTraffic, dbErr := loadClientNodeTrafficForUser(userId)
	if dbErr != nil {
		logger.Warningf("GetClientTrafficPerNodeMatrix: loadClientNodeTrafficForUser: %v", dbErr)
	}
	rows := make([]ClientTrafficPerNodeRow, 0, len(clients))
	for _, c := range clients {
		if c == nil {
			continue
		}
		el := strings.ToLower(c.Name)
		vals := make([]ClientTrafficPerNodeCell, len(cols))
		for i, n := range cols {
			a := aggs[n.Id]
			if a == nil || a.fetch != "ok" {
				vals[i] = ClientTrafficPerNodeCell{OK: false}
				continue
			}
			var up, down int64
			if dbTraffic != nil {
				if byNode, ok := dbTraffic[el]; ok {
					if v, ok := byNode[n.Id]; ok {
						up, down = v.Up, v.Down
					}
				}
			} else if t := a.traffic[el]; t != nil {
				up, down = t.up, t.down
			}
			// Both the per-node table and live fallback use core directions.
			// Match the client perspective of the standalone view.
			vals[i] = ClientTrafficPerNodeCell{
				Up:     down,
				Down:   up,
				Online: a.online[el],
				OK:     true,
			}
		}
		rows = append(rows, ClientTrafficPerNodeRow{Email: c.Name, Values: vals})
	}

	nodeTrafficSum := func(email string) int64 {
		el := strings.ToLower(email)
		if dbTraffic != nil {
			var t int64
			if byNode, ok := dbTraffic[el]; ok {
				for _, v := range byNode {
					t += v.Up + v.Down
				}
			}
			return t
		}
		var t int64
		for _, n := range cols {
			a := aggs[n.Id]
			if a == nil || a.fetch != "ok" {
				continue
			}
			if x := a.traffic[el]; x != nil {
				t += x.up + x.down
			}
		}
		return t
	}
	totals := make(map[string]int64, len(rows))
	for _, r := range rows {
		totals[r.Email] = nodeTrafficSum(r.Email)
	}
	sort.Slice(rows, func(i, j int) bool {
		return totals[rows[i].Email] > totals[rows[j].Email]
	})

	return &ClientTrafficPerNodeResponse{
		MultiNode: true,
		Nodes:     cols,
		Rows:      rows,
	}, nil
}

// UserOnlineSessionsFromNode is the worker response for GET /api/v1/user-online-sessions.
type UserOnlineSessionsFromNode struct {
	Email         string                 `json:"email"`
	Sessions      []xray.OnlineIPSession `json:"sessions"`
	DropAvailable bool                   `json:"dropAvailable"`
}

// GetUserOnlineSessionsFromNode fetches per-IP online sessions from a worker node.
// telemtUsername is the Telemt Control API identifier (see TelemtUsernameForClient); it is
// sent separately from email only when it differs, since Telemt's username rules are
// stricter than Xray's (ASCII-only) — see userOnlineSessions on the worker.
func (s *NodeService) GetUserOnlineSessionsFromNode(node *model.Node, email, telemtUsername string, reset bool) (*UserOnlineSessionsFromNode, error) {
	base := nodeRequestBaseURL(node)
	q := url.Values{}
	q.Set("email", email)
	if telemtUsername != "" && telemtUsername != email {
		q.Set("telemtUsername", telemtUsername)
	}
	if reset {
		q.Set("reset", "true")
	}
	u := fmt.Sprintf("%s/api/v1/user-online-sessions?%s", base, q.Encode())

	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()

	client, err := s.createHTTPClient(node, 30*time.Second)
	if err != nil {
		return nil, err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u, nil)
	if err != nil {
		return nil, err
	}
	if err := s.setNodeAuthHeader(node, req); err != nil {
		return nil, err
	}
	resp, err := client.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	body, _ := io.ReadAll(resp.Body)
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("node returned %d: %s", resp.StatusCode, string(body))
	}
	var out UserOnlineSessionsFromNode
	if err := json.Unmarshal(body, &out); err != nil {
		return nil, fmt.Errorf("decode user-online-sessions: %w", err)
	}
	return &out, nil
}

// PostDropConnectionsToNode calls POST /api/v1/drop-connections on a worker.
func (s *NodeService) PostDropConnectionsToNode(node *model.Node, emails []string) error {
	if len(emails) == 0 {
		return nil
	}
	u := fmt.Sprintf("%s/api/v1/drop-connections", nodeRequestBaseURL(node))
	payload, _ := json.Marshal(map[string][]string{"emails": emails})

	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()

	client, err := s.createHTTPClient(node, 60*time.Second)
	if err != nil {
		return err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, u, bytes.NewReader(payload))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/json")
	if err := s.setNodeAuthHeader(node, req); err != nil {
		return err
	}
	resp, err := client.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	body, _ := io.ReadAll(resp.Body)
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("node returned %d: %s", resp.StatusCode, string(body))
	}
	return nil
}

// PostDropIPsToNode calls POST /api/v1/drop-ips on a worker.
func (s *NodeService) PostDropIPsToNode(node *model.Node, ips []string) error {
	if len(ips) == 0 {
		return nil
	}
	u := fmt.Sprintf("%s/api/v1/drop-ips", nodeRequestBaseURL(node))
	payload, _ := json.Marshal(map[string][]string{"ips": ips})
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	client, err := s.createHTTPClient(node, 60*time.Second)
	if err != nil {
		return err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, u, bytes.NewReader(payload))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/json")
	if err := s.setNodeAuthHeader(node, req); err != nil {
		return err
	}
	resp, err := client.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	b, _ := io.ReadAll(resp.Body)
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("node returned %d: %s", resp.StatusCode, string(b))
	}
	return nil
}

// UpdateNodeTraffic updates traffic statistics for a node and checks traffic limit.
// Returns true if traffic limit is exceeded.
func (s *NodeService) UpdateNodeTraffic(nodeId int, up int64, down int64, sampleAt ...int64) (bool, error) {
	at := time.Now().UnixMilli()
	if len(sampleAt) > 0 {
		at = sampleAt[0]
	}
	var exceeded bool
	err := database.GetDB().Transaction(func(tx *gorm.DB) error {
		var err error
		exceeded, err = updateNodeTraffic(tx, nodeId, up, down, at)
		return err
	})
	return exceeded, err
}

func updateNodeTraffic(tx *gorm.DB, nodeId int, up, down, at int64) (bool, error) {
	trafficExceeded := false
	var node model.Node
	if err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).First(&node, nodeId).Error; err != nil {
		return false, fmt.Errorf("failed to get node: %w", err)
	}
	beforeUp, beforeDown := node.Up, node.Down
	newUp, newDown := node.Up+up, node.Down+down
	if node.TrafficLimitGB > 0 && newUp+newDown >= int64(node.TrafficLimitGB*1024*1024*1024) {
		trafficExceeded = true
		logger.Warningf("[Node: %s] Traffic limit exceeded", node.Name)
	}
	if err := tx.Model(&node).Updates(map[string]interface{}{"up": newUp, "down": newDown, "all_time": node.AllTime + up + down}).Error; err != nil {
		return false, fmt.Errorf("failed to update node traffic: %w", err)
	}
	return trafficExceeded, saveHistoryRows(tx, []model.TrafficHistoryOrigin{{Kind: "node", EntityID: nodeId, NodeID: -1, Up: beforeUp, Down: beforeDown, StartedAt: at}}, trafficBuckets("node", nodeId, -1, at, up, down), []model.TrafficHistoryCoverage{{Kind: "node", EntityID: nodeId, Bucket: at / trafficHistoryMinute * trafficHistoryMinute}})
}

// ResetNodeTraffic resets traffic statistics for a node.
func (s *NodeService) ResetNodeTraffic(nodeId int) error {
	db := database.GetDB()

	err := db.Model(&model.Node{}).Where("id = ?", nodeId).
		Updates(map[string]interface{}{
			"up":       0,
			"down":     0,
			"all_time": 0,
		}).Error

	if err != nil {
		return fmt.Errorf("failed to reset node traffic: %w", err)
	}

	return nil
}

// CollectNodeStats collects statistics from all nodes and aggregates them into the database.
// This should be called periodically (e.g., via cron job).
// New logic: collects traffic from nodes, calculates node traffic (sum of all inbounds on node),
// and client traffic (sum from all nodes through all inbounds).
func (s *NodeService) CollectNodeStats() error {
	// Check if multi-node mode is enabled
	settingService := SettingService{}
	multiMode, err := settingService.GetMultiNodeMode()
	if err != nil || !multiMode {
		setPanelClientLastConnectedNodes(nil)
		return nil // Skip if multi-node mode is not enabled
	}

	nodes, err := s.GetAllNodes()
	if err != nil {
		return fmt.Errorf("failed to get nodes: %w", err)
	}

	if len(nodes) == 0 {
		setPanelClientLastConnectedNodes(nil)
		return nil // No nodes to collect stats from
	}

	// Collect from all enabled nodes.
	// Do not hard-require inbound mappings here: when mappings are temporarily out of sync
	// (after restore/migration/manual DB edits), stats should still be visible instead of zero.
	nodesWithInbounds := make([]*model.Node, 0)
	for _, node := range nodes {
		if !node.Enable {
			continue
		}
		nodesWithInbounds = append(nodesWithInbounds, node)
	}

	if len(nodesWithInbounds) == 0 {
		setPanelClientLastConnectedNodes(nil)
		return nil // No nodes with assigned inbounds
	}

	// Get all inbounds to build tag->inboundId map
	db := database.GetDB()
	var allInbounds []*model.Inbound
	if err := db.Model(model.Inbound{}).Select("id, tag").Find(&allInbounds).Error; err != nil {
		return fmt.Errorf("failed to get inbounds: %w", err)
	}

	// Build tag -> inboundId map
	tagToInboundId := make(map[string]int)
	for _, inbound := range allInbounds {
		tagToInboundId[inbound.Tag] = inbound.Id
	}

	// Import services
	inboundService := &InboundService{}
	clientService := &ClientService{}
	wireGuardNames := clientService.wireGuardPubKeyToClientMap()

	// Collect stats from nodes with assigned inbounds concurrently
	// Each node is processed independently - failures are isolated
	type nodeStatsResult struct {
		node  *model.Node
		stats *NodeStatsResponse
		err   error
		skip  bool // no active stats source on the worker
	}

	results := make(chan nodeStatsResult, len(nodesWithInbounds))
	for _, node := range nodesWithInbounds {
		go func(n *model.Node) {
			if h, hErr := s.GetNodePublicHealth(n); hErr == nil && !h.hasStatsSource() {
				results <- nodeStatsResult{node: n, skip: true}
				return
			}
			// Use reset=true to get delta traffic (incremental values) instead of cumulative
			// This prevents double-counting when adding to database
			stats, err := s.GetNodeStats(n, true) // Reset counters to get delta
			results <- nodeStatsResult{node: n, stats: stats, err: err}
		}(node)
	}

	// Process results: calculate node traffic and client traffic
	nodeTrafficMap := make(map[int]struct {
		Up   int64
		Down int64
	}) // nodeId -> traffic
	var outboundDeltas []*xray.Traffic
	placementDeltas := make(map[int]model.PlacementTraffic)
	inboundTrafficMap := make(map[int]struct {
		Up   int64
		Down int64
	}) // inboundId -> traffic delta

	// Map to collect client traffic by email (aggregated across all nodes)
	// email -> traffic
	clientTrafficMap := make(map[string]*xray.ClientTraffic)

	onlineClientsMap := make(map[string]bool)
	onlineNodesByEmail := make(map[string][]int)
	responded := make(map[int]bool)
	onlineByNode := make(map[int]map[string]struct{})

	// Track success/failure counts for better logging
	successCount := 0
	failureCount := 0
	perNodeDeltas := make([]perNodeClientDelta, 0, 256)

	// Take checkpoint locks in a consistent order across panel replicas.
	polls := make([]nodeStatsResult, 0, len(nodesWithInbounds))
	for range nodesWithInbounds {
		polls = append(polls, <-results)
	}
	sort.Slice(polls, func(i, j int) bool { return polls[i].node.Id < polls[j].node.Id })
	telemtNames := telemtAliases()
	clientName := func(raw string) string {
		name := strings.TrimSpace(raw)
		if alias := telemtNames[strings.ToLower(name)]; alias != "" {
			name = alias
		}
		if wg := wireGuardNames[strings.ToLower(name)]; wg != "" {
			return wg
		}
		return name
	}
	tx := db.Begin()
	if tx.Error != nil {
		return tx.Error
	}
	defer tx.Rollback()
	for _, result := range polls {
		if result.skip {
			continue
		}
		if result.err != nil {
			failureCount++
			// Check if error is expected (XRAY not running, 404 for old nodes, timeout, 503, etc.)
			if isExpectedNodeStatsFailure(result.err) {
				logger.Debugf("[Node: %s] Skipping stats collection (expected error): %v", result.node.Name, result.err)
			} else {
				logger.Warningf("[Node: %s] Failed to get stats (unexpected error): %v", result.node.Name, result.err)
			}
			// Continue processing other nodes - error isolation
			continue
		}

		if result.stats == nil {
			failureCount++
			logger.Debugf("[Node: %s] Stats collection returned nil", result.node.Name)
			continue
		}

		// Collect online clients
		responded[result.node.Id] = true
		for _, email := range result.stats.OnlineClients {
			email = clientName(email)
			if email == "" {
				continue
			}
			k := strings.ToLower(email)
			onlineClientsMap[k] = true
			if onlineByNode[result.node.Id] == nil {
				onlineByNode[result.node.Id] = make(map[string]struct{})
			}
			if _, dup := onlineByNode[result.node.Id][k]; !dup {
				onlineByNode[result.node.Id][k] = struct{}{}
				onlineNodesByEmail[k] = append(onlineNodesByEmail[k], result.node.Id)
			}
		}
		if batch := result.stats.BatchID; batch != "" {
			if _, err := uuid.Parse(batch); err != nil {
				return fmt.Errorf("node %d returned invalid stats batch ID", result.node.Id)
			}
			if batch == result.node.StatsBatchID {
				continue
			}
			claim := tx.Table("nodes").Where("id = ? AND stats_batch_id = ?", result.node.Id, result.node.StatsBatchID).UpdateColumn("stats_batch_id", batch)
			if claim.Error != nil {
				return claim.Error
			}
			if claim.RowsAffected == 0 {
				continue
			}
		}
		successCount++
		var mappings []model.InboundNodeMapping
		if err := tx.Select("id", "inbound_id").Where("node_id = ?", result.node.Id).Find(&mappings).Error; err != nil {
			return err
		}
		nodeInboundIds := make(map[int]int, len(mappings))
		for _, m := range mappings {
			nodeInboundIds[m.InboundId] = m.Id
			placementDeltas[m.Id] = model.PlacementTraffic{}
		}
		hasNodeInboundMappings := len(nodeInboundIds) > 0

		// Calculate node traffic: sum of all inbound traffic on this node
		var nodeUp int64
		var nodeDown int64

		// Include outbound counters in the same checkpoint without counting
		// the same bytes twice in node totals.
		for _, nt := range result.stats.Traffic {
			if nt == nil {
				continue
			}
			if nt.IsOutbound {
				outboundDeltas = append(outboundDeltas, &xray.Traffic{Tag: nt.Tag, IsOutbound: true, Up: nt.Up, Down: nt.Down})
			}
			if !nt.IsInbound {
				continue
			}

			// Map tag to inboundId
			inboundId, ok := tagToInboundId[nt.Tag]
			if !ok {
				logger.Debugf("[Node: %s] Unknown tag in traffic: %s", result.node.Name, nt.Tag)
				continue
			}

			// Prefer strict mapping match.
			// Fallback: if node has no mappings in DB, still count known inbound tags from worker stats.
			mappingID := nodeInboundIds[inboundId]
			if hasNodeInboundMappings && mappingID == 0 {
				logger.Debugf("[Node: %s] Tag %s (inboundId %d) not assigned to this node, skipping",
					result.node.Name, nt.Tag, inboundId)
				continue
			}

			if mappingID != 0 {
				delta := placementDeltas[mappingID]
				delta.Up += nt.Up
				delta.Down += nt.Down
				placementDeltas[mappingID] = delta
			}
			// Add to node traffic
			nodeUp += nt.Up
			nodeDown += nt.Down
			// Also aggregate per-inbound deltas directly from node traffic tags.
			// In multi-node path clientTraffic may not carry inboundId, so inbound counters
			// must be updated from inbound tag traffic to avoid stale/zero inbound usage.
			it := inboundTrafficMap[inboundId]
			it.Up += nt.Up
			it.Down += nt.Down
			inboundTrafficMap[inboundId] = it
		}

		// Update node traffic
		nodeTraffic := nodeTrafficMap[result.node.Id]
		nodeTraffic.Up += nodeUp
		nodeTraffic.Down += nodeDown
		nodeTrafficMap[result.node.Id] = nodeTraffic

		// Process client traffic: aggregate by email across all nodes
		// API returns client traffic by email (sum of all inbounds on this node for that client)
		for _, nct := range result.stats.ClientTraffic {
			name := clientName(nct.Email)
			email := strings.ToLower(name)

			// Initialize or update client traffic map
			if clientTrafficMap[email] == nil {
				clientTrafficMap[email] = &xray.ClientTraffic{
					Email: name,
					Up:    0,
					Down:  0,
				}
			}

			// Sum traffic from this node (values are in bytes from Xray API)
			// Log if traffic seems unusually small (might indicate unit conversion issue)
			if nct.Up > 0 || nct.Down > 0 {
				logger.Debugf("[Node: %s] Client %s traffic: Up=%d bytes, Down=%d bytes",
					result.node.Name, email, nct.Up, nct.Down)
			}
			clientTrafficMap[email].Up += nct.Up
			clientTrafficMap[email].Down += nct.Down

			if nct.Up > 0 || nct.Down > 0 {
				perNodeDeltas = append(perNodeDeltas, perNodeClientDelta{
					NodeId: result.node.Id,
					Email:  name,
					Up:     nct.Up,
					Down:   nct.Down,
				})
			}
		}

	}

	sampleAt := time.Now().UnixMilli()
	for nodeId, traffic := range nodeTrafficMap {
		if traffic.Up == 0 && traffic.Down == 0 {
			if err := saveHistoryRows(tx, nil, nil, []model.TrafficHistoryCoverage{{Kind: "node", EntityID: nodeId, Bucket: sampleAt / trafficHistoryMinute * trafficHistoryMinute}}); err != nil {
				return err
			}
			continue
		}
		if _, err := updateNodeTraffic(tx, nodeId, traffic.Up, traffic.Down, sampleAt); err != nil {
			return err
		}
	}
	for inboundId, traffic := range inboundTrafficMap {
		if traffic.Up == 0 && traffic.Down == 0 {
			continue
		}
		res := tx.Model(&model.Inbound{}).Where("id = ?", inboundId).Updates(map[string]any{
			"up":       gorm.Expr("up + ?", traffic.Up),
			"down":     gorm.Expr("down + ?", traffic.Down),
			"all_time": gorm.Expr("all_time + ?", traffic.Up+traffic.Down),
		})
		if res.Error != nil {
			return fmt.Errorf("update traffic for inbound %d: %w", inboundId, res.Error)
		}
		if res.RowsAffected != 1 {
			return fmt.Errorf("inbound %d disappeared during stats collection", inboundId)
		}
	}
	for email := range onlineClientsMap {
		traffic := clientTrafficMap[email]
		if traffic == nil {
			traffic = &xray.ClientTraffic{Email: email}
			clientTrafficMap[email] = traffic
		}
		traffic.LastOnline = sampleAt
	}
	allClientTraffics := make([]*xray.ClientTraffic, 0, len(clientTrafficMap))
	for _, traffic := range clientTrafficMap {
		allClientTraffics = append(allClientTraffics, traffic)
	}
	var clientsToDisable map[string]string
	if len(allClientTraffics) > 0 {
		historyBatch := newTrafficHistoryBatch(sampleAt)
		clientsToDisable, _, err = clientService.addMappedClientTraffic(tx, allClientTraffics, perNodeDeltas, historyBatch)
		if err != nil {
			return err
		}
	}
	if err := (&OutboundService{}).addOutboundTraffic(tx, outboundDeltas); err != nil {
		return err
	}
	if err := tx.Commit().Error; err != nil {
		return err
	}
	interval, _ := settingService.GetNodeStatsCollectionIntervalSec()
	placementTraffic.publish(placementDeltas, interval)
	if len(clientsToDisable) > 0 {
		go func() {
			if _, err := clientService.DisableClientsByName(clientsToDisable, inboundService); err != nil {
				logger.Warningf("Failed to disable expired clients: %v", err)
			}
		}()
	}
	if successCount > 0 && len(allClientTraffics) == 0 {
		recordIdleClientTrafficPoll(sampleAt)
	}

	// Update online clients in process for GetOnlineClients() to work in multi-node mode
	onlineClientsList := make([]string, 0, len(onlineClientsMap))
	for email := range onlineClientsMap {
		onlineClientsList = append(onlineClientsList, email)
	}

	// Same as AddClientTraffic: must work when p==nil (multi-node — no local Xray process).
	setPanelOnlineClients(onlineClientsList)
	// Persist "client X was seen on node Y" (only nodes that answered this poll appear in onlineByNode;
	// a failed node never erases anything), then expose the live per-node online set.
	recordClientNodePresence(onlineByNode, sampleAt)
	setObservedPanelClients(onlineNodesByEmail, responded)

	// Log summary with success/failure counts for better visibility
	totalNodes := len(nodesWithInbounds)
	if failureCount > 0 {
		logger.Warningf("Node stats collection completed: %d/%d nodes succeeded, %d failed. Updated %d node traffics, %d inbound traffics, %d client traffics, %d online clients",
			successCount, totalNodes, failureCount, len(nodeTrafficMap), len(inboundTrafficMap), len(allClientTraffics), len(onlineClientsMap))
	} else {
		logger.Debugf("Collected stats from nodes: %d/%d nodes succeeded. Updated %d node traffics, %d inbound traffics, %d client traffics, %d online clients",
			successCount, totalNodes, len(nodeTrafficMap), len(inboundTrafficMap), len(allClientTraffics), len(onlineClientsMap))
	}

	if trafficHistoryMinuteRetentionDays > 0 {
		go pruneTrafficHistory()
	}
	return nil
}

// InboundNodeBindingInput configures subscription-facing fields when assigning nodes to an inbound (panel/API).
type InboundNodeBindingInput struct {
	NodeId                   int    `json:"nodeId"`
	PublishedAddress         string `json:"publishedAddress"`
	PublishedPort            int    `json:"publishedPort"`
	IncludeInSubscription    *bool  `json:"includeInSubscription,omitempty"`
	SubscriptionRemarkSuffix string `json:"subscriptionRemarkSuffix"`
	ServerDescription        string `json:"serverDescription"`
}

func (in InboundNodeBindingInput) effectiveIncludeInSubscription() bool {
	if in.IncludeInSubscription == nil {
		return true
	}
	return *in.IncludeInSubscription
}

func normalizeSubscriptionServerDescription(s string) string {
	s = strings.TrimSpace(s)
	if s == "" {
		return ""
	}
	const maxRunes = 30
	if utf8.RuneCountInString(s) <= maxRunes {
		return s
	}
	runes := []rune(s)
	return string(runes[:maxRunes])
}

// InboundNodeSubRow pairs a mapping row with its node for subscription link generation.
type InboundNodeSubRow struct {
	Mapping model.InboundNodeMapping
	Node    *model.Node
}

func dedupeInboundBindingNodes(bindings []InboundNodeBindingInput) []InboundNodeBindingInput {
	seen := make(map[int]struct{}, len(bindings))
	out := make([]InboundNodeBindingInput, 0, len(bindings))
	for _, b := range bindings {
		if b.NodeId <= 0 {
			continue
		}
		if _, ok := seen[b.NodeId]; ok {
			continue
		}
		seen[b.NodeId] = struct{}{}
		out = append(out, b)
	}
	return out
}

// GetInboundNodeBindingViews returns ordered subscription-binding rows for the panel.
func (s *NodeService) GetInboundNodeBindingViews(inboundId int) ([]model.InboundNodeBindingView, error) {
	db := database.GetDB()
	var mappings []model.InboundNodeMapping
	if err := db.Where("inbound_id = ?", inboundId).Order("sort_order ASC, id ASC").Find(&mappings).Error; err != nil {
		return nil, err
	}
	out := make([]model.InboundNodeBindingView, 0, len(mappings))
	for _, m := range mappings {
		v := model.InboundNodeBindingView{
			Traffic:                  placementTraffic.read(m.Id),
			NodeId:                   m.NodeId,
			SortOrder:                m.SortOrder,
			PublishedAddress:         m.PublishedAddress,
			PublishedPort:            m.PublishedPort,
			IncludeInSubscription:    m.IncludeInSubscription,
			SubscriptionRemarkSuffix: m.SubscriptionRemarkSuffix,
			ServerDescription:        m.ServerDescription,
		}
		if node, err := s.GetNode(m.NodeId); err == nil && node != nil {
			v.NodeName = node.Name
		}
		out = append(out, v)
	}
	return out, nil
}

// GetInboundNodeSubscriptionRows returns mappings with nodes in subscription order.
func (s *NodeService) GetInboundNodeSubscriptionRows(inboundId int) ([]InboundNodeSubRow, error) {
	db := database.GetDB()
	var mappings []model.InboundNodeMapping
	if err := db.Where("inbound_id = ?", inboundId).Order("sort_order ASC, id ASC").Find(&mappings).Error; err != nil {
		return nil, err
	}
	out := make([]InboundNodeSubRow, 0, len(mappings))
	for _, m := range mappings {
		node, err := s.GetNode(m.NodeId)
		if err != nil || node == nil {
			continue
		}
		out = append(out, InboundNodeSubRow{Mapping: m, Node: node})
	}
	return out, nil
}

// CheckInboundPortConflictOnNodes returns an error when any target node already hosts
// another inbound with the same port/listen (multi-node rule).
func (s *NodeService) CheckInboundPortConflictOnNodes(port int, listen, protocol string, nodeIds []int, excludeInboundId int) error {
	if model.NormalizeProtocol(model.Protocol(protocol)) == model.Tun {
		return nil
	}
	inbound := model.Inbound{Port: port, Listen: listen, Protocol: model.Protocol(protocol)}
	for _, nodeId := range nodeIds {
		if nodeId <= 0 {
			continue
		}
		existingInbounds, err := s.GetInboundsForNode(nodeId)
		if err != nil {
			return fmt.Errorf("failed to get inbounds for node %d: %w", nodeId, err)
		}
		for _, existingInbound := range existingInbounds {
			if existingInbound.Id != excludeInboundId && existingInbound.Port == inbound.Port && existingInbound.Listen == inbound.Listen && usesQUICListener(existingInbound.Protocol) == usesQUICListener(inbound.Protocol) {
				return fmt.Errorf("node %d is already assigned to inbound %d with port %d. One node cannot be assigned to two inbounds with the same port", nodeId, existingInbound.Id, inbound.Port)
			}
		}
	}
	return nil
}

// AssignInboundToNode assigns an inbound to a node.
func (s *NodeService) AssignInboundToNode(inboundId, nodeId int) error {
	return s.AssignInboundToNodesWithBindings(inboundId, []InboundNodeBindingInput{{NodeId: nodeId}})
}

// AssignInboundToNodes assigns an inbound to multiple nodes (subscription defaults; preserves prior overrides when fields are omitted).
func (s *NodeService) AssignInboundToNodes(inboundId int, nodeIds []int) error {
	defer TriggerHostSync()
	bindings := make([]InboundNodeBindingInput, 0, len(nodeIds))
	for _, id := range nodeIds {
		if id <= 0 {
			continue
		}
		bindings = append(bindings, InboundNodeBindingInput{NodeId: id})
	}
	return s.AssignInboundToNodesWithBindings(inboundId, bindings)
}

// AssignInboundToNodesWithBindings replaces inbound↔node mappings including subscription overrides.
func (s *NodeService) AssignInboundToNodesWithBindings(inboundId int, bindings []InboundNodeBindingInput) error {
	defer TriggerHostSync()
	bindings = dedupeInboundBindingNodes(bindings)
	db := database.GetDB()

	var inbound model.Inbound
	if err := db.Where("id = ?", inboundId).First(&inbound).Error; err != nil {
		return fmt.Errorf("failed to get inbound %d: %w", inboundId, err)
	}

	nodeIds := make([]int, 0, len(bindings))
	for _, b := range bindings {
		nodeIds = append(nodeIds, b.NodeId)
	}

	if err := s.CheckInboundPortConflictOnNodes(inbound.Port, inbound.Listen, string(inbound.Protocol), nodeIds, inboundId); err != nil {
		return err
	}
	// A hysteria2 port-hopping range must not capture another UDP listener (or
	// overlap another range) on any of the target nodes: the REDIRECT would
	// silently steal that inbound's traffic. Checked before any mapping write.
	if err := ValidateHysteriaMultiPortOnNodes(&inbound, nodeIds); err != nil {
		return err
	}

	var oldMappings []model.InboundNodeMapping
	if err := db.Where("inbound_id = ?", inboundId).Find(&oldMappings).Error; err != nil {
		return err
	}
	oldByNode := make(map[int]model.InboundNodeMapping, len(oldMappings))
	oldNodeIds := make([]int, 0, len(oldMappings))
	for _, m := range oldMappings {
		oldByNode[m.NodeId] = m
		oldNodeIds = append(oldNodeIds, m.NodeId)
	}

	if err := db.Where("inbound_id = ?", inboundId).Delete(&model.InboundNodeMapping{}).Error; err != nil {
		return err
	}

	// A plain "move" (one node replaced by one other, no explicit subscription fields): the description, remark suffix and
	// inclusion flag follow the inbound. The published address/port belong to the old server and are not carried over.
	var moveFrom *model.InboundNodeMapping
	if len(oldMappings) == 1 && len(bindings) == 1 {
		if _, stays := oldByNode[bindings[0].NodeId]; !stays {
			moveFrom = &oldMappings[0]
		}
	}

	for i, b := range bindings {
		if b.NodeId <= 0 {
			continue
		}
		hasExplicitInclude := b.IncludeInSubscription != nil
		hasExplicitPubAddr := strings.TrimSpace(b.PublishedAddress) != ""
		hasExplicitPubPort := b.PublishedPort != 0
		hasExplicitSuffix := strings.TrimSpace(b.SubscriptionRemarkSuffix) != ""
		hasExplicitDesc := strings.TrimSpace(b.ServerDescription) != ""
		legacyRow := !hasExplicitInclude && !hasExplicitPubAddr && !hasExplicitPubPort && !hasExplicitSuffix && !hasExplicitDesc

		m := model.InboundNodeMapping{
			InboundId:                inboundId,
			NodeId:                   b.NodeId,
			SortOrder:                i * 10,
			PublishedAddress:         strings.TrimSpace(b.PublishedAddress),
			PublishedPort:            b.PublishedPort,
			IncludeInSubscription:    b.effectiveIncludeInSubscription(),
			SubscriptionRemarkSuffix: strings.TrimSpace(b.SubscriptionRemarkSuffix),
			ServerDescription:        normalizeSubscriptionServerDescription(b.ServerDescription),
		}
		if prev, ok := oldByNode[b.NodeId]; ok && legacyRow {
			m.PublishedAddress = prev.PublishedAddress
			m.PublishedPort = prev.PublishedPort
			m.SubscriptionRemarkSuffix = prev.SubscriptionRemarkSuffix
			m.ServerDescription = prev.ServerDescription
			m.IncludeInSubscription = prev.IncludeInSubscription
		}
		if moveFrom != nil && legacyRow {
			m.SubscriptionRemarkSuffix = moveFrom.SubscriptionRemarkSuffix
			m.ServerDescription = moveFrom.ServerDescription
			m.IncludeInSubscription = moveFrom.IncludeInSubscription
		}
		if err := db.Create(&m).Error; err != nil {
			return err
		}
	}

	if err := s.syncInboundAssignmentToNodes(inboundId, oldNodeIds, nodeIds); err != nil {
		logger.Warningf("AssignInboundToNodesWithBindings: hot-sync failed for inbound %d: %v", inboundId, err)
	}
	return nil
}

func (s *NodeService) syncInboundAssignmentToNodes(inboundId int, oldNodeIds, newNodeIds []int) error {
	inboundSvc := InboundService{}
	inbound, err := inboundSvc.GetInbound(inboundId)
	if err != nil {
		return fmt.Errorf("load inbound %d: %w", inboundId, err)
	}

	oldSet := make(map[int]struct{}, len(oldNodeIds))
	for _, id := range oldNodeIds {
		if id > 0 {
			oldSet[id] = struct{}{}
		}
	}
	newSet := make(map[int]struct{}, len(newNodeIds))
	for _, id := range newNodeIds {
		if id > 0 {
			newSet[id] = struct{}{}
		}
	}

	added := make([]int, 0, len(newSet))
	removed := make([]int, 0, len(oldSet))
	for id := range newSet {
		if _, ok := oldSet[id]; !ok {
			added = append(added, id)
		}
	}
	for id := range oldSet {
		if _, ok := newSet[id]; !ok {
			removed = append(removed, id)
		}
	}

	if len(added) == 0 && len(removed) == 0 {
		return nil
	}

	var inboundJSON []byte
	if inbound.Enable && len(added) > 0 {
		xs := XrayService{
			inboundService: inboundSvc,
			settingService: SettingService{},
		}
		cfg, err := xs.PreviewInboundCoreConfig(inbound)
		if err != nil {
			return fmt.Errorf("build inbound config for hot-sync: %w", err)
		}
		inboundJSON, err = json.MarshalIndent(cfg, "", "  ")
		if err != nil {
			return fmt.Errorf("marshal inbound config for hot-sync: %w", err)
		}
	}

	var mu sync.Mutex
	var errs []error
	var wg sync.WaitGroup
	recordErr := func(err error) {
		if err == nil {
			return
		}
		mu.Lock()
		errs = append(errs, err)
		mu.Unlock()
	}

	for _, nodeId := range removed {
		nid := nodeId
		wg.Add(1)
		go func() {
			defer wg.Done()
			node, err := s.GetNode(nid)
			if err != nil {
				recordErr(fmt.Errorf("load node %d for inbound removal: %w", nid, err))
				return
			}
			if err := withNodeNatPushLock(node.Id, func() error {
				// ok=false (DB error) leaves intents nil: the field is omitted and
				// the node keeps its NAT rules untouched.
				intents, _ := s.UDPHopNatIntentsForNode(node)
				return s.RemoveInboundFromNode(node, inbound.Tag, intents)
			}); err != nil {
				recordErr(fmt.Errorf("remove inbound %s from node %s: %w", inbound.Tag, node.Name, err))
				return
			}
			logger.Infof("[Node: %s] Inbound %s removed after reassignment", node.Name, inbound.Tag)
		}()
	}

	if inbound.Enable && len(added) > 0 {
		for _, nodeId := range added {
			nid := nodeId
			wg.Add(1)
			go func() {
				defer wg.Done()
				node, err := s.GetNode(nid)
				if err != nil {
					recordErr(fmt.Errorf("load node %d for inbound apply: %w", nid, err))
					return
				}
				// The fallback inside also ships a full udphopNat list, so the
				// whole update+fallback stays under one per-node lock.
				if err := withNodeNatPushLock(node.Id, func() error {
					intents, _ := s.UDPHopNatIntentsForNode(node) // nil on load error = field omitted
					return s.UpdateInboundOnNodeWithFallback(node, inboundJSON, intents)
				}); err != nil {
					recordErr(fmt.Errorf("apply inbound %s to node %s: %w", inbound.Tag, node.Name, err))
					return
				}
				logger.Infof("[Node: %s] Inbound %s applied after reassignment via API", node.Name, inbound.Tag)
			}()
		}
	}

	wg.Wait()
	if len(errs) > 0 {
		return fmt.Errorf("%d sync errors (first: %v)", len(errs), errs[0])
	}
	return nil
}

// UnassignInboundFromNode removes the assignment of an inbound from its node.
// The inbound is also taken off the nodes that carried it, so nothing keeps listening there.
func (s *NodeService) UnassignInboundFromNode(inboundId int) error {
	return s.AssignInboundToNodesWithBindings(inboundId, nil)
}

// GetNodesForOutbound retrieves all nodes assigned to a specific outbound.
func (s *NodeService) GetNodesForOutbound(outboundId int) ([]*model.Node, error) {
	db := database.GetDB()
	var nodes []*model.Node

	err := db.Model(model.Node{}).
		Joins("INNER JOIN outbound_node_mappings ON nodes.id = outbound_node_mappings.node_id").
		Where("outbound_node_mappings.outbound_id = ?", outboundId).
		Find(&nodes).Error

	if err != nil && err != gorm.ErrRecordNotFound {
		return nil, err
	}

	return nodes, nil
}

// AssignOutboundToNode assigns an outbound to a node.
func (s *NodeService) AssignOutboundToNode(outboundId, nodeId int) error {
	db := database.GetDB()
	mapping := &model.OutboundNodeMapping{
		OutboundId: outboundId,
		NodeId:     nodeId,
	}
	return db.Save(mapping).Error
}

// AssignOutboundToNodes assigns an outbound to multiple nodes.
// Validates that nodes are not already assigned to other outbounds.
func (s *NodeService) AssignOutboundToNodes(outboundId int, nodeIds []int) error {
	if len(nodeIds) == 0 {
		// Remove all assignments if no nodes provided
		db := database.GetDB()
		return db.Where("outbound_id = ?", outboundId).Delete(&model.OutboundNodeMapping{}).Error
	}

	// Check if any nodes are already assigned to other outbounds
	outboundService := OutboundService{}
	conflictingNodes, err := outboundService.checkNodeAssignedToOtherOutbound(nodeIds, outboundId)
	if err != nil {
		return fmt.Errorf("failed to check node assignments: %w", err)
	}

	if len(conflictingNodes) > 0 {
		// Get node names for error message
		db := database.GetDB()
		var nodes []model.Node
		db.Where("id IN ?", conflictingNodes).Find(&nodes)
		nodeNames := make([]string, len(nodes))
		for i, node := range nodes {
			nodeNames[i] = node.Name
		}
		return fmt.Errorf("nodes already assigned to other outbound: %v", nodeNames)
	}

	db := database.GetDB()
	// First, remove all existing assignments
	if err := db.Where("outbound_id = ?", outboundId).Delete(&model.OutboundNodeMapping{}).Error; err != nil {
		return err
	}

	// Then, create new assignments
	for _, nodeId := range nodeIds {
		if nodeId > 0 {
			mapping := &model.OutboundNodeMapping{
				OutboundId: outboundId,
				NodeId:     nodeId,
			}
			if err := db.Create(mapping).Error; err != nil {
				return err
			}
		}
	}
	return nil
}

// UnassignOutboundFromNode removes the assignment of an outbound from its node.
func (s *NodeService) UnassignOutboundFromNode(outboundId int) error {
	db := database.GetDB()
	return db.Where("outbound_id = ?", outboundId).Delete(&model.OutboundNodeMapping{}).Error
}

// ApplyWorkerConfigMeta is optional metadata sent with worker apply-config (hashes for tracing and integrity).
type ApplyWorkerConfigMeta struct {
	// CoreProfileHash is SHA-256 hex of the panel core profile ConfigJson when this build used a profile (optional).
	CoreProfileHash string
	// ExpectedPayloadSha256 is SHA-256 hex of the exact Xray JSON bytes in the request "config" field (optional).
	ExpectedPayloadSha256 string
	// ForceReload skips the canonical unchanged check and always restarts Xray when it is running.
	ForceReload bool
}

// NewApplyWorkerConfigMeta builds metadata for apply-config: payload hash always set; core profile hash may be empty.
func NewApplyWorkerConfigMeta(workerJSON []byte, coreProfileHashHex string) *ApplyWorkerConfigMeta {
	if len(workerJSON) == 0 {
		return nil
	}
	// The envelope marshals "config" as a RawMessage. JSON encoding compacts
	// whitespace and escapes HTML characters before the worker hashes the bytes.
	wireJSON, err := json.Marshal(json.RawMessage(workerJSON))
	if err != nil {
		return nil
	}
	sum := sha256.Sum256(wireJSON)
	return &ApplyWorkerConfigMeta{
		CoreProfileHash:       coreProfileHashHex,
		ExpectedPayloadSha256: hex.EncodeToString(sum[:]),
	}
}

// applyConfigNodeResult is the part of the node's apply-config answer the panel
// caches locally. nil means the body did not parse, so state has to be probed.
type applyConfigNodeResult struct {
	XrayRunning       bool
	CoreProfileHash   string
	ConfigHashMatched bool
}

// applyNodeStateAfterApplyConfig caches the state the node reported, or probes the
// worker when the answer did not parse. The probes can cost seconds (status/health
// HTTP calls), so callers holding the per-node NAT push lock must call this only
// after releasing it. Cached state is not versioned: an out-of-order touch can
// leave it briefly stale until the next health tick rewrites it — best effort.
func (s *NodeService) applyNodeStateAfterApplyConfig(node *model.Node, result *applyConfigNodeResult) {
	if result != nil {
		if result.XrayRunning {
			_ = s.SetNodeXrayState(node.Id, model.NodeXrayRunning)
		} else {
			_ = s.SetNodeXrayState(node.Id, model.NodeXrayStopped)
		}
	} else {
		_ = s.RefreshNodeXrayStateFromWorker(node)
	}
	_ = s.RefreshNodeTelemtStateFromWorker(node)
	_ = s.RefreshNodeAmneziaWgStateFromWorker(node)
}

// sendApplyConfigToNode performs the apply-config HTTP call and logs the answer.
// It deliberately does not touch cached node state; that belongs to
// applyNodeStateAfterApplyConfig, which a locked caller must call after unlocking.
// udphopNat is a pointer with an explicit contract: nil OMITS the field (the node
// leaves its NAT chain untouched — used when the panel cannot load the desired
// rules), non-nil is sent as-is and an empty list means "remove every rule".
func (s *NodeService) sendApplyConfigToNode(node *model.Node, xrayConfig []byte, telemt *[]TelemtNodePayload, amneziawg *[]AmneziaWGNodePayload, telemtWeb *[]telemtweb.Vhost, udphopNat *[]finalmask.UDPHopNatIntent, meta *ApplyWorkerConfigMeta) (result *applyConfigNodeResult, err error) {
	defer logNodeAction(node, "config", "apply config", time.Now())(&err)
	// Use reasonable timeout for apply-config (30 seconds should be enough for most cases)
	// If config is very large or node is slow, this can be increased
	client, err := s.createHTTPClient(node, 30*time.Second)
	if err != nil {
		return nil, fmt.Errorf("failed to create HTTP client: %w", err)
	}

	panelURL := s.getPanelURL()

	requestBody := map[string]interface{}{
		"config": json.RawMessage(xrayConfig),
		"nodeId": node.Id,
	}
	if panelURL != "" {
		requestBody["panelUrl"] = panelURL
	}
	if telemt != nil {
		// Force a non-nil slice so JSON encodes as `[]` (clear all Telemt) rather than
		// `null` — workers treat `null`/missing as "leave Telemt untouched", which would
		// leave stale sidecars running after the admin unassigns Telemt from the node.
		payload := *telemt
		if payload == nil {
			payload = []TelemtNodePayload{}
		}
		requestBody["telemt"] = payload
	}
	if amneziawg != nil {
		payload := *amneziawg
		if payload == nil {
			payload = []AmneziaWGNodePayload{}
		}
		requestBody["amneziawg"] = payload
	}
	if telemtWeb != nil {
		payload := *telemtWeb
		if payload == nil {
			payload = []telemtweb.Vhost{}
		}
		requestBody["telemtWeb"] = payload
	}
	// Explicit contract: a nil pointer means "do not send the field" so the node
	// keeps its current chain; a non-nil empty list means "remove all rules".
	if udphopNat != nil {
		payload := *udphopNat
		if payload == nil {
			payload = []finalmask.UDPHopNatIntent{}
		}
		requestBody["udphopNat"] = payload
	}
	if meta != nil {
		if meta.CoreProfileHash != "" {
			requestBody["coreProfileHash"] = meta.CoreProfileHash
		}
		if meta.ExpectedPayloadSha256 != "" {
			requestBody["expectedConfigSha256"] = meta.ExpectedPayloadSha256
		}
		if meta.ForceReload {
			requestBody["forceReload"] = true
		}
	}
	settingSvc := SettingService{}
	if allSetting, err := settingSvc.GetAllSetting(); err == nil {
		requestBody["logRotate"] = LogRotatePayload(allSetting)
	} else {
		requestBody["logRotate"] = LogRotatePayload(nil)
	}

	requestJSON, err := json.Marshal(requestBody)
	if err != nil {
		return nil, fmt.Errorf("failed to marshal request: %w", err)
	}

	url := fmt.Sprintf("%s/api/v1/apply-config", nodeRequestBaseURL(node))
	logger.Infof("[Node: %s] Sending config to %s (config size: %d bytes, panelURL: %s)", node.Name, url, len(xrayConfig), panelURL)

	req, err := http.NewRequest("POST", url, bytes.NewBuffer(requestJSON))
	if err != nil {
		return nil, err
	}

	req.Header.Set("Content-Type", "application/json")
	if err := s.setNodeAuthHeader(node, req); err != nil {
		return nil, err
	}
	logger.Debugf("[Node: %s] Request headers: Content-Type=%s, Authorization=Bearer %s...", node.Name, req.Header.Get("Content-Type"), authDebugPrefix(node))

	resp, err := client.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()

	respBody, _ := io.ReadAll(resp.Body)
	if resp.StatusCode != http.StatusOK {
		_ = s.SetNodeXrayState(node.Id, model.NodeXrayError)
		return nil, fmt.Errorf("node returned status %d: %s", resp.StatusCode, string(respBody))
	}

	var applyResp struct {
		AppliedAt         int64  `json:"appliedAt"`
		ConfigSha256      string `json:"configSha256"`
		CoreProfileHash   string `json:"coreProfileHash,omitempty"`
		ConfigSha256Match *bool  `json:"configSha256Match,omitempty"`
		XrayVersion       string `json:"xrayVersion"`
		XrayRunning       bool   `json:"xrayRunning"`
		Message           string `json:"message"`
	}
	parseOK := json.Unmarshal(respBody, &applyResp) == nil
	// The node applied the config but could not reconcile its udphop NAT chain
	// (e.g. missing CAP_NET_ADMIN): surfaced, never fatal for xray.
	logUDPHopNatErrors(node, "apply-config", parseUDPHopNatErrors(respBody))
	if parseOK && (applyResp.AppliedAt != 0 || applyResp.ConfigSha256 != "") {
		var matchStr string
		if applyResp.ConfigSha256Match != nil {
			matchStr = fmt.Sprintf(" configSha256Match=%v", *applyResp.ConfigSha256Match)
		}
		logger.Infof("[Node: %s] apply-config ok: appliedAt=%d configSha256=%s coreProfileHash=%s%s xrayVersion=%q xrayRunning=%v",
			node.Name, applyResp.AppliedAt, applyResp.ConfigSha256, applyResp.CoreProfileHash, matchStr, applyResp.XrayVersion, applyResp.XrayRunning)
	}
	if parseOK {
		result = &applyConfigNodeResult{XrayRunning: applyResp.XrayRunning, CoreProfileHash: applyResp.CoreProfileHash,
			ConfigHashMatched: meta != nil && strings.EqualFold(applyResp.ConfigSha256, meta.ExpectedPayloadSha256) &&
				applyResp.ConfigSha256Match != nil && *applyResp.ConfigSha256Match}
	}
	return result, nil
}

// udphopNatPreLockHook is a test seam called immediately before the full-apply
// helper takes the per-node push lock — after the caller's config build, before
// the NAT list is read. Production leaves it nil (one nil check per full apply).
var udphopNatPreLockHook func()

// applyConfigToNodeWithFreshUDPHopNat pushes a full apply-config envelope and
// re-reads the udphopNat intent list INSIDE the per-node push lock. Every sender
// of a full apply-config must go through this helper and never pass a list built
// before the lock: the node reconciles its NAT chain last-writer-wins with no
// version/epoch check, so a stale list that lands after a newer instant
// remove/update push resurrects (or drops) REDIRECT rules for good — there is no
// periodic full sync in the steady state.
//
// Scope of the guarantee: only the NAT list is fresh — it reflects every DB
// commit up to the moment the lock is taken. xrayConfig and the sidecar payloads
// are built by the caller BEFORE the lock and may be older than a concurrent
// change (same last-writer-wins caveat as any apply-config).
// The lock covers the intent read and the apply-config HTTP call only; the state
// refresh afterwards (worker probes) runs after unlocking, because it can cost
// seconds and must not queue instant pushes on this node.
// If the intent list cannot be loaded, the field is omitted (natPtr stays nil)
// and the node keeps its current rules: a transient DB error must never clear
// the whole chain.
func (s *NodeService) applyConfigToNodeWithFreshUDPHopNat(node *model.Node, xrayConfig []byte, telemt *[]TelemtNodePayload, amneziawg *[]AmneziaWGNodePayload, telemtWeb *[]telemtweb.Vhost, meta *ApplyWorkerConfigMeta) error {
	if node == nil {
		return fmt.Errorf("node is nil")
	}
	if udphopNatPreLockHook != nil {
		udphopNatPreLockHook()
	}
	var natPtr *[]finalmask.UDPHopNatIntent
	var result *applyConfigNodeResult
	err := withNodeNatPushLock(node.Id, func() error {
		if intents, ok := s.UDPHopNatIntentsForNode(node); ok {
			natPtr = &intents
		}
		var sendErr error
		result, sendErr = s.sendApplyConfigToNode(node, xrayConfig, telemt, amneziawg, telemtWeb, natPtr, meta)
		return sendErr
	})
	if err != nil {
		return err
	}
	s.applyNodeStateAfterApplyConfig(node, result)
	return nil
}

// ApplySidecarsToNode pushes Telemt / AmneziaWG / Telemt-WEB-vhost payloads to a worker
// without touching Xray-core.
func (s *NodeService) ApplySidecarsToNode(node *model.Node, telemt *[]TelemtNodePayload, amneziawg *[]AmneziaWGNodePayload, telemtWeb *[]telemtweb.Vhost) (err error) {
	defer logNodeAction(node, "config", "apply sidecars (telemt/amneziawg)", time.Now())(&err)
	client, err := s.createHTTPClient(node, 30*time.Second)
	if err != nil {
		return fmt.Errorf("failed to create HTTP client: %w", err)
	}

	panelURL := s.getPanelURL()
	requestBody := map[string]interface{}{
		"nodeId": node.Id,
	}
	if panelURL != "" {
		requestBody["panelUrl"] = panelURL
	}
	if telemt != nil {
		payload := *telemt
		if payload == nil {
			payload = []TelemtNodePayload{}
		}
		requestBody["telemt"] = payload
	}
	if amneziawg != nil {
		payload := *amneziawg
		if payload == nil {
			payload = []AmneziaWGNodePayload{}
		}
		requestBody["amneziawg"] = payload
	}
	if telemtWeb != nil {
		payload := *telemtWeb
		if payload == nil {
			payload = []telemtweb.Vhost{}
		}
		requestBody["telemtWeb"] = payload
	}

	requestJSON, err := json.Marshal(requestBody)
	if err != nil {
		return fmt.Errorf("failed to marshal request: %w", err)
	}

	url := fmt.Sprintf("%s/api/v1/apply-sidecars", nodeRequestBaseURL(node))
	logger.Infof("[Node: %s] apply-sidecars to %s (%d bytes)", node.Name, url, len(requestJSON))

	req, err := http.NewRequest("POST", url, bytes.NewBuffer(requestJSON))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/json")
	if err := s.setNodeAuthHeader(node, req); err != nil {
		return err
	}

	resp, err := client.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()

	respBody, _ := io.ReadAll(resp.Body)
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("node returned status %d: %s", resp.StatusCode, string(respBody))
	}

	_ = s.RefreshNodeTelemtStateFromWorker(node)
	_ = s.RefreshNodeAmneziaWgStateFromWorker(node)
	return nil
}

// ApplySessionIPBlockRoutingToNode updates one session-IP routing rule on a worker via RoutingService (no full apply-config).
func (s *NodeService) ApplySessionIPBlockRoutingToNode(node *model.Node, blocked bool, ruleTag, email, cidr string) error {
	client, err := s.createHTTPClient(node, 15*time.Second)
	if err != nil {
		return fmt.Errorf("failed to create HTTP client: %w", err)
	}
	body := map[string]interface{}{
		"blocked": blocked,
		"ruleTag": ruleTag,
		"email":   email,
		"cidr":    cidr,
	}
	requestJSON, err := json.Marshal(body)
	if err != nil {
		return fmt.Errorf("failed to marshal request: %w", err)
	}
	url := fmt.Sprintf("%s/api/v1/session-ip-block-routing", nodeRequestBaseURL(node))
	req, err := http.NewRequest("POST", url, bytes.NewBuffer(requestJSON))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/json")
	if err := s.setNodeAuthHeader(node, req); err != nil {
		return err
	}
	resp, err := client.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	respBody, _ := io.ReadAll(resp.Body)
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("node returned status %d: %s", resp.StatusCode, string(respBody))
	}
	return nil
}

// AddUserToNode adds a user to an inbound on a node via Xray API (instant, no restart).
func (s *NodeService) AddUserToNode(node *model.Node, protocol, inboundTag string, user map[string]interface{}) error {
	if model.NormalizeProtocol(model.Protocol(strings.ToLower(strings.TrimSpace(protocol)))) == model.Telemt {
		return nil
	}
	client, err := s.createHTTPClient(node, 10*time.Second)
	if err != nil {
		return fmt.Errorf("failed to create HTTP client: %w", err)
	}

	requestBody := map[string]interface{}{
		"protocol":   protocol,
		"inboundTag": inboundTag,
		"user":       user,
	}

	requestJSON, err := json.Marshal(requestBody)
	if err != nil {
		return fmt.Errorf("failed to marshal request: %w", err)
	}

	url := fmt.Sprintf("%s/api/v1/add-user", nodeRequestBaseURL(node))
	logger.Debugf("[Node: %s] Adding user via API: %s in inbound %s", node.Name, user["email"], inboundTag)

	req, err := http.NewRequest("POST", url, bytes.NewBuffer(requestJSON))
	if err != nil {
		return err
	}

	req.Header.Set("Content-Type", "application/json")
	if err := s.setNodeAuthHeader(node, req); err != nil {
		return err
	}

	resp, err := client.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		body, _ := io.ReadAll(resp.Body)
		bodyStr := string(body)
		// Check if user already exists (this is OK - user is already in Xray)
		if strings.Contains(bodyStr, "already exists") {
			logger.Infof("[Node: %s] User %s already exists in inbound %s - this is OK", node.Name, user["email"], inboundTag)
			return nil // Already exists is OK
		}
		return fmt.Errorf("node returned status %d: %s", resp.StatusCode, bodyStr)
	}

	logger.Infof("[Node: %s] User added successfully via API: %s in inbound %s", node.Name, user["email"], inboundTag)
	return nil
}

// RemoveUserFromNode removes a user from an inbound on a node via Xray API (instant, no restart).
func (s *NodeService) RemoveUserFromNode(node *model.Node, inboundTag, email string) error {
	client, err := s.createHTTPClient(node, 10*time.Second)
	if err != nil {
		return fmt.Errorf("failed to create HTTP client: %w", err)
	}

	requestBody := map[string]interface{}{
		"inboundTag": inboundTag,
		"email":      email,
	}

	requestJSON, err := json.Marshal(requestBody)
	if err != nil {
		return fmt.Errorf("failed to marshal request: %w", err)
	}

	url := fmt.Sprintf("%s/api/v1/remove-user", nodeRequestBaseURL(node))
	logger.Debugf("[Node: %s] Removing user via API: %s from inbound %s", node.Name, email, inboundTag)

	req, err := http.NewRequest("POST", url, bytes.NewBuffer(requestJSON))
	if err != nil {
		return err
	}

	req.Header.Set("Content-Type", "application/json")
	if err := s.setNodeAuthHeader(node, req); err != nil {
		return err
	}

	resp, err := client.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		body, _ := io.ReadAll(resp.Body)
		// Check if user not found (this is OK - might already be removed)
		if strings.Contains(string(body), "not found") || strings.Contains(string(body), "already removed") {
			logger.Debugf("[Node: %s] User %s already removed or not found in inbound %s", node.Name, email, inboundTag)
			return nil
		}
		return fmt.Errorf("node returned status %d: %s", resp.StatusCode, string(body))
	}

	logger.Infof("[Node: %s] User removed successfully via API: %s from inbound %s", node.Name, email, inboundTag)
	return nil
}

// applyFullWorkerConfigToNode pushes the full Xray + sidecar payload (apply-config).
// Its only caller (UpdateInboundOnNodeWithFallback) runs under the per-node NAT
// push lock, so the udphopNat list is read from the DB while that lock is held.
// The post-send state refresh is handed to a goroutine: the worker probes can
// cost seconds and must not extend the caller's critical section.
func (s *NodeService) applyFullWorkerConfigToNode(node *model.Node, forceReload bool) error {
	xs := NewXrayService()
	cfgJSON, coreH, cfgErr := xs.BuildWorkerXrayConfigForNodeWithMeta(node)
	if cfgErr != nil {
		return fmt.Errorf("build full worker config: %w", cfgErr)
	}
	ibs, _ := xs.InboundsForWorkerNode(node)
	telm, awg, webv, _ := BuildWorkerSidecarPayloadsForNode(node, ibs)
	meta := NewApplyWorkerConfigMeta(cfgJSON, coreH)
	if meta != nil {
		meta.ForceReload = forceReload
	}
	intents, ok := s.UDPHopNatIntentsForNode(node)
	var natPtr *[]finalmask.UDPHopNatIntent
	if ok {
		natPtr = &intents
	}
	result, apErr := s.sendApplyConfigToNode(node, cfgJSON, &telm, &awg, &webv, natPtr, meta)
	if apErr != nil {
		return apErr
	}
	go s.applyNodeStateAfterApplyConfig(node, result)
	if forceReload {
		logger.Infof("[Node: %s] Full worker config applied via apply-config (force reload)", node.Name)
	} else {
		logger.Infof("[Node: %s] Full worker config applied via apply-config", node.Name)
	}
	return nil
}

func inboundAPIFailureWarrantsFullConfigFallback(err error) bool {
	if err == nil {
		return false
	}
	msg := strings.ToLower(err.Error())
	return strings.Contains(msg, "wire-format") ||
		strings.Contains(msg, "failed to add updated inbound") ||
		strings.Contains(msg, "status 500") ||
		strings.Contains(msg, "xray is not running")
}

// UpdateInboundOnNodeWithFallback updates one inbound via API; on hard failure applies full worker config.
// udphopNat (may be nil) rides the instant request so the node reconciles its NAT rules
// without waiting for the next full apply-config (see UDPHopNatIntentsForNode).
// Both the instant attempt and the fallback are called by paths that hold the
// per-node NAT push lock, so the list read stays inside the callers' critical section.
func (s *NodeService) UpdateInboundOnNodeWithFallback(node *model.Node, inboundConfig []byte, udphopNat []finalmask.UDPHopNatIntent) error {
	err := s.UpdateInboundOnNode(node, inboundConfig, udphopNat)
	if err == nil {
		return nil
	}
	if !inboundAPIFailureWarrantsFullConfigFallback(err) {
		return err
	}
	logger.Warningf("[Node: %s] update-inbound failed (%v), falling back to apply-config with force reload", node.Name, err)
	if fbErr := s.applyFullWorkerConfigToNode(node, true); fbErr != nil {
		return fmt.Errorf("update-inbound failed: %w; apply-config fallback failed: %v", err, fbErr)
	}
	return nil
}

// nodeNatPushMu serializes the "read the current udphopNat list + push it" pair per
// node. The panel ships FULL intent lists from several independent places, and a
// late goroutine carrying an older list could land last and leave the node with the
// REDIRECT rules of an already removed inbound forever (the node has no periodic
// full sync in the steady state; last writer wins, there is no epoch/version).
// Reading the list INSIDE the lock makes the last lock holder ship the newest DB
// state, so for the udphopNat list the wire order follows the DB commit order.
// Scope guarantee (every sender of a NAT-bearing envelope):
//   - instant update/remove-inbound: inbound.go DelInbound / UpdateInbound;
//   - reassignment add/remove goroutines (AssignInboundToNodesWithBindings);
//   - their apply-config fallback (applyFullWorkerConfigToNode, called under the lock;
//     it hands the post-send state refresh to a goroutine so probes stay off the lock);
//   - full apply-config senders: xray.go applyWorkerConfigToNodeIDsMulti (incl. the
//     async ApplyWorkerConfigToNodeIDs/ApplyWorkerConfigToNodeIDsAsync path),
//     node.go MaybePushWorkerConfigIfCoresDown and telemt_session_sync.go — all three
//     go through applyConfigToNodeWithFreshUDPHopNat.
//
// NOT under the lock: the node-initiated pull-xray-config handler
// (web/controller/api.go) — it answers a node request rather than pushing, and
// panel-side locking cannot order the node's own apply of that response; it is
// startup-only in practice. Closing it needs node-side versioning, not this lock.
//
// Lock ordering: the lock is acquired at the top of the push goroutines (no DB
// transaction or other service mutex is held at that point) and guards the intent
// read plus the apply-config/instant HTTP call to the node (the fallback also
// builds its config under it). Never call withNodeNatPushLock re-entrantly:
// sync.Mutex is not reentrant, and locked instant paths must call
// UpdateInboundOnNode / RemoveInboundFromNode / applyFullWorkerConfigToNode
// directly, not the fresh-NAT helper.
// Key = node id; value = *sync.Mutex.
var nodeNatPushMu sync.Map

// withNodeNatPushLock runs fn while holding the node's udphopNat push lock. Callers
// must compute the intent list inside fn (before the HTTP call), not pass it in.
func withNodeNatPushLock(nodeID int, fn func() error) error {
	if fn == nil {
		return nil
	}
	m, _ := nodeNatPushMu.LoadOrStore(nodeID, &sync.Mutex{})
	mu, ok := m.(*sync.Mutex)
	if !ok { // defensive: never panic on a poisoned map entry
		return fn()
	}
	mu.Lock()
	defer mu.Unlock()
	return fn()
}

// UDPHopNatIntentsForNode loads the node's assigned inbounds and derives the
// desired udphop NAT intents (full set, not a delta — the node reconcile is
// idempotent). ok is false when the inbounds cannot be loaded: callers must then
// OMIT the udphopNat field instead of sending an empty list, because the node
// reads an empty list as "reconcile to nothing" and would drop every REDIRECT
// rule on a transient panel-side DB error. The success case is always a non-nil
// slice (an empty list there means "the node should truly have no rules").
func (s *NodeService) UDPHopNatIntentsForNode(node *model.Node) (intents []finalmask.UDPHopNatIntent, ok bool) {
	if node == nil {
		return nil, false
	}
	ibs, err := s.GetInboundsForNode(node.Id)
	if err != nil {
		logger.Warningf("[Node: %s] udphopNat: load inbounds: %v (NAT rules left untouched)", node.Name, err)
		return nil, false
	}
	return BuildUDPHopNatIntentsForNode(ibs), true
}

// UpdateInboundOnNode updates an inbound configuration on a node via Xray API (instant, no restart).
// This is faster than full config reload - it uses DelInbound + AddInbound.
// udphopNat != nil adds the desired NAT rule list to the envelope (nil omits the field).
func (s *NodeService) UpdateInboundOnNode(node *model.Node, inboundConfig []byte, udphopNat []finalmask.UDPHopNatIntent) error {
	client, err := s.createHTTPClient(node, 10*time.Second)
	if err != nil {
		return fmt.Errorf("failed to create HTTP client: %w", err)
	}

	requestBody := map[string]interface{}{
		"inboundConfig": json.RawMessage(inboundConfig),
	}
	if udphopNat != nil {
		requestBody["udphopNat"] = udphopNat
	}

	requestJSON, err := json.Marshal(requestBody)
	if err != nil {
		return fmt.Errorf("failed to marshal request: %w", err)
	}

	// Parse inbound config to get tag for logging
	var inboundJSON map[string]interface{}
	tag := "unknown"
	if err := json.Unmarshal(inboundConfig, &inboundJSON); err == nil {
		if t, ok := inboundJSON["tag"].(string); ok {
			tag = t
		}
	}

	url := fmt.Sprintf("%s/api/v1/update-inbound", nodeRequestBaseURL(node))
	logger.Debugf("[Node: %s] Updating inbound via API: %s", node.Name, tag)

	req, err := http.NewRequest("POST", url, bytes.NewBuffer(requestJSON))
	if err != nil {
		return err
	}

	req.Header.Set("Content-Type", "application/json")
	if err := s.setNodeAuthHeader(node, req); err != nil {
		return err
	}

	resp, err := client.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()

	// The node answers 200 even when it could not reconcile its udphop NAT chain
	// (e.g. missing CAP_NET_ADMIN) — it reports that in udphopNatErrors, so the
	// body has to be read on success too, not only on errors.
	body, readErr := io.ReadAll(io.LimitReader(resp.Body, 64<<10))
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("node returned status %d: %s", resp.StatusCode, string(body))
	}
	if readErr != nil {
		// A truncated body would silently drop udphopNatErrors: say so instead.
		logger.Warningf("[Node: %s] update-inbound %s: read response body: %v (udphop NAT status unknown)",
			node.Name, tag, readErr)
	}
	logUDPHopNatErrors(node, "update-inbound "+tag, parseUDPHopNatErrors(body))

	logger.Infof("[Node: %s] Inbound %s updated successfully via API (instant)", node.Name, tag)
	return nil
}

// RemoveInboundFromNode removes an inbound configuration on a node via Xray API (instant, no restart).
// udphopNat != nil adds the desired NAT rule list (post-removal state) to the envelope.
func (s *NodeService) RemoveInboundFromNode(node *model.Node, tag string, udphopNat []finalmask.UDPHopNatIntent) error {
	client, err := s.createHTTPClient(node, 10*time.Second)
	if err != nil {
		return fmt.Errorf("failed to create HTTP client: %w", err)
	}

	requestBody := map[string]interface{}{
		"tag": tag,
	}
	if udphopNat != nil {
		requestBody["udphopNat"] = udphopNat
	}

	requestJSON, err := json.Marshal(requestBody)
	if err != nil {
		return fmt.Errorf("failed to marshal request: %w", err)
	}

	url := fmt.Sprintf("%s/api/v1/remove-inbound", nodeRequestBaseURL(node))
	logger.Debugf("[Node: %s] Removing inbound via API: %s", node.Name, tag)

	req, err := http.NewRequest("POST", url, bytes.NewBuffer(requestJSON))
	if err != nil {
		return err
	}

	req.Header.Set("Content-Type", "application/json")
	if err := s.setNodeAuthHeader(node, req); err != nil {
		return err
	}

	resp, err := client.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()

	// See UpdateInboundOnNode: udphopNatErrors rides a 200 response.
	body, readErr := io.ReadAll(io.LimitReader(resp.Body, 64<<10))
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("node returned status %d: %s", resp.StatusCode, string(body))
	}
	if readErr != nil {
		logger.Warningf("[Node: %s] remove-inbound %s: read response body: %v (udphop NAT status unknown)",
			node.Name, tag, readErr)
	}
	logUDPHopNatErrors(node, "remove-inbound "+tag, parseUDPHopNatErrors(body))

	logger.Infof("[Node: %s] Inbound %s removed successfully via API (instant)", node.Name, tag)
	return nil
}

// udphopNatErrorsPayload is the node-side envelope field that reports NAT
// reconcile failures; it rides 200 responses of both apply-config and the
// instant inbound endpoints (a failed reconcile is never fatal for xray).
type udphopNatErrorsPayload struct {
	UdphopNatErrors []string `json:"udphopNatErrors,omitempty"`
}

// parseUDPHopNatErrors extracts the node-reported udphop NAT reconcile errors
// from a node response body. Unparseable bodies yield nil (nothing to report).
func parseUDPHopNatErrors(body []byte) []string {
	if len(body) == 0 {
		return nil
	}
	var p udphopNatErrorsPayload
	if err := json.Unmarshal(body, &p); err != nil {
		return nil
	}
	return p.UdphopNatErrors
}

// logUDPHopNatErrors logs a node-side udphop NAT reconcile failure: the inbound
// or config change itself succeeded, only the host REDIRECT chain is stale.
func logUDPHopNatErrors(node *model.Node, action string, errs []string) {
	if node == nil || len(errs) == 0 {
		return
	}
	logger.Warningf("[Node: %s] %s ok, but udphop NAT reconcile reported: %s",
		node.Name, action, strings.Join(errs, "; "))
}

// getPanelURL constructs the panel URL from settings.
// nodeAddress is optional and can be used to infer panel's external address.
func (s *NodeService) getPanelURL(nodeAddress ...string) string {
	settingService := SettingService{}

	// Get panel settings
	webListen, _ := settingService.GetListen()
	webPort, _ := settingService.GetPort()
	webDomain, _ := settingService.GetWebDomain()
	webCertFile, _ := settingService.GetCertFile()
	webKeyFile, _ := settingService.GetKeyFile()
	webBasePath, _ := settingService.GetBasePath()

	// Determine protocol
	protocol := "http"
	if webCertFile != "" || webKeyFile != "" {
		protocol = "https"
	}

	// Determine host
	host := webDomain
	if host == "" {
		host = webListen
		// If webListen is empty, 0.0.0.0, or ::, try to infer from node address
		if host == "" || host == "0.0.0.0" || host == "::" || host == "::0" {
			// Try to extract IP from node address if provided
			if len(nodeAddress) > 0 && nodeAddress[0] != "" {
				// Extract host from node address (e.g., "http://192.168.0.7:8080" -> "192.168.0.7")
				nodeAddr := nodeAddress[0]
				if strings.HasPrefix(nodeAddr, "http://") {
					nodeAddr = strings.TrimPrefix(nodeAddr, "http://")
				} else if strings.HasPrefix(nodeAddr, "https://") {
					nodeAddr = strings.TrimPrefix(nodeAddr, "https://")
				}
				// Remove port if present
				if idx := strings.LastIndex(nodeAddr, ":"); idx > 0 {
					nodeAddr = nodeAddr[:idx]
				}
				// Use node's IP as panel IP (assuming they're on the same network)
				if nodeAddr != "" && nodeAddr != "127.0.0.1" && nodeAddr != "localhost" {
					host = nodeAddr
				}
			}
			// Final fallback to localhost
			if host == "" || host == "0.0.0.0" || host == "::" || host == "::0" {
				host = "127.0.0.1"
			}
		}
	}

	// Construct URL
	url := fmt.Sprintf("%s://%s", protocol, host)
	if webPort > 0 && webPort != 80 && webPort != 443 {
		url += fmt.Sprintf(":%d", webPort)
	}

	// Add base path (remove trailing slash if present, we'll add it in node)
	basePath := webBasePath
	if basePath != "" && basePath != "/" {
		if !strings.HasSuffix(basePath, "/") {
			basePath += "/"
		}
		url += basePath
	} else {
		url += "/"
	}

	return url
}

// ReloadNode reloads XRAY on a specific node.
func (s *NodeService) ReloadNode(node *model.Node) error {
	client, err := s.createHTTPClient(node, 30*time.Second)
	if err != nil {
		return fmt.Errorf("failed to create HTTP client: %w", err)
	}

	url := fmt.Sprintf("%s/api/v1/reload", nodeRequestBaseURL(node))
	req, err := http.NewRequest("POST", url, nil)
	if err != nil {
		return err
	}

	if err := s.setNodeAuthHeader(node, req); err != nil {
		return err
	}

	resp, err := client.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()

	if resp.StatusCode == http.StatusUnauthorized {
		// Check if node is reachable via health endpoint
		healthURL := fmt.Sprintf("%s/health", nodeRequestBaseURL(node))
		healthResp, healthErr := client.Get(healthURL)
		if healthErr == nil {
			healthResp.Body.Close()
			if healthResp.StatusCode == http.StatusOK {
				return &ErrNodeNeedsReregistration{NodeName: node.Name}
			}
		}
		return fmt.Errorf("invalid API key")
	}

	if resp.StatusCode != http.StatusOK {
		body, _ := io.ReadAll(resp.Body)
		return fmt.Errorf("node returned status %d: %s", resp.StatusCode, string(body))
	}

	return nil
}

// ForceReloadNode forcefully reloads XRAY on a specific node (even if hung).
func (s *NodeService) ForceReloadNode(node *model.Node) error {
	client, err := s.createHTTPClient(node, 30*time.Second)
	if err != nil {
		return fmt.Errorf("failed to create HTTP client: %w", err)
	}

	url := fmt.Sprintf("%s/api/v1/force-reload", nodeRequestBaseURL(node))
	req, err := http.NewRequest("POST", url, nil)
	if err != nil {
		return err
	}

	if err := s.setNodeAuthHeader(node, req); err != nil {
		return err
	}

	resp, err := client.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()

	if resp.StatusCode == http.StatusUnauthorized {
		// Check if node is reachable via health endpoint
		healthURL := fmt.Sprintf("%s/health", nodeRequestBaseURL(node))
		healthResp, healthErr := client.Get(healthURL)
		if healthErr == nil {
			healthResp.Body.Close()
			if healthResp.StatusCode == http.StatusOK {
				return &ErrNodeNeedsReregistration{NodeName: node.Name}
			}
		}
		return fmt.Errorf("invalid API key")
	}

	if resp.StatusCode != http.StatusOK {
		body, _ := io.ReadAll(resp.Body)
		return fmt.Errorf("node returned status %d: %s", resp.StatusCode, string(body))
	}

	return nil
}

// ReloadAllNodes reloads XRAY on all nodes.
func (s *NodeService) ReloadAllNodes() error {
	nodes, err := s.GetAllNodes()
	if err != nil {
		return fmt.Errorf("failed to get nodes: %w", err)
	}

	type reloadResult struct {
		node *model.Node
		err  error
	}

	enabled := make([]*model.Node, 0, len(nodes))
	for _, node := range nodes {
		if node.Enable {
			enabled = append(enabled, node)
		}
	}
	results := make(chan reloadResult, len(enabled))
	for _, node := range enabled {
		go func(n *model.Node) {
			err := s.ForceReloadNode(n) // Use force reload to handle hung nodes
			results <- reloadResult{node: n, err: err}
		}(node)
	}

	var errors []string
	for i := 0; i < len(enabled); i++ {
		result := <-results
		if result.err != nil {
			errors = append(errors, fmt.Sprintf("node %d (%s): %v", result.node.Id, result.node.Name, result.err))
		}
	}

	if len(errors) > 0 {
		return fmt.Errorf("failed to reload some nodes: %s", strings.Join(errors, "; "))
	}

	return nil
}

// GetNodeStatus retrieves the status of a node.
func (s *NodeService) GetNodeStatus(node *model.Node) (map[string]interface{}, error) {
	client, err := s.createHTTPClient(node, 5*time.Second)
	if err != nil {
		return nil, fmt.Errorf("failed to create HTTP client: %w", err)
	}

	url := fmt.Sprintf("%s/api/v1/status", nodeRequestBaseURL(node))
	req, err := http.NewRequest("GET", url, nil)
	if err != nil {
		return nil, err
	}

	if err := s.setNodeAuthHeader(node, req); err != nil {
		return nil, err
	}

	resp, err := client.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()

	// Check if node is reachable but API key is invalid (401 Unauthorized)
	// This typically means node was recreated and needs re-registration
	if resp.StatusCode == http.StatusUnauthorized {
		// Verify node is reachable via health endpoint (doesn't require API key)
		healthURL := fmt.Sprintf("%s/health", nodeRequestBaseURL(node))
		healthResp, healthErr := client.Get(healthURL)
		if healthErr == nil {
			healthResp.Body.Close()
			if healthResp.StatusCode == http.StatusOK {
				// Node is reachable but API key is invalid - needs re-registration
				return nil, &ErrNodeNeedsReregistration{NodeName: node.Name}
			}
		}
		return nil, fmt.Errorf("invalid API key")
	}

	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("node returned status %d", resp.StatusCode)
	}

	var status map[string]interface{}
	if err := json.NewDecoder(resp.Body).Decode(&status); err != nil {
		return nil, err
	}

	return status, nil
}

// GetNodeXrayVersion retrieves the Xray version from a node.
// Returns empty string if version cannot be retrieved.
func (s *NodeService) GetNodeXrayVersion(node *model.Node) string {
	status, err := s.GetNodeStatus(node)
	if err != nil {
		return ""
	}

	if version, ok := status["version"].(string); ok && version != "" {
		// Return "Unknown" as empty string to match frontend display logic
		if version == "Unknown" {
			return ""
		}
		return version
	}

	return ""
}

// GetNodeLogs retrieves XRAY access logs from a node.
// Returns raw log lines as strings.
func (s *NodeService) GetNodeLogs(node *model.Node, count int, filter string) ([]string, error) {
	client, err := s.createHTTPClient(node, 10*time.Second)
	if err != nil {
		return nil, fmt.Errorf("failed to create HTTP client: %w", err)
	}

	url := fmt.Sprintf("%s/api/v1/logs?count=%d", nodeRequestBaseURL(node), count)
	if filter != "" {
		url += "&filter=" + filter
	}

	req, err := http.NewRequest("GET", url, nil)
	if err != nil {
		return nil, fmt.Errorf("failed to create request: %w", err)
	}

	if err := s.setNodeAuthHeader(node, req); err != nil {
		return nil, err
	}

	resp, err := client.Do(req)
	if err != nil {
		return nil, fmt.Errorf("failed to request node logs: %w", err)
	}
	defer resp.Body.Close()

	if resp.StatusCode == http.StatusUnauthorized {
		// Check if node is reachable via health endpoint
		healthURL := fmt.Sprintf("%s/health", nodeRequestBaseURL(node))
		healthResp, healthErr := client.Get(healthURL)
		if healthErr == nil {
			healthResp.Body.Close()
			if healthResp.StatusCode == http.StatusOK {
				return nil, &ErrNodeNeedsReregistration{NodeName: node.Name}
			}
		}
		return nil, fmt.Errorf("invalid API key")
	}

	if resp.StatusCode != http.StatusOK {
		body, _ := io.ReadAll(resp.Body)
		return nil, fmt.Errorf("node returned status code %d: %s", resp.StatusCode, string(body))
	}

	var response struct {
		Logs []string `json:"logs"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&response); err != nil {
		return nil, fmt.Errorf("failed to decode response: %w", err)
	}

	return response.Logs, nil
}

// InstallXrayVersion installs a specific Xray version on a node.
func (s *NodeService) InstallXrayVersion(node *model.Node, version string) error {
	client, err := s.createHTTPClient(node, 300*time.Second) // 5 minutes timeout for download
	if err != nil {
		return fmt.Errorf("failed to create HTTP client: %w", err)
	}

	// Remove 'v' prefix if present
	if strings.HasPrefix(version, "v") {
		version = version[1:]
	}

	url := fmt.Sprintf("%s/api/v1/install-xray/%s", nodeRequestBaseURL(node), version)
	req, err := http.NewRequest("POST", url, nil)
	if err != nil {
		return fmt.Errorf("failed to create request: %w", err)
	}

	if err := s.setNodeAuthHeader(node, req); err != nil {
		return err
	}

	resp, err := client.Do(req)
	if err != nil {
		return fmt.Errorf("failed to send request: %w", err)
	}
	defer resp.Body.Close()

	if resp.StatusCode == http.StatusUnauthorized {
		// Check if node is reachable via health endpoint
		healthURL := fmt.Sprintf("%s/health", nodeRequestBaseURL(node))
		healthResp, healthErr := client.Get(healthURL)
		if healthErr == nil {
			healthResp.Body.Close()
			if healthResp.StatusCode == http.StatusOK {
				return &ErrNodeNeedsReregistration{NodeName: node.Name}
			}
		}
		return fmt.Errorf("invalid API key")
	}

	if resp.StatusCode != http.StatusOK {
		body, _ := io.ReadAll(resp.Body)
		return fmt.Errorf("node returned status %d: %s", resp.StatusCode, string(body))
	}

	_ = s.SetNodeXrayPinnedVersion(node.Id, version)
	return nil
}

// InstallTelemtVersion installs a specific Telemt version on a node.
func (s *NodeService) InstallTelemtVersion(node *model.Node, version string) error {
	client, err := s.createHTTPClient(node, 300*time.Second)
	if err != nil {
		return fmt.Errorf("failed to create HTTP client: %w", err)
	}

	if strings.HasPrefix(version, "v") {
		version = version[1:]
	}

	url := fmt.Sprintf("%s/api/v1/install-telemt/%s", nodeRequestBaseURL(node), version)
	req, err := http.NewRequest("POST", url, nil)
	if err != nil {
		return fmt.Errorf("failed to create request: %w", err)
	}

	if err := s.setNodeAuthHeader(node, req); err != nil {
		return err
	}

	resp, err := client.Do(req)
	if err != nil {
		return fmt.Errorf("failed to send request: %w", err)
	}
	defer resp.Body.Close()

	if resp.StatusCode == http.StatusUnauthorized {
		healthURL := fmt.Sprintf("%s/health", nodeRequestBaseURL(node))
		healthResp, healthErr := client.Get(healthURL)
		if healthErr == nil {
			healthResp.Body.Close()
			if healthResp.StatusCode == http.StatusOK {
				return &ErrNodeNeedsReregistration{NodeName: node.Name}
			}
		}
		return fmt.Errorf("invalid API key")
	}

	if resp.StatusCode != http.StatusOK {
		body, _ := io.ReadAll(resp.Body)
		return fmt.Errorf("node returned status code %d: %s", resp.StatusCode, string(body))
	}

	_ = s.SetNodeTelemtPinnedVersion(node.Id, version)
	_ = s.RefreshNodeTelemtStateFromWorker(node)
	_ = s.RefreshNodeAmneziaWgStateFromWorker(node)
	return nil
}

func (s *NodeService) UploadGeofileToNode(node *model.Node, fileName string, fileData []byte) error {
	client, err := s.createHTTPClient(node, 60*time.Second)
	if err != nil {
		return fmt.Errorf("failed to create HTTP client: %w", err)
	}
	var body bytes.Buffer
	writer := multipart.NewWriter(&body)
	part, err := writer.CreateFormFile("file", fileName)
	if err != nil {
		return fmt.Errorf("create multipart file: %w", err)
	}
	if _, err := part.Write(fileData); err != nil {
		return fmt.Errorf("write multipart file: %w", err)
	}
	if err := writer.Close(); err != nil {
		return fmt.Errorf("close multipart writer: %w", err)
	}

	u := fmt.Sprintf("%s/api/v1/geofile/upload/%s", nodeRequestBaseURL(node), url.PathEscape(fileName))
	req, err := http.NewRequest(http.MethodPost, u, &body)
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", writer.FormDataContentType())
	if err := s.setNodeAuthHeader(node, req); err != nil {
		return err
	}

	resp, err := client.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		b, _ := io.ReadAll(resp.Body)
		return fmt.Errorf("node returned %d: %s", resp.StatusCode, string(b))
	}
	return nil
}

func (s *NodeService) RollbackGeofileOnNode(node *model.Node, fileName string) error {
	client, err := s.createHTTPClient(node, 60*time.Second)
	if err != nil {
		return fmt.Errorf("failed to create HTTP client: %w", err)
	}
	u := fmt.Sprintf("%s/api/v1/geofile/rollback/%s", nodeRequestBaseURL(node), url.PathEscape(fileName))
	req, err := http.NewRequest(http.MethodPost, u, nil)
	if err != nil {
		return err
	}
	if err := s.setNodeAuthHeader(node, req); err != nil {
		return err
	}
	resp, err := client.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		b, _ := io.ReadAll(resp.Body)
		return fmt.Errorf("node returned %d: %s", resp.StatusCode, string(b))
	}
	return nil
}

// nodeLog returns a journal logger bound to one node, so the event shows up in Nodes -> node -> Logs.
func nodeLog(node *model.Node, component string) *logger.Scoped {
	return logger.WithComponent(component).ForEntity("node", strconv.Itoa(node.Id))
}

// logNodeAction journals a panel-initiated action on a node and its outcome. Use as
// `defer logNodeAction(node, "xray", "restart", time.Now())(&err)` in a function with a named error result.
func logNodeAction(node *model.Node, component, action string, started time.Time) func(*error) {
	return func(errp *error) {
		if node == nil {
			return
		}
		l := nodeLog(node, component)
		ms := time.Since(started).Milliseconds()
		if errp != nil && *errp != nil {
			l.Errorf("[Node: %s] panel: %s failed after %d ms: %v", node.Name, action, ms, *errp)
			return
		}
		l.Infof("[Node: %s] panel: %s ok (%d ms)", node.Name, action, ms)
	}
}
