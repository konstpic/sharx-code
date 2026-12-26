package sub

import (
	"encoding/base64"
	"fmt"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"

	"github.com/gin-gonic/gin"
	"github.com/konstpic/sharx-code/v2/database/model"
	"github.com/konstpic/sharx-code/v2/database/testdb"
	"github.com/konstpic/sharx-code/v2/web/service"
)

func TestSubscriptionRequestIsolation(t *testing.T) {
	w := world{db: testdb.New(t), clients: map[string]*model.ClientEntity{}, in: map[string]*model.Inbound{}}
	if err := (&service.SettingService{}).SetBundlesEnabled(false); err != nil {
		t.Fatal(err)
	}
	ib := w.inbound(t, "tcp", 14001, model.VLESS)
	w.client(t, "parallel", true, "tcp")
	ib.Settings = `{"decryption":"none","clients":[{"email":"parallel","enable":true,"subId":"sub-parallel","id":"11111111-2222-3333-4444-000000000001"}]}`
	if err := w.db.Save(ib).Error; err != nil {
		t.Fatal(err)
	}
	router := gin.New()
	NewSUBController(router.Group("/"), "/sub/", "/json/", true, "")
	start := make(chan struct{})
	var wg sync.WaitGroup
	for i := range 8 {
		wg.Go(func() {
			host := fmt.Sprintf("host-%d.example.org", i)
			path := "/sub/sub-parallel?format=base64"
			if i%2 == 1 {
				path = "/json/sub-parallel"
			}
			req := httptest.NewRequest("GET", "https://"+host+path, nil)
			req.Header.Set("User-Agent", "v2rayNG/1.9")
			out := httptest.NewRecorder()
			<-start
			router.ServeHTTP(out, req)
			body := out.Body.String()
			if i%2 == 0 {
				raw, err := base64.StdEncoding.DecodeString(body)
				if err != nil {
					t.Errorf("%s: %v (status %d)", host, err, out.Code)
					return
				}
				body = string(raw)
			}
			if out.Code != 200 || !strings.Contains(body, host) {
				t.Errorf("%s: status=%d body=%.350s", host, out.Code, body)
			}
		})
	}
	close(start)
	wg.Wait()
}
