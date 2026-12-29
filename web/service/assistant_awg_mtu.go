package service

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/konstpic/sharx-code/v2/database"
	"github.com/konstpic/sharx-code/v2/database/model"
	"github.com/konstpic/sharx-code/v2/node/amneziawg"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
	"gorm.io/gorm/logger"
)

var errAWGMTUChanged = errors.New("awg_mtu_changed")
var errAWGMTURuntime = errors.New("awg_mtu_runtime_unavailable")

type assistantAWGMTUCandidate struct {
	NodeID, InboundID, ClientID, Before, After         int
	routeRevision, settingsRevision, interfaceRevision string
}

type awgMTUSource struct {
	WorkerEnabled                                            bool
	Tag, Settings, ClientName, Address, AuthMode, WorkerName string
	WorkerID, Port                                           int
	AddressIPv6                                              string `gorm:"column:address_ipv6"`
	IPVersion                                                string `gorm:"column:ip_version"`
	UseTLS                                                   bool
}

func (s awgMTUSource) worker() *model.Node {
	return &model.Node{Id: s.WorkerID, Name: s.WorkerName, Address: s.Address, AddressIPv6: s.AddressIPv6, IPVersion: s.IPVersion, UseTLS: s.UseTLS, AuthMode: s.AuthMode, Enable: true}
}

func (s awgMTUSource) selectedPeer() string {
	var cfg struct{ Peers, PanelWgInactivePeers []map[string]any }
	if json.Unmarshal([]byte(s.Settings), &cfg) != nil {
		return ""
	}
	for _, p := range cfg.PanelWgInactivePeers {
		if strings.EqualFold(wireGuardPeerAnyEmail(p), s.ClientName) {
			return ""
		}
	}
	key := ""
	for _, p := range cfg.Peers {
		if strings.EqualFold(wireGuardPeerAnyEmail(p), s.ClientName) {
			pk, _ := p["publicKey"].(string)
			if key != "" || strings.TrimSpace(pk) == "" {
				return ""
			}
			key = strings.TrimSpace(pk)
		}
	}
	return key
}
func (s awgMTUSource) revision() string {
	endpoint := udpRegistrationFingerprint(nodeRequestBaseURL(s.worker()))
	key := s.selectedPeer()
	if endpoint == "" || s.ClientName == "" || s.Tag == "" || key == "" {
		return ""
	}
	record, _ := json.Marshal([]any{endpoint, s.Tag, s.Port, s.ClientName, key})
	return coreConfigContentHash(string(record))
}
func (c assistantAWGMTUCandidate) step() AssistantStep {
	return AssistantStep{NodeID: c.NodeID, InboundID: c.InboundID, ClientID: c.ClientID}
}

func loadAWGMTUSource(db *gorm.DB, owner int, s AssistantStep, lock, requireAccess bool) (awgMTUSource, error) {
	var src awgMTUSource
	q := db.Table("inbounds i").Select("i.tag,i.settings,i.port,c.name AS client_name,n.id AS worker_id,n.enable AS worker_enabled,n.name AS worker_name,n.address,n.address_ipv6,n.ip_version,n.auth_mode,n.use_tls").
		Joins("JOIN inbound_node_mappings m ON m.inbound_id=i.id JOIN nodes n ON n.id=m.node_id").
		Joins("JOIN client_inbound_mappings cm ON cm.inbound_id=i.id JOIN client_entities c ON c.id=cm.client_id").
		Where("i.id=? AND i.user_id=? AND i.protocol='amneziawg' AND n.id=? AND c.id=? AND c.user_id=?", s.InboundID, owner, s.NodeID, s.ClientID, owner).
		Where("NOT EXISTS (SELECT 1 FROM inbound_node_mappings other WHERE other.inbound_id=i.id AND other.node_id<>n.id)")
	if requireAccess {
		q = eligibleTunnelClient(q, owner).Where("n.enable AND i.enable AND (i.expiry_time<=0 OR i.expiry_time>?) AND i.up>=0 AND i.down>=0 AND (i.total=0 OR i.up::numeric+i.down::numeric<i.total)", time.Now().UnixMilli())
	}
	if lock {
		q = q.Clauses(clause.Locking{Strength: "UPDATE"})
	}
	err := q.Limit(1).Scan(&src).Error
	return src, err
}

