package service

import (
	"strings"
	"testing"
	"time"

	"github.com/konstpic/sharx-code/v2/database/model"
	"github.com/konstpic/sharx-code/v2/database/testdb"
	"github.com/konstpic/sharx-code/v2/xray"
)

func TestDepletedUsesCurrentTrafficAfterReset(t *testing.T) {
	db := testdb.New(t)
	ib := seedInbound(t, db, 14001, model.VLESS)
	modern := seedClient(t, db, "modern")
	reset := seedClient(t, db, "reset")
	for _, c := range []*model.ClientEntity{modern, reset} {
		c.TotalGB = 1
		c.Up = 1 << 30
		c.Status = "expired_traffic"
		if err := db.Save(c).Error; err != nil {
			t.Fatal(err)
		}
		if err := db.Create(&model.ClientInboundMapping{ClientId: c.Id, InboundId: ib.Id}).Error; err != nil {
			t.Fatal(err)
		}
	}
	if err := db.Create(&xray.ClientTraffic{InboundId: ib.Id, Email: reset.Name, Total: 1 << 30, Up: 1 << 30}).Error; err != nil {
		t.Fatal(err)
	}
	svc := ClientService{}
	if _, err := svc.ResetClientTraffic(1, reset.Id); err != nil {
		t.Fatal(err)
	}
	var before model.ClientEntity
	if err := db.First(&before, reset.Id).Error; err != nil || before.Up != 0 || before.Status != "active" {
		t.Fatalf("reset failed: %v", err)
	}
	count, _, err := svc.DelDepletedClients(1)
	if err != nil {
		t.Fatal(err)
	}
	var remaining []model.ClientEntity
	if err := db.Where("user_id = ?", 1).Find(&remaining).Error; err != nil {
		t.Fatal(err)
	}
	for _, c := range remaining {
		t.Logf("remaining=%s status=%s up=%d", c.Name, c.Status, c.Up)
	}
	if count != 1 || len(remaining) != 1 || remaining[0].Id != reset.Id {
		t.Fatalf("expected only reset client to survive, deleted=%d", count)
	}
}

func TestDepletedIgnoresMissingLegacyInbound(t *testing.T) {
	db := testdb.New(t)
	c := seedClient(t, db, "old")
	c.TotalGB = 1
	c.Up = 1 << 30
	c.Status = "expired_traffic"
	if err := db.Save(c).Error; err != nil {
		t.Fatal(err)
	}
	if err := db.Create(&xray.ClientTraffic{InboundId: 99999, Email: c.Name, Total: 1 << 30, Up: 1 << 30}).Error; err != nil {
		t.Fatal(err)
	}
	n, _, err := (&ClientService{}).DelDepletedClients(1)
	if err != nil || n != 1 {
		t.Fatalf("count=%d error=%v", n, err)
	}
}

func TestDepletedRechecksAfterConcurrentReset(t *testing.T) {
	db := testdb.New(t)
	c := seedClient(t, db, "locktest")
	c.TotalGB = 1
	c.Up = 1 << 30
	c.Status = "expired_traffic"
	if err := db.Save(c).Error; err != nil {
		t.Fatal(err)
	}
	ib := seedInbound(t, db, 14001, model.VLESS)
	if err := db.Create(&xray.ClientTraffic{InboundId: ib.Id, Email: c.Name, Total: 1 << 30, Up: 1 << 30}).Error; err != nil {
		t.Fatal(err)
	}
	tx := db.Begin()
	defer tx.Rollback()
	if err := tx.Model(c).Updates(map[string]any{"up": 0, "status": "active"}).Error; err != nil {
		t.Fatal(err)
	}
	if err := tx.Model(&xray.ClientTraffic{}).Where("email=?", c.Name).Update("up", 0).Error; err != nil {
		t.Fatal(err)
	}
	done := make(chan int, 1)
	go func() {
		n, _, err := (&ClientService{}).DelDepletedClients(1)
		if err != nil {
			t.Error(err)
		}
		done <- n
	}()
	deadline := time.Now().Add(10 * time.Second)
	for {
		var waiting bool
		if err := db.Raw("SELECT EXISTS(SELECT 1 FROM pg_stat_activity WHERE datname=current_database() AND wait_event_type='Lock' AND query LIKE '%FOR UPDATE%')").Scan(&waiting).Error; err != nil {
			t.Fatal(err)
		}
		if waiting {
			break
		}
		if time.Now().After(deadline) {
			tx.Rollback()
			<-done
			t.Fatal("deletion did not wait for the pending reset")
		}
		time.Sleep(10 * time.Millisecond)
	}
	if err := tx.Commit().Error; err != nil {
		t.Fatal(err)
	}
	if n := <-done; n != 0 {
		t.Fatalf("deleted %d after both tables reset", n)
	}
}

