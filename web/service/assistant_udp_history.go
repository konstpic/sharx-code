package service

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/netip"
	"net/url"
	"strings"
	"time"

	"github.com/konstpic/sharx-code/v2/database"
	"github.com/konstpic/sharx-code/v2/database/model"
	"gorm.io/gorm"
)

// Change the method if the wire version, payload size, sample count, send
// interval, late threshold or final receive window changes.
const incidentUDPMethod = "SXU1/37/8/300ms/1s/2s"

func udpHash(s string) string {
	h := sha256.Sum256([]byte(s))
	return hex.EncodeToString(h[:])
}

func udpRegistrationFingerprint(base string) string {
	u, err := url.Parse(base)
	if err != nil || u.User != nil || u.RawQuery != "" || u.Fragment != "" || u.Hostname() == "" || (u.Scheme != "http" && u.Scheme != "https") {
		return ""
	}
	port := u.Port()
	if port == "" {
		if u.Scheme == "https" {
			port = "443"
		} else {
			port = "80"
		}
	}
	canonical := u.Scheme + "://" + net.JoinHostPort(strings.ToLower(u.Hostname()), port) + strings.TrimRight(u.EscapedPath(), "/")
	return udpHash(incidentUDPMethod + "|" + canonical)
}

func udpObservedFingerprint(local netip.Addr, peer netip.AddrPort) string {
	if !local.IsValid() || !peer.IsValid() || peer.Port() == 0 {
		return ""
	}
	return udpHash("udp-peer-v1|" + local.Unmap().String() + "|" + netip.AddrPortFrom(peer.Addr().Unmap(), peer.Port()).String())
}

func incidentUDPEndpointKey(ctx context.Context, nodeID int) (string, error) {
	var n model.Node
	q := database.GetDB().WithContext(ctx).Select("id,address,address_ipv6,ip_version,use_tls,auth_mode").Where("id=?", nodeID).Take(&n)
	if q.Error != nil {
		return "", q.Error
	}
	key := udpRegistrationFingerprint(nodeRequestBaseURL(&n))
	if key == "" {
		return "", errors.New("invalid registered worker endpoint")
	}
	return key, nil
}

func measureIncidentUDP(ctx context.Context, owner, nodeID int) (NodeUDPMeasurement, error) {
	if owner <= 0 || nodeID <= 0 {
		return NodeUDPMeasurement{}, errors.New("invalid UDP measurement scope")
	}
	result, err := MeasureNodeUDP(ctx, nodeID)
	// An unsuccessful control request with no sends has no measured data path.
	if result.Sent == 0 {
		return result, err
	}
	saveCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 2*time.Second)
	defer cancel()
	if saveErr := saveIncidentUDP(saveCtx, owner, result); saveErr != nil {
		return result, errors.Join(err, errors.New("UDP measurement history could not be saved"))
	}
	return result, err
}

func saveIncidentUDP(ctx context.Context, owner int, r NodeUDPMeasurement) error {
	if owner <= 0 || r.NodeID <= 0 || len(r.udpRegisteredKey) != 64 || len(r.udpPeerKey) != 64 || r.StartedAt.IsZero() || r.Sent != len(r.Samples) {
		return errors.New("invalid UDP measurement record")
	}
	samples, err := json.Marshal(r.Samples)
	if err != nil {
		return err
	}
	return database.GetDB().WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		// Serialize insert + retention for this owner/worker, even across panels.
		if err := tx.Exec("SELECT pg_advisory_xact_lock(hashtextextended(?,0))", fmt.Sprintf("assistant_udp:%d:%d", owner, r.NodeID)).Error; err != nil {
			return err
		}
		if err := tx.Exec(`INSERT INTO assistant_udp_measurements(owner_id,node_id,method,registered_key,peer_key,started_at,status,late,duplicates,samples)
   VALUES (?,?,?,?,?,?,?,?,?,?::jsonb) ON CONFLICT DO NOTHING`, owner, r.NodeID, incidentUDPMethod, r.udpRegisteredKey, r.udpPeerKey, r.StartedAt, r.Status, r.Late, r.Duplicates, string(samples)).Error; err != nil {
			return err
		}
		return tx.Exec(`DELETE FROM assistant_udp_measurements WHERE id IN (SELECT id FROM assistant_udp_measurements WHERE owner_id=? AND node_id=? ORDER BY started_at DESC,id DESC OFFSET 24)`, owner, r.NodeID).Error
	})
}

