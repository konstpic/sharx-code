package service

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/konstpic/sharx-code/v2/database"
	"github.com/konstpic/sharx-code/v2/database/model"
	"gorm.io/gorm"
)

const repairedIdleSeconds = 60

type assistantIdlePolicyCandidate struct {
	ProfileID, NodeID, InboundID, ClientID int
	Before, After                          int
	profileRevision, workerRevision        string
}

type idlePolicySource struct {
	ProfileID                     int
	ConfigJSON, Address, AuthMode string
	AddressIPv6                   string `gorm:"column:address_ipv6"`
	IPVersion                     string `gorm:"column:ip_version"`
	UseTLS                        bool
}

func (s idlePolicySource) worker(id int) *model.Node {
	return &model.Node{Id: id, Address: s.Address, AddressIPv6: s.AddressIPv6, IPVersion: s.IPVersion, UseTLS: s.UseTLS, AuthMode: s.AuthMode, Enable: true}
}

// Exclude a default or shared profile (including assignments to disabled nodes).
// A shared worker across administrators must not be changed by this operation.
func loadIdleSource(db *gorm.DB, owner, node int, lock bool) (idlePolicySource, error) {
	var row idlePolicySource
	query := `SELECT p.id AS profile_id,p.config_json,n.address,n.address_ipv6,n.ip_version,n.auth_mode,n.use_tls
	FROM xray_core_config_profiles p
	JOIN profile_node_mappings m ON m.profile_id=p.id
	JOIN nodes n ON n.id=m.node_id
	WHERE n.id=? AND n.enable AND p.user_id=? AND NOT p.is_default
	AND NOT EXISTS (SELECT 1 FROM profile_node_mappings a WHERE a.profile_id=p.id AND a.node_id<>n.id)
	AND NOT EXISTS (SELECT 1 FROM profile_node_mappings b WHERE b.node_id=n.id AND b.profile_id<>p.id)
	AND NOT EXISTS (SELECT 1 FROM inbound_node_mappings im JOIN inbounds i ON i.id=im.inbound_id WHERE im.node_id=n.id AND i.enable AND i.user_id<>p.user_id)`
	if lock {
		query += " FOR UPDATE OF p,n"
	}
	q := db.Raw(query, node, owner).Scan(&row)
	return row, q.Error
}

// Locate only the exact policy.levels.0.connIdle number. Decoder offsets preserve
// every other byte, including unknown fields, operator formatting and large integers.
func idleValue(raw []byte, keys []string) (start, end, value int, ok bool) {
	if len(keys) == 0 {
		v, e := strconv.Atoi(string(raw))
		return 0, len(raw), v, e == nil
	}
	dec := json.NewDecoder(bytes.NewReader(raw))
	root, e := dec.Token()
	if e != nil || root != json.Delim('{') {
		return
	}
	found := false
	for dec.More() {
		k, e := dec.Token()
		if e != nil {
			return 0, 0, 0, false
		}
		var child json.RawMessage
		if dec.Decode(&child) != nil {
			return 0, 0, 0, false
		}
		key, valid := k.(string)
		if !valid || !strings.EqualFold(key, keys[0]) {
			continue
		}
		if key != keys[0] || found {
			return 0, 0, 0, false
		}
		found = true
		x, y, v, valid := idleValue(child, keys[1:])
		if !valid {
			return 0, 0, 0, false
		}
		off := int(dec.InputOffset()) - len(child)
		start, end, value, ok = off+x, off+y, v, true
	}
	return
}

var idlePath = []string{"policy", "levels", "0", "connIdle"}

func idleSeconds(raw string) (int, bool) {
	if !json.Valid([]byte(raw)) {
		return 0, false
	}
	_, _, n, ok := idleValue([]byte(raw), idlePath)
	return n, ok
}

