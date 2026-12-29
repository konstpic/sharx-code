package service

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/konstpic/sharx-code/v2/database"
	"github.com/konstpic/sharx-code/v2/database/model"
	"gorm.io/gorm"
)

type assistantMSSCandidate struct {
	NodeID, InboundID, ClientID   int
	Before, After                 int
	streamRevision, routeRevision string
}

type mssSource struct {
	WorkerID                                        int
	WorkerName                                      string
	ID                                              int
	Tag, Listen, Settings, Sniffing, StreamSettings string
	Port                                            int
	Address, AuthMode                               string
	AddressIPv6                                     string `gorm:"column:address_ipv6"`
	IPVersion                                       string `gorm:"column:ip_version"`
	UseTLS                                          bool
}

func (s mssSource) worker() *model.Node {
	return &model.Node{Id: s.WorkerID, Name: s.WorkerName, Address: s.Address, AddressIPv6: s.AddressIPv6, IPVersion: s.IPVersion, AuthMode: s.AuthMode, UseTLS: s.UseTLS, Enable: true}
}

func (s mssSource) revision(nodeID int) string {
	if s.WorkerID != nodeID || s.WorkerID <= 0 {
		return ""
	}
	fp := udpRegistrationFingerprint(nodeRequestBaseURL(s.worker()))
	if fp == "" {
		return ""
	}
	fields, _ := json.Marshal([]any{fp, s.ID, s.Tag, s.Listen, s.Settings, s.Sniffing, s.Port})
	return coreConfigContentHash(string(fields))
}

func loadMSSSource(db *gorm.DB, owner int, s AssistantStep, lock bool) (mssSource, error) {
	var row mssSource
	sql := `SELECT i.id,i.tag,i.listen,i.settings,i.sniffing,i.stream_settings,i.port,n.id AS worker_id,n.name AS worker_name,n.address,n.address_ipv6,n.ip_version,n.auth_mode,n.use_tls
	FROM inbounds i JOIN inbound_node_mappings m ON m.inbound_id=i.id JOIN nodes n ON n.id=m.node_id
	WHERE i.id=? AND i.user_id=? AND i.protocol='vless' AND i.enable AND n.id=? AND n.enable
	AND NOT EXISTS (SELECT 1 FROM inbound_node_mappings other WHERE other.inbound_id=i.id AND other.node_id<>n.id)`
	if lock {
		sql += " FOR UPDATE OF i,n"
	}
	e := db.Raw(sql, s.InboundID, owner, s.NodeID).Scan(&row).Error
	return row, e
}

// Find the exact JSON member or its insertion offset. Preserve formatting,
// unrelated settings, and the difference between absent and explicit zero for rollback.
func mssMember(src, key string) (start, end int, found, ok bool) {
	if !json.Valid([]byte(src)) {
		return
	}
	dec := json.NewDecoder(strings.NewReader(src))
	t, e := dec.Token()
	if e != nil || t != json.Delim('{') {
		return
	}
	for dec.More() {
		token, e := dec.Token()
		k, valid := token.(string)
		var v json.RawMessage
		if e != nil || !valid || dec.Decode(&v) != nil {
			return 0, 0, false, false
		}
		if !strings.EqualFold(k, key) {
			continue
		}
		if k != key || found {
			return 0, 0, false, false
		}
		found = true
		end = int(dec.InputOffset())
		start = end - len(v)
	}
	if !found {
		end = strings.LastIndexByte(src, '}')
		start = end
	}
	return start, end, found, true
}

func mssSetMember(src, key, value string) (string, bool) {
	a, b, found, ok := mssMember(src, key)
	if !ok {
		return "", false
	}
	if !found {
		prefix := ""
		if strings.TrimSpace(strings.TrimSuffix(strings.TrimSpace(src[:a]), "{")) != "" {
			prefix = ","
		}
		value = prefix + strconv.Quote(key) + ":" + value
	}
	return src[:a] + value + src[b:], true
}

