package service

import (
	"strings"
	"testing"

	"github.com/konstpic/sharx-code/v2/database/model"
	"github.com/konstpic/sharx-code/v2/database/testdb"
	"github.com/konstpic/sharx-code/v2/xray"
)

func TestBulkDeleteCommittedSettings(t *testing.T) {
	db := testdb.New(t)
	ib := seedInbound(t, db, 14001, model.VLESS)
	keep := seedClient(t, db, "survivor")
	drop := seedClient(t, db, "removed")
	for _, c := range []*model.ClientEntity{keep, drop} {
		if err := db.Create(&model.ClientInboundMapping{ClientId: c.Id, InboundId: ib.Id}).Error; err != nil {
			t.Fatal(err)
		}
	}
	if _, err := (&ClientService{}).BulkDelete(1, []int{drop.Id}); err != nil {
		t.Fatal(err)
	}
	if err := db.First(ib, ib.Id).Error; err != nil {
		t.Fatal(err)
	}
	if strings.Contains(ib.Settings, drop.Name) || !strings.Contains(ib.Settings, keep.Name) {
		t.Fatalf("incorrect settings after deletion: %s", ib.Settings)
	}
	if len(mappingRows(t, db, drop.Id)) != 0 {
		t.Fatal("deleted client still mapped")
	}
}

func TestHostCommitFailure(t *testing.T) {
	db := testdb.New(t)
	// A deferred trigger lets the INSERT succeed and fails only at COMMIT.
	for _, q := range []string{
		`CREATE FUNCTION reject_host() RETURNS trigger LANGUAGE plpgsql AS $$ BEGIN RAISE EXCEPTION 'host commit rejected'; END $$`,
		`CREATE CONSTRAINT TRIGGER reject_host AFTER INSERT ON hosts DEFERRABLE INITIALLY DEFERRED FOR EACH ROW EXECUTE FUNCTION reject_host()`,
	} {
		if err := db.Exec(q).Error; err != nil {
			t.Fatal(err)
		}
	}
	h := &model.Host{Name: "example", Address: "example.org", Enable: true}
	if err := (&HostService{}).AddHost(1, h); err == nil || !strings.Contains(err.Error(), "host commit rejected") {
		t.Fatalf("commit error = %v", err)
	}
	var count int64
	if err := db.Model(&model.Host{}).Where("id = ?", h.Id).Count(&count).Error; err != nil || count != 0 {
		t.Fatalf("rollback: rows=%d err=%v", count, err)
	}
}

func TestBulkDeleteCommitFailure(t *testing.T) {
	db := testdb.New(t)
	ib := seedInbound(t, db, 14001, model.VLESS)
	c := seedClient(t, db, "rollback")
	if err := db.Create(&model.ClientInboundMapping{ClientId: c.Id, InboundId: ib.Id}).Error; err != nil {
		t.Fatal(err)
	}
	for _, q := range []string{
		`CREATE FUNCTION reject_delete() RETURNS trigger LANGUAGE plpgsql AS $$ BEGIN RAISE EXCEPTION 'delete rejected'; END $$`,
		`CREATE CONSTRAINT TRIGGER reject_delete AFTER DELETE ON client_entities DEFERRABLE INITIALLY DEFERRED FOR EACH ROW EXECUTE FUNCTION reject_delete()`,
	} {
		if err := db.Exec(q).Error; err != nil {
			t.Fatal(err)
		}
	}
	restart, err := (&ClientService{}).BulkDelete(1, []int{c.Id})
	if restart || err == nil || !strings.Contains(err.Error(), "delete rejected") {
		t.Fatalf("restart=%v err=%v", restart, err)
	}
	if err := db.First(c, c.Id).Error; err != nil {
		t.Fatal(err)
	}
	if len(mappingRows(t, db, c.Id)) != 1 {
		t.Fatal("mapping was not rolled back")
	}
	var saved model.Inbound
	if err := db.First(&saved, ib.Id).Error; err != nil {
		t.Fatal(err)
	}
	if saved.Settings != ib.Settings {
		t.Fatal("inbound was rebuilt before commit")
	}
}

func TestDepletedClientRebuildsAllAssignments(t *testing.T) {
	db := testdb.New(t)
	first := seedInbound(t, db, 14001, model.VLESS)
	second := seedInbound(t, db, 14002, model.VLESS)
	drop := seedClient(t, db, "depleted")
	drop.TotalGB = 1
	drop.Up = 1 << 30
	if err := db.Save(drop).Error; err != nil {
		t.Fatal(err)
	}
	keep := seedClient(t, db, "remaining")
	for _, m := range []model.ClientInboundMapping{{ClientId: drop.Id, InboundId: first.Id}, {ClientId: drop.Id, InboundId: second.Id}, {ClientId: keep.Id, InboundId: second.Id}} {
		if err := db.Create(&m).Error; err != nil {
			t.Fatal(err)
		}
	}
	if err := db.Create(&xray.ClientTraffic{InboundId: first.Id, Email: drop.Name, Total: 1, Up: 1}).Error; err != nil {
		t.Fatal(err)
	}
	count, _, err := (&ClientService{}).DelDepletedClients(1)
	if err != nil || count != 1 {
		t.Fatalf("deleted=%d err=%v", count, err)
	}
	if err := db.First(second, second.Id).Error; err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(second.Settings, keep.Name) || strings.Contains(second.Settings, drop.Name) {
		t.Fatalf("stale second inbound: %s", second.Settings)
	}
}

func TestHWIDCommitFailure(t *testing.T) {
	db := testdb.New(t)
	c := seedClient(t, db, "device-owner")
	for _, q := range []string{
		`CREATE FUNCTION reject_device() RETURNS trigger LANGUAGE plpgsql AS $$ BEGIN RAISE EXCEPTION 'device commit rejected'; END $$`,
		`CREATE CONSTRAINT TRIGGER reject_device AFTER INSERT ON client_hw_ids DEFERRABLE INITIALLY DEFERRED FOR EACH ROW EXECUTE FUNCTION reject_device()`,
	} {
		if err := db.Exec(q).Error; err != nil {
			t.Fatal(err)
		}
	}
	device, err := (&ClientHWIDService{}).AddHWIDForClient(c.Id, "test-device", "android", "phone", "15", "127.0.0.1", "test")
	if device != nil || err == nil || !strings.Contains(err.Error(), "device commit rejected") {
		t.Fatalf("device=%v commit error=%v", device, err)
	}
	var count int64
	if err := db.Model(&model.ClientHWID{}).Where("client_id = ?", c.Id).Count(&count).Error; err != nil || count != 0 {
		t.Fatalf("rollback: rows=%d err=%v", count, err)
	}
}