func replaceIdle(raw string, before, after int) (string, error) {
	if json.Valid([]byte(raw)) {
		start, end, n, ok := idleValue([]byte(raw), idlePath)
		if ok && n == before {
			return raw[:start] + strconv.Itoa(after) + raw[end:], nil
		}
	}
	return "", errors.New("idle policy revision changed")
}

func idleClientLevelZero(settings json.RawMessage, cl model.ClientEntity, protocol model.Protocol) bool {
	var config struct {
		Clients []struct {
			Email, ID, Password string
			Level               json.RawMessage
		}
	}
	if json.Unmarshal(settings, &config) != nil {
		return false
	}
	matches := 0
	for _, account := range config.Clients {
		if account.Email != cl.Name {
			continue
		}
		if protocol == model.VLESS && account.ID != cl.UUID || protocol == model.Shadowsocks && account.Password != cl.Password {
			return false
		}
		if len(account.Level) > 0 && string(account.Level) != "0" {
			return false
		}
		matches++
	}
	return matches == 1
}

func idleAssignedClient(db *gorm.DB, owner int, s AssistantStep) (model.Inbound, model.ClientEntity, bool, error) {
	var ib model.Inbound
	var cl model.ClientEntity
	q := db.Table("inbounds i").Joins("JOIN inbound_node_mappings m ON m.inbound_id=i.id").Where("i.id=? AND i.user_id=? AND m.node_id=? AND i.enable AND i.protocol IN ?", s.InboundID, owner, s.NodeID, []model.Protocol{model.VLESS, model.Shadowsocks}).Select("i.*").Limit(1).Scan(&ib)
	if q.Error != nil || q.RowsAffected != 1 {
		return ib, cl, false, q.Error
	}
	q = db.Table("client_entities c").Joins("JOIN client_inbound_mappings m ON m.client_id=c.id").Where("c.id=? AND c.user_id=? AND c.enable AND m.inbound_id=?", s.ClientID, owner, s.InboundID).Select("c.*").Limit(1).Scan(&cl)
	if q.Error != nil || q.RowsAffected != 1 {
		return ib, cl, false, q.Error
	}
	if !assistantProbeAccessCurrent(&ib, &cl, time.Now()) {
		return ib, cl, false, nil
	}
	if _, e := assistantProbeOutbound(&ib, &cl, ""); e != nil {
		return ib, cl, false, nil
	}
	if ib.Protocol == model.Shadowsocks && !shadowsocks2022KeyValid(assistantSS, cl.Password) {
		return ib, cl, false, nil
	}
	// The native builder may normalize old Shadowsocks records. An in-memory
	// copy with no database ID makes this preview strictly read-only.
	copyClient := cl
	copyClient.Id = 0
	settings, e := (&InboundService{}).BuildSettingsFromClientEntities(&ib, []*model.ClientEntity{&copyClient})
	return ib, cl, e == nil && idleClientLevelZero(json.RawMessage(settings), cl, ib.Protocol), nil
}

func discoverIdlePolicy(ctx context.Context, owner int, s AssistantStep) (*assistantIdlePolicyCandidate, error) {
	if owner <= 0 || s.NodeID <= 0 || s.InboundID <= 0 || s.ClientID <= 0 {
		return nil, nil
	}
	on, e := (&SettingService{}).GetMultiNodeMode()
	if !on || e != nil {
		return nil, e
	}
	db := database.GetDB().WithContext(ctx)
	source, e := loadIdleSource(db, owner, s.NodeID, false)
	if e != nil || source.ProfileID <= 0 {
		return nil, e
	}
	seconds, ok := idleSeconds(source.ConfigJSON)
	if !ok || seconds < 1 || seconds > 3 {
		return nil, nil
	}
	_, _, ok, e = idleAssignedClient(db, owner, s)
	if e != nil || !ok {
		return nil, e
	}
	workerKey := udpRegistrationFingerprint(nodeRequestBaseURL(source.worker(s.NodeID)))
	if workerKey == "" {
		return nil, nil
	}
	return &assistantIdlePolicyCandidate{ProfileID: source.ProfileID, NodeID: s.NodeID, InboundID: s.InboundID, ClientID: s.ClientID, Before: seconds, After: repairedIdleSeconds, profileRevision: coreConfigContentHash(source.ConfigJSON), workerRevision: workerKey}, nil
}

