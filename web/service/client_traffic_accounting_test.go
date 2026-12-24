package service

import (
	"context"
	"sync/atomic"
	"testing"
	"time"

	"github.com/konstpic/sharx-code/v2/database/model"
	"github.com/konstpic/sharx-code/v2/database/testdb"
	"github.com/konstpic/sharx-code/v2/xray"
	"gorm.io/gorm"
)

func checkAccounting(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}

func TestAuditResetDuringCollection(t *testing.T) {
	db := testdb.New(t)
	c := seedClient(t, db, "reset")
	checkAccounting(t, db.Model(c).Updates(map[string]any{"up": 100, "all_time": 100}).Error)
	var fired atomic.Bool
	s := &ClientService{}
	// Pause this transaction immediately after the collector reads the client row.
	// Use a separate database connection for the admin's reset.
	ctx, cancel := context.WithTimeout(context.Background(), 8*time.Second)
	defer cancel()
	var resetErr error
	checkAccounting(t, db.Callback().Query().After("gorm:query").Register("audit:reset", func(q *gorm.DB) {
		if q.Statement.Table != "client_entities" || q.RowsAffected != 1 || !fired.CompareAndSwap(false, true) {
			return
		}
		_, resetErr = s.ResetClientTraffic(c.UserId, c.Id)
	}))
	err := db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		_, _, e := s.AddClientTraffic(tx, []*xray.ClientTraffic{{Email: c.Name, Down: 10}}, &InboundService{})
		return e
	})
	checkAccounting(t, err)
	checkAccounting(t, resetErr)
	if !fired.Load() {
		t.Fatal("interleaving did not run")
	}
	var out model.ClientEntity
	checkAccounting(t, db.First(&out, c.Id).Error)
	if out.Up != 10 || out.AllTime != 10 {
		t.Errorf("traffic after reset = %d, all_time = %d, want only the new 10 bytes", out.Up, out.AllTime)
	}
}

func TestAuditResetRollback(t *testing.T) {
	db := testdb.New(t)
	c := seedClient(t, db, "reset-failure")
	n := seedNode(t, db, "worker", "http://example.test")
	checkAccounting(t, db.Model(c).Updates(map[string]any{"up": 100, "all_time": 100, "status": "expired_traffic"}).Error)
	checkAccounting(t, db.Create(&model.ClientNodeTraffic{ClientId: c.Id, NodeId: n.Id, Down: 100}).Error)
	// Reproduce a failed delete in this test's disposable schema only.
	checkAccounting(t, db.Exec("CREATE FUNCTION fail_audit_delete() RETURNS trigger LANGUAGE plpgsql AS $$ BEGIN RAISE EXCEPTION 'fixture failure'; END; $$").Error)
	checkAccounting(t, db.Exec("CREATE TRIGGER audit_delete BEFORE DELETE ON client_node_traffics FOR EACH ROW EXECUTE FUNCTION fail_audit_delete()").Error)
	svc := &ClientService{}
	for _, tc := range []struct {
		name  string
		reset func() (bool, error)
	}{
		{"single", func() (bool, error) { return svc.ResetClientTraffic(c.UserId, c.Id) }},
		{"system", func() (bool, error) { return svc.ResetClientTrafficSystem(c.Id) }},
		{"bulk", func() (bool, error) { return svc.BulkResetTraffic(c.UserId, []int{c.Id}) }},
		{"all", func() (bool, error) { return svc.ResetAllClientTraffics(c.UserId) }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			_, e := tc.reset()
			var out model.ClientEntity
			checkAccounting(t, db.First(&out, c.Id).Error)
			var count int64
			checkAccounting(t, db.Model(&model.ClientNodeTraffic{}).Where("client_id=?", c.Id).Count(&count).Error)
			if e == nil || out.Up != 100 || out.AllTime != 100 || count != 1 || out.LastTrafficResetTime != 0 || out.Status != "expired_traffic" {
				t.Errorf("reset error=%v, up=%d, all_time=%d, status=%s, timestamp=%d, node rows=%d; want error and rollback", e, out.Up, out.AllTime, out.Status, out.LastTrafficResetTime, count)
			}
		})
	}
}

