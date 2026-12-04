package service

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/konstpic/sharx-code/v2/database"
	"github.com/konstpic/sharx-code/v2/database/model"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

func formatClientExpiration(ms int64) string {
	if ms == 0 {
		return "none"
	}
	return time.UnixMilli(ms).UTC().Format(time.RFC3339Nano)
}

func clientAccessValue(s AssistantStep) (int64, error) {
	if s.Tool == "set_client_enabled" {
		if s.Value != "true" && s.Value != "false" {
			return 0, errors.New("Choose true or false for client access")
		}
		return 0, nil
	}
	if s.Value == "none" {
		return 0, nil
	}
	t, err := time.Parse(time.RFC3339, s.Value)
	if err != nil || t.UnixMilli() <= 0 || t.Nanosecond()%1e6 != 0 {
		return 0, errors.New("Provide an RFC3339 expiration with its time zone or none to clear it")
	}
	return t.UnixMilli(), nil
}

func assistantChangeClientAccess(ctx context.Context, owner int, s AssistantStep) (int, string, error) {
	expiry, err := clientAccessValue(s)
	if err != nil {
		return 0, "", err
	}
	db := database.GetDB().WithContext(ctx)
	owned := db.Model(&model.ClientEntity{}).Where("id = ? AND user_id = ?", s.ClientID, owner)
	err = db.Transaction(func(tx *gorm.DB) error {
		var client model.ClientEntity
		if err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).Select("id", "enable", "status", "expiry_time", "total_gb", "up", "down").Where("id = ? AND user_id = ?", s.ClientID, owner).Take(&client).Error; err != nil {
			return err
		}
		change := map[string]any{}
		if s.Tool == "set_client_enabled" {
			client.Enable = s.Value == "true"
			change["enable"] = client.Enable
		} else {
			client.ExpiryTime = expiry
			change["expiry_time"] = expiry
		}
		if client.Enable {
			switch PublicClientUserStatus(client, time.Now().UnixMilli()) {
			case "EXPIRED":
				change["status"] = "expired_time"
			case "LIMITED":
				change["status"] = "expired_traffic"
			case "ACTIVE":
				if clientHasExpiredStatus(client.Status) {
					change["status"] = "active"
				}
			}
		}
		return tx.Model(&client).Updates(change).Error
	})
	if err != nil {
		return 0, "", err
	}
	ids, err := (&ClientService{}).GetInboundIdsForClient(s.ClientID)
	if err == nil {
		err = syncAssistantAccess(ctx, ids)
	}
	if err != nil {
		return s.ClientID, "", fmt.Errorf("Client setting saved; core synchronization failed: %w", err)
	}
	var after model.ClientEntity
	if err := owned.Select("id", "enable", "expiry_time").Take(&after).Error; err != nil {
		return s.ClientID, "", err
	}
	if s.Tool == "set_client_enabled" && after.Enable == (s.Value == "true") {
		return after.Id, fmt.Sprintf("enable = %t", after.Enable), nil
	}
	if s.Tool == "set_client_expiry" && after.ExpiryTime == expiry {
		return after.Id, "expiry = " + formatClientExpiration(expiry), nil
	}
	return s.ClientID, "", errors.New("Client setting changed during verification")
}