var errIdleChanged = errors.New("idle_policy_changed: profile, worker or access changed; request a fresh investigation")

func (c assistantIdlePolicyCandidate) step() AssistantStep {
	return AssistantStep{InboundID: c.InboundID, ClientID: c.ClientID, NodeID: c.NodeID}
}
func (c assistantIdlePolicyCandidate) matchesSource(s idlePolicySource) bool {
	return s.ProfileID == c.ProfileID && udpRegistrationFingerprint(nodeRequestBaseURL(s.worker(c.NodeID))) == c.workerRevision
}

// Apply an exact compare-and-swap while holding the same mapping table that
// the panel's assignment operation locks. Network work is outside this transaction.
func swapIdlePolicy(ctx context.Context, owner int, c assistantIdlePolicyCandidate, from, to string) error {
	return database.GetDB().WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		if err := tx.Exec("LOCK TABLE profile_node_mappings IN SHARE MODE").Error; err != nil {
			return err
		}
		s, e := loadIdleSource(tx, owner, c.NodeID, true)
		if e != nil {
			return e
		}
		if !c.matchesSource(s) || s.ConfigJSON != from {
			return errIdleChanged
		}
		q := tx.Model(&model.XrayCoreConfigProfile{}).Where("id=? AND user_id=? AND NOT is_default AND config_json=?", c.ProfileID, owner, from).Update("config_json", to)
		if q.Error != nil {
			return q.Error
		}
		if q.RowsAffected != 1 {
			return errIdleChanged
		}
		return nil
	})
}

func idleGeneratedAccount(raw []byte, ib model.Inbound, cl model.ClientEntity) bool {
	var config struct {
		Inbounds []struct {
			Tag            string
			Protocol       model.Protocol
			Settings       json.RawMessage
			StreamSettings struct {
				Network string `json:"network"`
			}
		}
	}
	if json.Unmarshal(raw, &config) != nil {
		return false
	}
	for _, v := range config.Inbounds {
		if v.Tag == ib.Tag && v.Protocol == ib.Protocol && (v.StreamSettings.Network == "tcp" || v.StreamSettings.Network == "raw") {
			return idleClientLevelZero(v.Settings, cl, ib.Protocol)
		}
	}
	return false
}

// The worker exposes just this scalar from its running Xray process. An older
// worker cannot attest the level-zero policy and must not be changed here.
func verifyIdleWorkerPolicy(ctx context.Context, worker *model.Node, seconds int) error {
	raw, e := idleWorkerRequest(ctx, worker, nil)
	var status struct {
		Running *bool `json:"running"`
		Seconds *int  `json:"xrayLevelZeroConnIdleSeconds"`
	}
	if e != nil || json.Unmarshal(raw, &status) != nil || status.Running == nil || !*status.Running {
		return errors.New("idle_policy_worker_not_running: could not confirm a running Xray process")
	}
	if status.Seconds == nil {
		return errors.New("idle_policy_worker_update_required: worker must report its running level-zero connIdle before this repair")
	}
	if *status.Seconds != seconds {
		return errors.New("idle_policy_runtime_mismatch: running Xray level-zero connIdle differs from the selected profile")
	}
	return nil
}

// Use only the registered worker's native status and apply routes. The POST
// contains the full Xray configuration and must never follow an HTTP redirect.
func idleWorkerRequest(ctx context.Context, node *model.Node, envelope []byte) ([]byte, error) {
	return assistantWorkerConfigRequest(ctx, node, envelope, false)
}