func mssSettings(raw string) (int, string, bool) {
	var stream struct {
		Network   string
		Finalmask json.RawMessage
	}
	if json.Unmarshal([]byte(raw), &stream) != nil || (stream.Network != "tcp" && stream.Network != "raw") || len(stream.Finalmask) > 0 && string(stream.Finalmask) != "null" {
		return 0, "", false
	}
	a, b, has, ok := mssMember(raw, "sockopt")
	if !ok {
		return 0, "", false
	}
	opt := "{}"
	if has && raw[a:b] != "null" {
		opt = raw[a:b]
	}
	var options struct{ CustomSockopt []json.RawMessage }
	if json.Unmarshal([]byte(opt), &options) != nil || len(options.CustomSockopt) > 0 {
		return 0, "", false
	}
	a, b, has, ok = mssMember(opt, "tcpMaxSeg")
	if !ok {
		return 0, "", false
	}
	value := 0
	if has {
		n, e := strconv.Atoi(opt[a:b])
		if e != nil || n < 0 || n > 65535 {
			return 0, "", false
		}
		value = n
	}
	modified, ok := mssSetMember(opt, "tcpMaxSeg", strconv.Itoa(transferProbeMSS))
	if !ok {
		return 0, "", false
	}
	changed, ok := mssSetMember(raw, "sockopt", modified)
	return value, changed, ok
}

func (c assistantMSSCandidate) step() AssistantStep {
	return AssistantStep{NodeID: c.NodeID, ClientID: c.ClientID, InboundID: c.InboundID}
}

func discoverMSSSetting(ctx context.Context, owner int, s AssistantStep) (*assistantMSSCandidate, error) {
	if owner <= 0 || s.NodeID <= 0 || s.InboundID <= 0 || s.ClientID <= 0 {
		return nil, nil
	}
	on, e := (&SettingService{}).GetMultiNodeMode()
	if !on || e != nil {
		return nil, e
	}
	db := database.GetDB().WithContext(ctx)
	source, e := loadMSSSource(db, owner, s, false)
	if e != nil || source.ID == 0 {
		return nil, e
	}
	before, _, ok := mssSettings(source.StreamSettings)
	revision := source.revision(s.NodeID)
	if !ok || revision == "" || before > 0 && before <= transferProbeMSS {
		return nil, nil
	}
	_, _, ok, e = idleAssignedClient(db, owner, s)
	if e != nil || !ok {
		return nil, e
	}
	return &assistantMSSCandidate{NodeID: s.NodeID, InboundID: s.InboundID, ClientID: s.ClientID, Before: before, After: transferProbeMSS, streamRevision: coreConfigContentHash(source.StreamSettings), routeRevision: revision}, nil
}

var errMSSChanged = errors.New("mss_setting_changed: inbound, worker or assignment changed")

func verifyMSSRuntime(ctx context.Context, node *model.Node, tag string, expected int) error {
	raw, e := readDiagnosticWorkerResource(ctx, node, workerDiagnosticListener, tag)
	var reply struct {
		ConfigStatus, Transport string
		ConfiguredTCPMaxSeg     *int `json:"configuredTcpMaxSeg"`
	}
	if e != nil || json.Unmarshal(raw, &reply) != nil || reply.ConfigStatus != "present" || reply.Transport != "tcp" {
		return errors.New("mss_listener_unavailable")
	}
	if reply.ConfiguredTCPMaxSeg == nil {
		return errors.New("mss_worker_update_required")
	}
	if *reply.ConfiguredTCPMaxSeg != expected {
		return errors.New("mss_runtime_mismatch")
	}
	return nil
}

func swapMSSSetting(ctx context.Context, owner int, c assistantMSSCandidate, from, to string) error {
	return database.GetDB().WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		// Native placement changes insert/delete rows in this table. Only hold
		// the lock around the compare-and-swap, never for a network recheck.
		if e := tx.Exec("LOCK TABLE inbound_node_mappings IN SHARE MODE").Error; e != nil {
			return e
		}
		source, e := loadMSSSource(tx, owner, c.step(), true)
		if e != nil {
			return e
		}
		if source.ID != c.InboundID || source.revision(c.NodeID) != c.routeRevision || source.StreamSettings != from {
			return errMSSChanged
		}
		q := tx.Model(&model.Inbound{}).Where("id=? AND user_id=? AND stream_settings=?", c.InboundID, owner, from).UpdateColumn("stream_settings", to)
		if q.Error != nil {
			return q.Error
		}
		if q.RowsAffected != 1 {
			return errMSSChanged
		}
		return nil
	})
}

