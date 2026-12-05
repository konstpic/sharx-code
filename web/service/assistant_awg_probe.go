package service

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"time"

	"github.com/konstpic/sharx-code/v2/database"
	"github.com/konstpic/sharx-code/v2/database/model"
	"github.com/konstpic/sharx-code/v2/node/amneziawg"
)

type assistantAWGMeasurement struct {
	Route    [32]byte
	Attempts []amneziawg.ProbeAttempt
}

func (m assistantAWGMeasurement) supportsMTURepair() bool {
	if len(m.Attempts) != 2 || m.Route == ([32]byte{}) {
		return false
	}
	for _, r := range m.Attempts {
		if r.Status != "partial" || !r.SmallOK || !r.SmallDatagramOK || r.LargeDatagramOK || r.FileBytes <= 0 || r.FileBytes >= amneziawg.ProbeFileBytes || r.After.RX <= r.Before.RX || r.After.TX <= r.Before.TX {
			return false
		}
	}
	return true
}
func (m assistantAWGMeasurement) verified() bool {
	if len(m.Attempts) != 2 || m.Route == ([32]byte{}) {
		return false
	}
	for _, r := range m.Attempts {
		if r.Status != "verified" || !r.SmallOK || !r.SmallDatagramOK || r.FileBytes != amneziawg.ProbeFileBytes || r.SHA256 != amneziawg.ProbeFileSHA256 {
			return false
		}
	}
	return true
}

func measureAssistantAWG(ctx context.Context, owner int, s AssistantStep) (assistantAWGMeasurement, error) {
	var m assistantAWGMeasurement
	for i := 0; i < 2; i++ {
		if i == 1 {
			select {
			case <-ctx.Done():
				return m, ctx.Err()
			case <-time.After(time.Second):
			}
		}
		r, route, e := assistantAWGAttempt(ctx, owner, s)
		if e != nil {
			return m, e
		}
		if i > 0 && m.Route != route {
			return m, errors.New("AWG peer or worker route changed between attempts")
		}
		m.Route = route
		m.Attempts = append(m.Attempts, r)
		if r.Status != "verified" && r.Status != "partial" {
			break
		}
	}
	return m, nil
}

func assistantAWGAttempt(ctx context.Context, owner int, s AssistantStep) (amneziawg.ProbeAttempt, [32]byte, error) {
	var r amneziawg.ProbeAttempt
	var fingerprint [32]byte
	fail := func() (amneziawg.ProbeAttempt, [32]byte, error) {
		return r, fingerprint, errors.New("active AWG peer assignment or diagnostic worker unavailable")
	}
	if owner <= 0 || s.InboundID <= 0 || s.ClientID <= 0 {
		return fail()
	}
	db := database.GetDB().WithContext(ctx)
	var c model.ClientEntity
	var ib model.Inbound
	if db.Where("id=? AND user_id=? AND enable AND protocol=?", s.InboundID, owner, model.AmneziaWG).Take(&ib).Error != nil || db.Table("client_entities c").Joins("JOIN client_inbound_mappings m ON m.client_id=c.id").Where("c.id=? AND c.user_id=? AND c.enable AND m.inbound_id=?", s.ClientID, owner, s.InboundID).Select("c.name,c.enable,c.status,c.expiry_time,c.up,c.down,c.total_gb").Take(&c).Error != nil {
		return fail()
	}
	now := time.Now().UnixMilli()
	if !isWireGuardClientActive(&c) || ib.ExpiryTime > 0 && ib.ExpiryTime <= now || c.ExpiryTime > 0 && c.ExpiryTime <= now || ib.Total > 0 && float64(ib.Up)+float64(ib.Down) >= float64(ib.Total) || c.TotalGB > 0 && float64(c.Up)+float64(c.Down) >= c.TotalGB*1073741824 {
		return fail()
	}
	var cfg struct{ Peers, PanelWgInactivePeers []wgIncidentPeer }
	if json.Unmarshal([]byte(ib.Settings), &cfg) != nil {
		return fail()
	}
	matches := 0
	for _, p := range cfg.Peers {
		if p.matches(c.Name) {
			matches++
		}
	}
	for _, p := range cfg.PanelWgInactivePeers {
		if p.matches(c.Name) {
			return fail()
		}
	}
	if matches != 1 {
		return fail()
	}
	multi, e := (&SettingService{}).GetMultiNodeMode()
	if e != nil || multi != (s.NodeID > 0) {
		return fail()
	}
	selector := amneziawg.ClientSelector(c.Name)
	identity := "standalone"
	if multi {
		var n model.Node
		if db.Table("nodes n").Joins("JOIN inbound_node_mappings m ON m.node_id=n.id").Where("n.id=? AND n.enable AND m.inbound_id=?", s.NodeID, ib.Id).Select("n.*").Take(&n).Error != nil {
			return fail()
		}
		if e = fetchAWGProof(ctx, &n, ib.Tag, selector, &r); e != nil {
			return fail()
		}
		identity = nodeRequestBaseURL(&n)
	} else {
		panelAmneziaWgMu.Lock()
		manager := panelAmneziaWg
		panelAmneziaWgMu.Unlock()
		r = manager.ProbePeer(ctx, ib.Tag, selector)
	}
	route, e := hex.DecodeString(r.Route)
	if e == nil && len(route) == 32 {
		fingerprint = sha256.Sum256([]byte(fmt.Sprintf("%d/%d/%d/%d/%s/%s", owner, s.InboundID, s.NodeID, s.ClientID, identity, r.Route)))
	} else if r.Status == "verified" || r.Status == "partial" {
		return fail()
	}
	return r, fingerprint, nil
}

func fetchAWGProof(ctx context.Context, node *model.Node, tag, selector string, r *amneziawg.ProbeAttempt) error {
	svc := NodeService{}
	const timeout = 13 * time.Second
	client, e := svc.createHTTPClient(node, timeout)
	if e != nil {
		return e
	}
	client.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	base, e := url.Parse(nodeRequestBaseURL(node))
	if e != nil || base.Host == "" || base.User != nil || base.RawQuery != "" || base.Fragment != "" || (base.Scheme != "https" && base.Scheme != "http") {
		return errors.New("invalid enrolled worker")
	}
	base.Path += "/api/v1/amneziawg-peer-probe"
	base.RawQuery = url.Values{"tag": {tag}, "peer": {selector}}.Encode()
	req, e := http.NewRequestWithContext(ctx, http.MethodPost, base.String(), nil)
	if e != nil {
		return e
	}
	token, e := diagnosticNodeJWT(ctx)
	if e != nil {
		return e
	}
	req.Header.Set("Authorization", "Bearer "+token)
	resp, e := client.Do(req)
	if e != nil {
		return e
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return errors.New("AWG diagnostics unavailable")
	}
	b, e := io.ReadAll(io.LimitReader(resp.Body, 8193))
	if e != nil || len(b) > 8192 {
		return errors.New("invalid AWG receipt")
	}
	return json.Unmarshal(b, r)
}