func assistantWorkerConfigRequest(ctx context.Context, node *model.Node, envelope []byte, updateInbound bool) ([]byte, error) {
	path := "/api/v1/status"
	if envelope != nil {
		path = "/api/v1/apply-config"
		if updateInbound {
			path = "/api/v1/update-inbound"
		}
	}
	return assistantWorkerControlRequest(ctx, node, envelope, path)
}

// All callers supply a fixed native endpoint. Operator input never supplies a URL.
func assistantWorkerControlRequest(ctx context.Context, node *model.Node, envelope []byte, path string) ([]byte, error) {
	base := nodeRequestBaseURL(node)
	if udpRegistrationFingerprint(base) == "" {
		return nil, errIdleChanged
	}
	s := NodeService{}
	client, e := s.createHTTPClient(node, 30*time.Second)
	if e != nil {
		return nil, errors.New("worker transport unavailable")
	}
	transport := client.Transport
	if transport == nil {
		transport = http.DefaultTransport
	}
	standard, ok := transport.(*http.Transport)
	if !ok {
		return nil, errors.New("worker transport unavailable")
	}
	direct := standard.Clone()
	direct.Proxy = nil
	direct.DisableKeepAlives = true
	defer direct.CloseIdleConnections()
	client.Transport = direct
	client.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	method := http.MethodPost
	if envelope == nil {
		method = http.MethodGet
		client.Timeout = 4 * time.Second
	}
	req, e := http.NewRequestWithContext(ctx, method, base+path, bytes.NewReader(envelope))
	if e != nil {
		return nil, errors.New("worker request unavailable")
	}
	jwt, e := diagnosticNodeJWT(ctx)
	if e != nil {
		return nil, errors.New("worker pairing unavailable")
	}
	req.Header.Set("Authorization", "Bearer "+jwt)
	if envelope != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	resp, e := client.Do(req)
	if e != nil {
		return nil, errors.New("worker request failed")
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, errors.New("worker acknowledgement unavailable")
	}
	const limit = 64 << 10
	raw, e := io.ReadAll(io.LimitReader(resp.Body, limit+1))
	if e != nil || len(raw) > limit {
		return nil, errors.New("worker response unavailable")
	}
	return raw, nil
}

// Build via the native worker builder and compare the profile and generated
// policy before sending Xray only. An ACK must attest both hashes and a running
// process; a fresh status read checks that the worker is still up afterwards.
func pushIdlePolicy(ctx context.Context, owner int, c assistantIdlePolicyCandidate, source string, expected int, checkAccess bool) error {
	on, modeErr := (&SettingService{}).GetMultiNodeMode()
	if !on || modeErr != nil {
		return errAssistantNodeMode
	}
	db := database.GetDB().WithContext(ctx)
	state, e := loadIdleSource(db, owner, c.NodeID, false)
	if e != nil {
		return e
	}
	if !c.matchesSource(state) || state.ConfigJSON != source {
		return errIdleChanged
	}
	worker := state.worker(c.NodeID)
	xs := NewXrayService()
	raw, h, e := xs.BuildWorkerXrayConfigForNodeWithMeta(worker)
	if e != nil || h != coreConfigContentHash(source) {
		return errors.New("idle_policy_build: worker configuration or assignment changed")
	}
	n, ok := idleSeconds(string(raw))
	if !ok || n != expected {
		return errors.New("idle_policy_build: generated worker policy differs")
	}
	if checkAccess {
		ib, client, ok, e := idleAssignedClient(db, owner, c.step())
		if e != nil {
			return e
		}
		if !ok || !idleGeneratedAccount(raw, ib, client) {
			return errors.New("idle_policy_build: assigned level-zero client not found in generated worker configuration")
		}
	}
	if e := ctx.Err(); e != nil {
		return e
	}
	meta := NewApplyWorkerConfigMeta(raw, h)
	if meta == nil {
		return errors.New("idle_policy_build: invalid worker configuration")
	}
	body, e := json.Marshal(struct {
		Config               json.RawMessage `json:"config"`
		CoreProfileHash      string          `json:"coreProfileHash"`
		ExpectedConfigSHA256 string          `json:"expectedConfigSha256"`
	}{raw, h, meta.ExpectedPayloadSha256})
	if e != nil {
		return errors.New("idle_policy_build: could not encode worker configuration")
	}
	response, e := idleWorkerRequest(ctx, worker, body)
	var ack struct {
		XrayRunning                   bool `json:"xrayRunning"`
		ConfigHashMatched             bool `json:"configSha256Match"`
		CoreProfileHash, ConfigSha256 string
	}
	if e != nil || json.Unmarshal(response, &ack) != nil || !ack.XrayRunning || !ack.ConfigHashMatched || ack.CoreProfileHash != h || ack.ConfigSha256 != meta.ExpectedPayloadSha256 {
		return errors.New("idle_policy_apply: running worker did not confirm the requested configuration")
	}
	return verifyIdleWorkerPolicy(ctx, worker, expected)
}

