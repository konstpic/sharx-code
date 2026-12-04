package service

import (
	"context"
	"net/netip"
	"strings"
	"testing"
	"time"

	"github.com/konstpic/sharx-code/v2/database/model"
	"github.com/konstpic/sharx-code/v2/database/testdb"
)

func TestIncidentUDPHistoryIsolationAndComparison(t *testing.T) {
	db := testdb.New(t)
	ctx := context.Background()
	if err := (&SettingService{}).SetMultiNodeMode(true); err != nil {
		t.Fatal(err)
	}
	node := model.Node{Name: "unit worker", Address: "http://private-worker.example:8080", AuthMode: "pairing", Enable: true}
	if err := db.Create(&node).Error; err != nil {
		t.Fatal(err)
	}
	key, err := incidentUDPEndpointKey(ctx, node.Id)
	if err != nil {
		t.Fatal(err)
	}
	ip := netip.MustParseAddr("192.0.2.1")
	peer := udpObservedFingerprint(ip, netip.MustParseAddrPort("192.0.2.2:8080"))
	other := udpObservedFingerprint(ip, netip.MustParseAddrPort("192.0.2.3:8080"))
	start := time.Date(2030, 1, 1, 0, 0, 0, 0, time.UTC)
	save := func(owner, i int, which, status string, replies int) {
		t.Helper()
		r := NodeUDPMeasurement{NodeID: node.Id, Status: status, StartedAt: start.Add(time.Duration(i) * time.Minute), Sent: 8, Received: replies, udpRegisteredKey: key, udpPeerKey: which}
		for j := 0; j < 8; j++ {
			p := NodeUDPSample{Sequence: j, SentAt: r.StartedAt.Add(time.Duration(j) * 300 * time.Millisecond)}
			if j < replies {
				v := float64(10 + j)
				p.RTTMs = &v
			}
			r.Samples = append(r.Samples, p)
		}
		if err := saveIncidentUDP(ctx, owner, r); err != nil {
			t.Fatal(err)
		}
	}
	report := func(owner int) string {
		t.Helper()
		s, e := incidentUDPHistory(ctx, owner, node.Id, "ru")
		if e != nil {
			t.Fatal(e)
		}
		return s
	}
	save(1, 1, peer, "complete", 7)
	first := report(1)
	for _, want := range []string{"7/8", "12.5%", "1.00 мс (6 пар)"} {
		if !strings.Contains(first, want) {
			t.Fatalf("first: missing %s: %s", want, first)
		}
	}
	if strings.Contains(first, "private-worker") || !strings.Contains(report(2), "нет сохранённых") {
		t.Fatal("account or endpoint leaked")
	}
	save(1, 2, other, "complete", 1)
	save(2, 3, peer, "complete", 3)
	save(1, 4, peer, "complete", 8)
	latest := report(1)
	if !strings.Contains(latest, "12.5% → 0.0% (-12.5 п. п.)") || strings.Contains(latest, "1/8") || strings.Contains(latest, "3/8") {
		t.Fatal(latest)
	}
	save(1, 5, peer, "no_response", 0)
	unknown := report(1)
	if !strings.Contains(unknown, "Доля без эха неизвестна") || !strings.Contains(unknown, "Для сравнения долей") || strings.Contains(unknown, "100.0%") {
		t.Fatal(unknown)
	}
	if err := db.Model(&node).Update("address", "http://changed.example:8080").Error; err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(report(1), "нет сохранённых") {
		t.Fatal("old registration reused")
	}
	for i := 6; i < 36; i++ {
		save(1, i, peer, "complete", 7)
	}
	save(1, 35, peer, "complete", 7)
	var count int64
	if err := db.Table("assistant_udp_measurements").Where("owner_id=1 AND node_id=?", node.Id).Count(&count).Error; err != nil || count != 24 {
		t.Fatalf("retention=%d error=%v", count, err)
	}
	if err := db.Table("assistant_udp_measurements").Where("owner_id=2 AND node_id=?", node.Id).Count(&count).Error; err != nil || count != 1 {
		t.Fatal("retention crossed account boundary")
	}
}

func TestIncidentUDPHistoryFingerprint(t *testing.T) {
	if udpRegistrationFingerprint("http://HOST") != udpRegistrationFingerprint("http://host:80/") || udpRegistrationFingerprint("http://host") == udpRegistrationFingerprint("https://host") || udpRegistrationFingerprint("http://name:password@host") != "" {
		t.Fatal("registration fingerprint")
	}
	local := netip.MustParseAddr("127.0.0.1")
	remote := netip.MustParseAddrPort("192.0.2.2:80")
	if udpObservedFingerprint(local, remote) == udpObservedFingerprint(netip.MustParseAddr("127.0.0.2"), remote) {
		t.Fatal("source IP change was ignored")
	}
}