func awgMTUValue(raw string) (int, bool) {
	start, end, found, ok := mssMember(raw, "mtu")
	if !ok {
		return 0, false
	}
	if !found {
		return defaultAmneziaWGMTU, true
	}
	n, e := strconv.Atoi(raw[start:end])
	return n, e == nil && n >= 1280 && n <= 65535
}

func readAWGMTU(ctx context.Context, src awgMTUSource) (amneziawg.PeerStatus, error) {
	var st amneziawg.PeerStatus
	query := url.Values{"tag": {src.Tag}, "peer": {amneziawg.ClientSelector(src.ClientName)}}
	raw, e := assistantWorkerControlRequest(ctx, src.worker(), nil, "/api/v1/amneziawg-peer-status?"+query.Encode())
	if e != nil || json.Unmarshal(raw, &st) != nil || st.Status != "observed" || st.InterfaceMTU <= 0 || len(st.InterfaceRevision) != 64 || st.PeerFingerprint != amneziawg.PeerFingerprint(src.selectedPeer()) {
		return st, errAWGMTURuntime
	}
	return st, nil
}

func discoverAWGMTU(ctx context.Context, owner int, s AssistantStep, after int) (*assistantAWGMTUCandidate, error) {
	if owner <= 0 || s.NodeID <= 0 || s.InboundID <= 0 || s.ClientID <= 0 || after != 1280 {
		return nil, nil
	}
	on, e := (&SettingService{}).GetMultiNodeMode()
	if e != nil || !on {
		return nil, e
	}
	src, e := loadAWGMTUSource(database.GetDB().WithContext(ctx), owner, s, false, true)
	if e != nil || src.WorkerID == 0 {
		return nil, e
	}
	before, ok := awgMTUValue(src.Settings)
	rev := src.revision()
	if !ok || before <= after || rev == "" {
		return nil, nil
	}
	st, e := readAWGMTU(ctx, src)
	// Older workers and out-of-sync runtime settings do not support this repair.
	if e != nil || st.InterfaceMTU != before {
		return nil, nil
	}
	return &assistantAWGMTUCandidate{NodeID: s.NodeID, InboundID: s.InboundID, ClientID: s.ClientID, Before: before, After: after, routeRevision: rev, settingsRevision: coreConfigContentHash(src.Settings), interfaceRevision: st.InterfaceRevision}, nil
}

func swapAWGMTU(ctx context.Context, owner int, c assistantAWGMTUCandidate, from, to string, requireAccess bool) error {
	return database.GetDB().WithContext(ctx).Session(&gorm.Session{Logger: logger.Discard}).Transaction(func(tx *gorm.DB) error {
		if e := tx.Exec("LOCK TABLE inbound_node_mappings,client_inbound_mappings IN SHARE MODE").Error; e != nil {
			return e
		}
		src, e := loadAWGMTUSource(tx, owner, c.step(), true, requireAccess)
		if e != nil {
			return e
		}
		if src.Settings != from || src.revision() != c.routeRevision {
			return errAWGMTUChanged
		}
		q := tx.Model(&model.Inbound{}).Where("id=? AND user_id=? AND settings=?", c.InboundID, owner, from).UpdateColumn("settings", to)
		if q.Error != nil {
			return q.Error
		}
		if q.RowsAffected != 1 {
			return errAWGMTUChanged
		}
		return nil
	})
}

func pushRegisteredAWGMTU(ctx context.Context, owner int, c assistantAWGMTUCandidate, wantSettings string, from, to int, requireAccess bool) error {
	on, e := (&SettingService{}).GetMultiNodeMode()
	if e != nil || !on {
		return errAWGMTUChanged
	}
	src, e := loadAWGMTUSource(database.GetDB().WithContext(ctx), owner, c.step(), false, requireAccess)
	if e != nil || !src.WorkerEnabled || src.Settings != wantSettings || src.revision() != c.routeRevision {
		return errAWGMTUChanged
	}
	return pushAWGMTU(ctx, src, c, from, to)
}