func TestTrafficCalendarResetAfterCollector(t *testing.T) {
	db := testdb.New(t)
	c := seedClient(t, db, "calendar")
	ib := seedInbound(t, db, 47880, model.VLESS)
	n := seedNode(t, db, "stats", "http://example.test")
	checkAccounting(t, db.Create(&model.ClientInboundMapping{ClientId: c.Id, InboundId: ib.Id}).Error)
	checkAccounting(t, db.Create(&model.InboundNodeMapping{InboundId: ib.Id, NodeId: n.Id}).Error)
	ctx, cancel := context.WithTimeout(context.Background(), 8*time.Second)
	defer cancel()
	svc := &ClientService{}
	tx := db.WithContext(ctx).Begin()
	defer tx.Rollback()
	_, _, err := svc.addMappedClientTraffic(tx, []*xray.ClientTraffic{{Email: c.Name, Down: 10}}, []perNodeClientDelta{{Email: c.Name, NodeId: n.Id, Down: 10}})
	checkAccounting(t, err)
	started := make(chan struct{})
	done := make(chan error, 1)
	var fired atomic.Bool
	checkAccounting(t, db.Callback().Query().Before("gorm:query").Register("test:reset-started", func(q *gorm.DB) {
		if q.Statement.Table == "client_entities" && fired.CompareAndSwap(false, true) {
			close(started)
		}
	}))
	go func() {
		_, err := svc.ResetClientTrafficSystem(c.Id)
		done <- err
	}()
	select {
	case <-started:
	case <-ctx.Done():
		t.Fatal(ctx.Err())
	}
	checkAccounting(t, tx.Commit().Error)
	select {
	case err := <-done:
		checkAccounting(t, err)
	case <-ctx.Done():
		t.Fatal(ctx.Err())
	}
	var out model.ClientEntity
	checkAccounting(t, db.First(&out, c.Id).Error)
	var count int64
	checkAccounting(t, db.Model(&model.ClientNodeTraffic{}).Where("client_id=?", c.Id).Count(&count).Error)
	if out.Up != 0 || out.Down != 0 || out.AllTime != 0 || out.LastTrafficResetTime == 0 || count != 0 {
		t.Errorf("up=%d, down=%d, all_time=%d, timestamp=%d, node rows=%d; incomplete calendar reset", out.Up, out.Down, out.AllTime, out.LastTrafficResetTime, count)
	}
}

func TestTrafficQuotaHistoryAndStatus(t *testing.T) {
	db := testdb.New(t)
	c := seedClient(t, db, "last-byte")
	ib := seedInbound(t, db, 47881, model.VLESS)
	checkAccounting(t, db.Create(&model.ClientInboundMapping{ClientId: c.Id, InboundId: ib.Id}).Error)
	const limit = 1 << 30
	checkAccounting(t, db.Model(c).Updates(map[string]any{"up": limit - 3, "total_gb": 1, "all_time": limit - 3}).Error)
	for tick := range 2 {
		disable, _, err := (&ClientService{}).AddClientTraffic(db, []*xray.ClientTraffic{{Email: c.Name, InboundId: ib.Id, Up: 1 << 40, Down: 1 << 40}}, nil)
		checkAccounting(t, err)
		if len(disable) != 1-tick {
			t.Fatalf("tick %d disabled %d clients", tick, len(disable))
		}
	}
	var got model.ClientEntity
	checkAccounting(t, db.First(&got, c.Id).Error)
	var total int64
	checkAccounting(t, db.Model(&model.TrafficHistoryBucket{}).Select("COALESCE(SUM(up+down),0)").Where("kind='client' AND entity_id=? AND resolution=60 AND node_id=-1", c.Id).Scan(&total).Error)
	if total != 3 || got.Up != limit-1 || got.Down != 1 || got.Status != "expired_traffic" || got.AllTime != limit {
		t.Errorf("history=%d, up=%d, down=%d, all_time=%d, status=%s", total, got.Up, got.Down, got.AllTime, got.Status)
	}
}

func TestTrafficHysteriaFallbackMixedUsers(t *testing.T) {
	db := testdb.New(t)
	ib := seedInbound(t, db, 47882, model.Hysteria2)
	c := seedClient(t, db, "fallback")
	other := seedClient(t, db, "other")
	checkAccounting(t, db.Create(&model.ClientInboundMapping{ClientId: c.Id, InboundId: ib.Id}).Error)
	svc := &InboundService{}
	apply := func(delta int64, users ...*xray.ClientTraffic) {
		t.Helper()
		err, _ := svc.AddTraffic([]*xray.Traffic{{Tag: ib.Tag, IsInbound: true, Down: delta}}, users)
		checkAccounting(t, err)
	}
	apply(200, &xray.ClientTraffic{Email: other.Name, Up: 10})
	apply(100)
	apply(250, &xray.ClientTraffic{Email: c.Name, Down: 20})
	apply(350, &xray.ClientTraffic{Email: c.UUID, Down: 30})
	checkAccounting(t, db.Create(&model.ClientInboundMapping{ClientId: other.Id, InboundId: ib.Id}).Error)
	apply(500)
	checkAccounting(t, db.First(c, c.Id).Error)
	checkAccounting(t, db.First(other, other.Id).Error)
	if c.AllTime != 350 || other.AllTime != 10 {
		t.Errorf("fallback=%d, other=%d, want 350 and 10", c.AllTime, other.AllTime)
	}
}

func TestTrafficResetRejectsStaleExpiry(t *testing.T) {
	db := testdb.New(t)
	c := seedClient(t, db, "expired")
	checkAccounting(t, db.Model(c).Updates(map[string]any{"up": 1 << 30, "all_time": 1 << 30, "total_gb": 1}).Error)
	checkAccounting(t, db.First(c, c.Id).Error)
	_, err := (&ClientService{}).ResetClientTraffic(c.UserId, c.Id)
	checkAccounting(t, err)
	refreshClientExpiry(db, c)
	var out model.ClientEntity
	checkAccounting(t, db.First(&out, c.Id).Error)
	if out.Status != "active" {
		t.Errorf("stale list read set status to %s after reset", out.Status)
	}
}