func incidentUDPHistory(ctx context.Context, owner, nodeID int, lang string) (string, error) {
	if owner <= 0 || nodeID <= 0 {
		return "", errors.New("invalid UDP measurement scope")
	}
	multi, err := (&SettingService{}).GetMultiNodeMode()
	if err != nil {
		return "", err
	}
	if !multi {
		return "", errAssistantNodeMode
	}
	db := database.GetDB().WithContext(ctx)
	registered, err := incidentUDPEndpointKey(ctx, nodeID)
	if err != nil {
		return "", err
	}
	var rows []struct {
		StartedAt        time.Time
		Status           string
		Late, Duplicates int
		Samples          []byte
		PeerKey          string
	}
	err = db.Table("assistant_udp_measurements").Select("started_at,status,late,duplicates,samples,peer_key").Where("owner_id=? AND node_id=? AND method=? AND registered_key=?", owner, nodeID, incidentUDPMethod, registered).Order("started_at DESC,id DESC").Limit(24).Scan(&rows).Error
	if err != nil {
		return "", err
	}
	if len(rows) == 0 {
		return fmt.Sprintf(assistantText(lang, "Для текущего адреса ноды #%d в этом аккаунте ещё нет сохранённых UDP-замеров.", "This account has no saved UDP measurements for worker #%d at its current registered endpoint."), nodeID), nil
	}
	lines := []string{fmt.Sprintf(assistantText(lang, "UDP между панелью и нодой #%d. Последние замеры для последней наблюдавшейся пары сетевых адресов (UTC).", "Panel-to-worker UDP for worker #%d. Recent measurements on the most recently observed address pair (UTC)."), nodeID)}
	var comparable []NodeUDPMeasurement
	for _, row := range rows {
		if row.PeerKey != rows[0].PeerKey {
			continue
		}
		r := NodeUDPMeasurement{Status: row.Status, StartedAt: row.StartedAt, Late: row.Late, Duplicates: row.Duplicates}
		if err := json.Unmarshal(row.Samples, &r.Samples); err != nil {
			return "", err
		}
		r.Sent = len(r.Samples)
		for _, s := range r.Samples {
			if s.RTTMs != nil {
				r.Received++
			}
		}
		r.summarize()
		line := fmt.Sprintf(assistantText(lang, "%s — ответов %d/%d, поздних %d, дубликатов %d.", "%s — %d/%d replies, %d late, %d duplicates."), r.StartedAt.UTC().Format("2006-01-02 15:04:05"), r.Received, r.Sent, r.Late, r.Duplicates)
		if r.LossPercent != nil {
			line += fmt.Sprintf(assistantText(lang, " Без эха %.1f%%.", " Unanswered %.1f%%."), *r.LossPercent)
		} else {
			line += assistantText(lang, " Доля без эха неизвестна.", " Unanswered proportion unknown.")
		}
		if r.MeanRTTVariationMs != nil {
			line += fmt.Sprintf(assistantText(lang, " Изменение RTT соседних проб %.2f мс (%d пар).", " Adjacent RTT variation %.2f ms (%d pairs)."), *r.MeanRTTVariationMs, r.RTTPairs)
		} else {
			line += assistantText(lang, " Изменение RTT неизвестно.", " RTT variation unknown.")
		}
		switch r.Status {
		case "no_response":
			line += " " + assistantText(lang, "Ответов нет, причина неизвестна.", "No echo response; cause unknown.")
		case "interrupted":
			line += " " + assistantText(lang, "Серия прервана.", "Measurement interrupted.")
		}
		lines = append(lines, line)
		comparable = append(comparable, r)
		if len(comparable) == 5 {
			break
		}
	}
	if len(comparable) >= 2 {
		latest, prev := comparable[0], comparable[1]
		if latest.LossPercent != nil && prev.LossPercent != nil && latest.Sent == prev.Sent && latest.Sent == nodeUDPSamples {
			lines = append(lines, fmt.Sprintf(assistantText(lang, "Доля проб без эха в двух последних сериях: %.1f%% → %.1f%% (%+.1f п. п.).", "Unanswered echo probes in the two latest runs: %.1f%% → %.1f%% (%+.1f percentage points)."), *prev.LossPercent, *latest.LossPercent, *latest.LossPercent-*prev.LossPercent))
			if prev.MeanRTTVariationMs != nil && latest.MeanRTTVariationMs != nil {
				lines = append(lines, fmt.Sprintf(assistantText(lang, "Среднее изменение RTT соседних проб: %.2f мс (%d пар) → %.2f мс (%d пар).", "Mean RTT variation across adjacent probes: %.2f ms (%d pairs) → %.2f ms (%d pairs)."), *prev.MeanRTTVariationMs, prev.RTTPairs, *latest.MeanRTTVariationMs, latest.RTTPairs))
			}
		} else {
			lines = append(lines, assistantText(lang, "Для сравнения долей нужны две полные серии хотя бы с одним ответом в каждой.", "Comparing unanswered proportions requires two full observation windows with at least one reply in each."))
		}
	}
	return strings.Join(lines, "\n"), nil
}
