package service

import (
	"context"
	"encoding/binary"
	"strings"
	"testing"

	"github.com/konstpic/sharx-code/v2/database/model"
	"github.com/konstpic/sharx-code/v2/database/testdb"
)

func TestIncidentMTProtoReply(t *testing.T) {
	le := binary.LittleEndian
	nonce := [16]byte{1, 2, 3}
	valid := make([]byte, 20+64)
	le.PutUint32(valid[16:], 64)
	le.PutUint32(valid[20:], 0x05162463)
	copy(valid[24:], nonce[:])
	valid[56] = 8
	le.PutUint32(valid[68:], 0x1cb5c415)
	le.PutUint32(valid[72:], 1)
	if !telemtValidPQ(valid, nonce) {
		t.Fatal("valid matching resPQ rejected")
	}
	for _, edit := range []func([]byte){
		func(b []byte) { b[24] ^= 1 }, func(b []byte) { b[20] ^= 1 }, func(b []byte) { b[0] = 1 }, func(b []byte) { b[16] = 255 }, func(b []byte) { b[72] = 255 }, func(b []byte) { b[68] = 0 },
	} {
		b := append([]byte(nil), valid...)
		edit(b)
		if telemtValidPQ(b, nonce) {
			t.Fatal("malformed response accepted")
		}
	}
	if telemtValidPQ(valid[:70], nonce) {
		t.Fatal("short response accepted")
	}
}
func TestIncidentTelemtRejectsForeignAssignment(t *testing.T) {
	db := testdb.New(t)
	ib := seedInbound(t, db, 47847, model.Telemt)
	c := model.ClientEntity{UserId: ib.UserId + 1, Name: "telemt-other-test", Enable: true}
	if e := db.Create(&c).Error; e != nil {
		t.Fatal(e)
	}
	if e := db.Create(&model.ClientInboundMapping{ClientId: c.Id, InboundId: ib.Id, TelemtSecret: strings.Repeat("a", 32)}).Error; e != nil {
		t.Fatal(e)
	}
	if e := (&SettingService{}).SetMultiNodeMode(false); e != nil {
		t.Fatal(e)
	}
	report := inspectTelemtIncident(context.Background(), ib.UserId, AssistantStep{InboundID: ib.Id, ClientID: c.Id, measurementLang: "en"}, ib)
	if !strings.Contains(report, "Assigned client unavailable") || strings.Contains(report, c.Name) || strings.Contains(report, "TCP from the panel") {
		t.Fatal(report)
	}
}