// Send the native hot inbound operation for one exact public-facing listener.
// The candidate is pulled from the normal worker build with its current clients.
func pushMSSSetting(ctx context.Context, owner int, c assistantMSSCandidate, stream string, expected int) error {
	on, e := (&SettingService{}).GetMultiNodeMode()
	if e != nil || !on {
		return errAssistantNodeMode
	}
	db := database.GetDB().WithContext(ctx)
	source, e := loadMSSSource(db, owner, c.step(), false)
	if e != nil {
		return e
	}
	if source.ID != c.InboundID || source.revision(c.NodeID) != c.routeRevision || source.StreamSettings != stream {
		return errMSSChanged
	}
	worker := source.worker()
	xs := NewXrayService()
	full, _, e := xs.BuildWorkerXrayConfigForNodeWithMeta(worker)
	if e != nil {
		return errors.New("mss_native_build_failed")
	}
	var cfg struct{ Inbounds []json.RawMessage }
	if json.Unmarshal(full, &cfg) != nil {
		return errors.New("mss_native_build_failed")
	}
	var inbound json.RawMessage
	for _, raw := range cfg.Inbounds {
		var v struct {
			Tag, Protocol  string
			Port           int
			StreamSettings json.RawMessage
		}
		if json.Unmarshal(raw, &v) != nil || v.Tag != source.Tag {
			continue
		}
		value, _, ok := mssSettings(string(v.StreamSettings))
		if inbound != nil || v.Protocol != "vless" || v.Port != source.Port || !ok || value != expected {
			return errMSSChanged
		}
		inbound = raw
	}
	if inbound == nil {
		return errMSSChanged
	}
	body, e := json.Marshal(struct {
		Inbound json.RawMessage `json:"inboundConfig"`
	}{inbound})
	if e != nil {
		return errors.New("mss_native_build_failed")
	}
	resp, e := assistantWorkerConfigRequest(ctx, worker, body, true)
	if e != nil || !json.Valid(bytes.TrimSpace(resp)) {
		return errors.New("mss_native_apply_failed")
	}
	return verifyMSSRuntime(ctx, worker, source.Tag, expected)
}

func applyMSSSetting(ctx context.Context, owner int, candidate *assistantMSSCandidate, verify func(context.Context) error) error {
	if candidate == nil || verify == nil {
		return errors.New("mss_verification_required")
	}
	c := *candidate
	return withNodeNatPushLock(c.NodeID, func() error {
		current, e := discoverMSSSetting(ctx, owner, c.step())
		if e != nil {
			return e
		}
		if current == nil || *current != c {
			return errMSSChanged
		}
		source, e := loadMSSSource(database.GetDB().WithContext(ctx), owner, c.step(), false)
		if e != nil {
			return e
		}
		original := source.StreamSettings
		before, changed, ok := mssSettings(original)
		if !ok || before != c.Before || c.After != transferProbeMSS || source.revision(c.NodeID) != c.routeRevision || coreConfigContentHash(original) != c.streamRevision {
			return errMSSChanged
		}
		worker := source.worker()
		if e := verifyMSSRuntime(ctx, worker, source.Tag, c.Before); e != nil {
			return e
		}
		if e = swapMSSSetting(ctx, owner, c, original, changed); e != nil {
			return e
		}
		e = pushMSSSetting(ctx, owner, c, changed, c.After)
		if e == nil && verify(ctx) != nil {
			e = errors.New("mss_repeat_failed")
		}
		if e == nil {
			live, dbErr := loadMSSSource(database.GetDB().WithContext(ctx), owner, c.step(), false)
			on, modeErr := (&SettingService{}).GetMultiNodeMode()
			if dbErr != nil || modeErr != nil || !on || live.revision(c.NodeID) != c.routeRevision || live.StreamSettings != changed {
				e = errMSSChanged
			} else {
				e = verifyMSSRuntime(ctx, worker, source.Tag, c.After)
			}
		}
		if e == nil {
			return nil
		}
		restore, done := context.WithTimeout(context.WithoutCancel(ctx), 40*time.Second)
		defer done()
		if err := swapMSSSetting(restore, owner, c, changed, original); err != nil {
			return fmt.Errorf("%w; mss_rollback_conflict", e)
		}
		if err := pushMSSSetting(restore, owner, c, original, c.Before); err != nil {
			return fmt.Errorf("%w; mss_rollback_unverified", e)
		}
		return fmt.Errorf("%w; mss_rolled_back", e)
	})
}