func TestDepletedBoundariesAndOwnership(t *testing.T) {
	db := testdb.New(t)
	now := time.Now().UnixMilli()
	clients := []model.ClientEntity{
		{UserId: 1, Name: "exact", TotalGB: 0.5, Up: 1 << 28, Down: 1 << 28},
		{UserId: 1, Name: "expired", ExpiryTime: now - 1},
		{UserId: 1, Name: "below", TotalGB: 0.5, Up: 1<<29 - 1},
		{UserId: 1, Name: "unlimited", Up: 1 << 40, ExpiryTime: -60000},
		{UserId: 1, Name: "future", ExpiryTime: now + 3600000},
		{UserId: 2, Name: "foreign", ExpiryTime: now - 1, TotalGB: 1, Down: 1 << 30},
	}
	if err := db.Create(&clients).Error; err != nil {
		t.Fatal(err)
	}
	svc := ClientService{}
	for _, want := range []int{2, 0} {
		n, restart, err := svc.DelDepletedClients(1)
		if err != nil || restart || n != want {
			t.Fatalf("want %d deleted, got %d restart=%v err=%v", want, n, restart, err)
		}
	}
	for i, c := range clients {
		var left int64
		if err := db.Model(&model.ClientEntity{}).Where("id = ?", c.Id).Count(&left).Error; err != nil || (left == 1) != (i >= 2) {
			t.Fatalf("%s left=%d err=%v", c.Name, left, err)
		}
	}
}

func TestDepletedContinuesAfterInboundFailure(t *testing.T) {
	db := testdb.New(t)
	bad := seedInbound(t, db, 14001, model.VLESS)
	good := seedInbound(t, db, 14002, model.VLESS)
	drop := seedClient(t, db, "expired")
	keep := seedClient(t, db, "survivor")
	if err := db.Model(drop).Update("expiry_time", 1).Error; err != nil {
		t.Fatal(err)
	}
	for _, m := range []model.ClientInboundMapping{{ClientId: drop.Id, InboundId: bad.Id}, {ClientId: drop.Id, InboundId: good.Id}, {ClientId: keep.Id, InboundId: good.Id}} {
		if err := db.Create(&m).Error; err != nil {
			t.Fatal(err)
		}
	}
	if err := db.Exec(`CREATE FUNCTION refuse_update() RETURNS trigger LANGUAGE plpgsql AS $$ BEGIN RAISE EXCEPTION 'inbound update rejected'; END $$`).Error; err != nil {
		t.Fatal(err)
	}
	if err := db.Exec(`CREATE TRIGGER refuse_update BEFORE UPDATE ON inbounds FOR EACH ROW WHEN (OLD.port = 14001) EXECUTE FUNCTION refuse_update()`).Error; err != nil {
		t.Fatal(err)
	}
	n, _, err := (&ClientService{}).DelDepletedClients(1)
	if n != 1 || err == nil || !strings.Contains(err.Error(), "inbound update rejected") {
		t.Fatalf("count=%d error=%v", n, err)
	}
	if err := db.First(good, good.Id).Error; err != nil || !strings.Contains(good.Settings, keep.Name) {
		t.Fatalf("second inbound not rebuilt: %s %v", good.Settings, err)
	}
}