// A normal bundle's metadata and its ordered host links are independent. Mutate only the
// requested column or link, keeping unrelated hosts, their ordering, and hidden flags intact.
func assistantChangeBundle(ctx context.Context, owner int, s AssistantStep) (int, string, error) {
	on, err := (&SettingService{}).GetBundlesEnabled()
	if err != nil {
		return 0, "", err
	}
	if !on {
		return 0, "", errors.New("Packages are disabled")
	}
	db := database.GetDB().WithContext(ctx)
	var syncIDs []int
	err = db.Transaction(func(tx *gorm.DB) error {
		var bundle model.Bundle
		if err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).Where("id = ? AND user_id = ?", s.BundleID, owner).First(&bundle).Error; err != nil {
			return err
		}
		if bundle.Auto {
			return errors.New("Choose a named bundle; personal auto bundles follow client assignments")
		}
		if s.Tool == "rename_bundle" {
			bundle.Name = s.Name
			if err := normalizeBundle(&bundle); err != nil {
				return err
			}
			return tx.Model(&bundle).Update("name", bundle.Name).Error
		}
		var host model.Host
		if err := tx.Select("id,kind,inbound_id").Where("id = ? AND user_id = ?", s.HostID, owner).First(&host).Error; err != nil {
			return err
		}
		if host.InboundId == nil || host.Kind == model.HostKindLegacy {
			return errors.New("Choose a bundle host attached to an inbound")
		}
		links := tx.Model(&model.BundleHost{}).Where("bundle_id = ?", bundle.Id)
		if s.Tool == "add_bundle_host" {
			var next int
			if err := links.Select("COALESCE(MAX(sort_order)+10,0)").Scan(&next).Error; err != nil {
				return err
			}
			link := model.BundleHost{BundleId: bundle.Id, HostId: host.Id, SortOrder: next}
			if err := tx.Clauses(clause.OnConflict{Columns: []clause.Column{{Name: "bundle_id"}, {Name: "host_id"}}, DoNothing: true}).Create(&link).Error; err != nil {
				return err
			}
		} else {
			if err := links.Where("host_id = ?", host.Id).Delete(&model.BundleHost{}).Error; err != nil {
				return err
			}
		}
		members, err := memberIDs(tx, bundle.Id)
		if err != nil {
			return err
		}
		diffs, err := (&BundleService{}).recomputeMany(tx, members)
		if err != nil {
			return err
		}
		for _, d := range diffs {
			syncIDs = append(syncIDs, d.Added...)
			syncIDs = append(syncIDs, d.Removed...)
		}
		// A repeated edit after a failed push must still apply the already committed membership.
		if len(members) > 0 && bundle.Enable {
			syncIDs = append(syncIDs, *host.InboundId)
		}
		return tx.Model(&bundle).UpdateColumn("updated_at", time.Now().Unix()).Error
	})
	if err != nil {
		return 0, "", err
	}
	if err := syncAssistantAccess(ctx, MergeUniquePositiveInts(syncIDs)); err != nil {
		return s.BundleID, "", fmt.Errorf("Bundle saved; core synchronization failed: %w", err)
	}
	got, err := (&BundleService{}).Get(s.BundleID)
	if err != nil {
		return s.BundleID, "", err
	}
	if s.Tool == "rename_bundle" {
		if got.Name != strings.TrimSpace(s.Name) {
			return got.Id, "", errors.New("Bundle name changed during verification")
		}
		return got.Id, got.Name, nil
	}
	present := false
	for _, h := range got.Hosts {
		if h.HostId == s.HostID {
			present = true
			break
		}
	}
	if present != (s.Tool == "add_bundle_host") {
		return got.Id, "", errors.New("Bundle membership changed during verification")
	}
	return got.Id, fmt.Sprintf("host #%d · present = %t", s.HostID, present), nil
}

// Wait for native apply results. Unassigned and disabled inbounds retain their saved state.
// A Telemt-only expiry edit uses the sidecar manager's hot-reload path.
func syncAssistantAccess(ctx context.Context, ids []int) error {
	if len(ids) == 0 {
		return nil
	}
	xs := XrayService{}
	multi, err := (&SettingService{}).GetMultiNodeMode()
	if err != nil {
		return err
	}
	workers, sidecars := map[int]bool{}, map[int]bool{}
	local := map[model.Protocol]bool{}
	clients := ClientService{}
	for _, id := range ids {
		if err := ctx.Err(); err != nil {
			return err
		}
		ib, reload, err := clients.rebuildInboundClients(id)
		if err != nil {
			return fmt.Errorf("inbound #%d configuration could not be rebuilt", id)
		}
		if !ib.Enable || !reload {
			continue
		}
		protocol := model.NormalizeProtocol(ib.Protocol)
		if !multi {
			local[protocol] = true
			continue
		}
		nodes, err := xs.NodeIDsForInboundIDs([]int{id})
		if err != nil {
			return fmt.Errorf("cannot read node assignments for inbound #%d", id)
		}
		for _, node := range nodes {
			if model.IsSidecarProtocol(protocol) {
				sidecars[node] = true
			} else {
				workers[node] = true
			}
		}
	}
	for node := range workers {
		if err := xs.applyWorkerConfigToNodeIDsMulti([]int{node}); err != nil {
			return fmt.Errorf("node #%d did not confirm configuration apply", node)
		}
		delete(sidecars, node) // full worker configuration includes both sidecar payloads
	}
	for node := range sidecars {
		if err := xs.applySidecarsToNodeIDsMulti([]int{node}); err != nil {
			return fmt.Errorf("node #%d did not confirm sidecar apply", node)
		}
	}
	if local[model.Telemt] {
		if err := ApplyLocalTelemtStandalone(&xs); err != nil {
			return errors.New("local Telemt did not confirm configuration apply")
		}
	}
	if local[model.AmneziaWG] {
		if err := ApplyLocalAmneziaWgStandalone(&xs); err != nil {
			return errors.New("local AmneziaWG did not confirm configuration apply")
		}
	}
	for protocol := range local {
		if model.IsXrayInboundProtocol(protocol) {
			if err := xs.RestartXray(false); err != nil {
				return errors.New("local Xray did not confirm configuration apply")
			}
			break
		}
	}
	return nil
}
