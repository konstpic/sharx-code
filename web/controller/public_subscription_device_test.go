package controller

import (
	"fmt"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"
	"github.com/konstpic/sharx-code/v2/database/model"
	"github.com/konstpic/sharx-code/v2/database/testdb"
)

func TestPublicSubscriptionDeviceDelete(t *testing.T) {
	db := testdb.New(t)
	owner := model.ClientEntity{Name: "owner", SubID: "owner-sub", Enable: true}
	other := model.ClientEntity{Name: "other", SubID: "other-sub", Enable: true}
	blocked := int64(100)
	for _, client := range []*model.ClientEntity{&owner, &other} {
		if err := db.Create(client).Error; err != nil {
			t.Fatal(err)
		}
	}
	rows := []model.ClientHWID{{ClientId: owner.Id, HWID: "active"}, {ClientId: owner.Id, HWID: "blocked", BlockedAt: &blocked}, {ClientId: other.Id, HWID: "foreign"}}
	if err := db.Create(&rows).Error; err != nil {
		t.Fatal(err)
	}
	router := gin.New()
	router.POST("/", publicSubscriptionDeviceDelete())
	for _, tc := range []struct{ id, want int }{{0, 400}, {rows[1].Id, 404}, {rows[2].Id, 404}, {rows[0].Id, 200}, {rows[0].Id, 404}} {
		req := httptest.NewRequest("POST", "/", strings.NewReader(fmt.Sprintf(`{"subId":"owner-sub","deviceId":%d}`, tc.id)))
		req.Header.Set("Content-Type", "application/json")
		w := httptest.NewRecorder()
		router.ServeHTTP(w, req)
		if w.Code != tc.want {
			t.Fatalf("device %d: got %d (%s), want %d", tc.id, w.Code, w.Body, tc.want)
		}
	}
	var count int64
	if err := db.Model(&model.ClientHWID{}).Where("id IN ?", []int{rows[1].Id, rows[2].Id}).Count(&count).Error; err != nil || count != 2 {
		t.Fatalf("protected devices left: %d, err: %v", count, err)
	}
}
