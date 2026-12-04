package service

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/konstpic/sharx-code/v2/database/model"
	"github.com/konstpic/sharx-code/v2/database/testdb"
)

func TestAssistantTunnelListenerReportsEvidence(t *testing.T) {
	db := testdb.New(t)
	if err := db.Create(&model.PanelPairing{Id: 1, AuthSecret: "fixture-local-worker-pairing"}).Error; err != nil {
		t.Fatal(err)
	}
	const tag = "private tag?a=b&c"
	response := `{"configStatus":"present","socketStatus":"observed","transport":"tcp"}`
	code := http.StatusOK
	api := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != "GET" || r.URL.Path != "/api/v1/inbound-listener" || len(r.URL.Query()) != 1 || r.URL.Query().Get("tag") != tag {
			t.Error("wrong request")
		}
		w.WriteHeader(code)
		fmt.Fprint(w, response)
	}))
	defer api.Close()
	node := model.Node{Address: api.URL, Enable: true}
	check := func(want string) {
		t.Helper()
		got := assistantTunnelListener(context.Background(), &node, tag, "en")
		if !strings.Contains(got, want) || strings.Contains(got, tag) {
			t.Error(got)
		}
	}
	check("owns the matching TCP socket")
	response = `{"configStatus":"present","socketStatus":"not_observed","transport":"udp"}`
	check("no matching UDP socket")
	response = `{"configStatus":"absent"}`
	check("does not contain this inbound")
	code = http.StatusNotFound
	check("unavailable")
}