func pushAWGMTU(ctx context.Context, src awgMTUSource, c assistantAWGMTUCandidate, from, to int) error {
	current, e := readAWGMTU(ctx, src)
	if e != nil || current.InterfaceRevision != c.interfaceRevision {
		return errAWGMTURuntime
	}
	// A normal native reconcile may already have applied this exact database value.
	if current.InterfaceMTU == to {
		return nil
	}
	if current.InterfaceMTU != from {
		return errAWGMTUChanged
	}
	req := amneziawg.MTUChange{InboundID: c.InboundID, Tag: src.Tag, Peer: amneziawg.ClientSelector(src.ClientName), Revision: c.interfaceRevision, From: from, To: to}
	body, _ := json.Marshal(req)
	var reply struct {
		MTU int `json:"mtu"`
	}
	raw, e := assistantWorkerControlRequest(ctx, src.worker(), body, "/api/v1/amneziawg-mtu")
	if e != nil || json.Unmarshal(raw, &reply) != nil || reply.MTU != to {
		return errAWGMTURuntime
	}
	return verifyAWGMTU(ctx, src, c, to)
}

func verifyAWGMTU(ctx context.Context, src awgMTUSource, c assistantAWGMTUCandidate, value int) error {
	st, e := readAWGMTU(ctx, src)
	if e != nil || st.InterfaceMTU != value || st.InterfaceRevision != c.interfaceRevision {
		return errAWGMTURuntime
	}
	return nil
}

func applyAWGMTU(ctx context.Context, owner int, candidate *assistantAWGMTUCandidate, verify func(context.Context) error) error {
	if candidate == nil || verify == nil {
		return errors.New("awg_mtu_peer_verification_required")
	}
	c := *candidate
	return withNodeNatPushLock(c.NodeID, func() error {
		current, e := discoverAWGMTU(ctx, owner, c.step(), c.After)
		if e != nil {
			return e
		}
		if current == nil || *current != c {
			return errAWGMTUChanged
		}
		db := database.GetDB().WithContext(ctx)
		src, e := loadAWGMTUSource(db, owner, c.step(), false, true)
		if e != nil {
			return e
		}
		original := src.Settings
		if src.revision() != c.routeRevision || coreConfigContentHash(original) != c.settingsRevision {
			return errAWGMTUChanged
		}
		changed, ok := mssSetMember(original, "mtu", strconv.Itoa(c.After))
		if !ok {
			return errAWGMTUChanged
		}
		if e := swapAWGMTU(ctx, owner, c, original, changed, true); e != nil {
			return e
		}
		e = pushRegisteredAWGMTU(ctx, owner, c, changed, c.Before, c.After, true)
		if e == nil && verify(ctx) != nil {
			e = errors.New("awg_mtu_peer_repeat_failed")
		}
		if e == nil {
			live, dbErr := loadAWGMTUSource(db, owner, c.step(), false, true)
			on, modeErr := (&SettingService{}).GetMultiNodeMode()
			if dbErr != nil || modeErr != nil || !on || live.revision() != c.routeRevision || live.Settings != changed {
				e = errAWGMTUChanged
			} else {
				e = verifyAWGMTU(ctx, src, c, c.After)
			}
		}
		if e == nil {
			return nil
		}
		cleanup, cancel := context.WithTimeout(context.WithoutCancel(ctx), 12*time.Second)
		defer cancel()
		if err := swapAWGMTU(cleanup, owner, c, changed, original, false); err != nil {
			return fmt.Errorf("%w; awg_mtu_rollback_conflict", e)
		}
		if err := pushRegisteredAWGMTU(cleanup, owner, c, original, c.After, c.Before, false); err != nil {
			return fmt.Errorf("%w; awg_mtu_rollback_unverified", e)
		}
		return fmt.Errorf("%w; awg_mtu_rolled_back", e)
	})
}