// verify must repeat the same authenticated client session test on this worker
// after the new policy is acknowledged. A callback error triggers rollback.
func applyIdlePolicy(ctx context.Context, owner int, candidate *assistantIdlePolicyCandidate, verify func(context.Context) error) error {
	if candidate == nil || verify == nil {
		return errors.New("idle_policy_verification_required")
	}
	c := *candidate
	return withNodeNatPushLock(c.NodeID, func() error {
		now, e := discoverIdlePolicy(ctx, owner, c.step())
		if e != nil {
			return e
		}
		if now == nil || *now != c {
			return errIdleChanged
		}
		s, e := loadIdleSource(database.GetDB().WithContext(ctx), owner, c.NodeID, false)
		if e != nil {
			return e
		}
		if !c.matchesSource(s) || coreConfigContentHash(s.ConfigJSON) != c.profileRevision {
			return errIdleChanged
		}
		original := s.ConfigJSON
		updated, e := replaceIdle(original, c.Before, c.After)
		if e != nil {
			return e
		}
		if e = verifyIdleWorkerPolicy(ctx, s.worker(c.NodeID), c.Before); e != nil {
			return e
		}
		if e = swapIdlePolicy(ctx, owner, c, original, updated); e != nil {
			return e
		}
		e = pushIdlePolicy(ctx, owner, c, updated, c.After, true)
		if e == nil {
			e = verify(ctx)
			if e != nil {
				e = errors.New("idle_policy_repeat_failed")
			}
		}
		if e == nil {
			s, readErr := loadIdleSource(database.GetDB().WithContext(ctx), owner, c.NodeID, false)
			on, modeErr := (&SettingService{}).GetMultiNodeMode()
			switch {
			case readErr != nil || modeErr != nil || !on || !c.matchesSource(s) || s.ConfigJSON != updated:
				e = errIdleChanged
			default:
				e = verifyIdleWorkerPolicy(ctx, s.worker(c.NodeID), c.After)
			}
			if e == nil {
				return nil
			}
		}
		// If the browser canceled the investigation, recover the original setting
		// under a bounded independent context. Never overwrite another editor.
		restore, cancel := context.WithTimeout(context.WithoutCancel(ctx), 40*time.Second)
		defer cancel()
		if err := swapIdlePolicy(restore, owner, c, updated, original); err != nil {
			return fmt.Errorf("%w; idle_policy_rollback_conflict: stored configuration could not be restored; inspect the current profile and worker", e)
		}
		if err := pushIdlePolicy(restore, owner, c, original, c.Before, false); err != nil {
			return fmt.Errorf("%w; idle_policy_rollback_unverified: original profile restored in the panel, worker confirmation unavailable", e)
		}
		return fmt.Errorf("%w; idle_policy_rolled_back: original profile restored and acknowledged by the running worker", e)
	})
}
