package service

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"sync"
	"testing"

	"github.com/konstpic/sharx-code/v2/database/testdb"
	"github.com/konstpic/sharx-code/v2/mesh/protocol"
)

func TestMeshAgentFailureMapping(t *testing.T) {
	err := meshAgentFailure(http.StatusUnprocessableEntity, []byte(`{"error":"unknown mesh operation"}`))
	if !errors.Is(err, protocol.ErrUnknownOperation) {
		t.Fatalf("422 unknown operation not mapped: %v", err)
	}
	for _, tc := range []struct {
		status int
		body   string
	}{
		{http.StatusNotFound, `{"error":"unknown mesh operation"}`},
		{http.StatusBadGateway, `{"error":"unknown mesh operation"}`},
		{http.StatusBadGateway, `<html>bad gateway</html>`},
		{http.StatusUnprocessableEntity, `{"error":"invalid etcd cluster"}`},
		{http.StatusInternalServerError, ``},
	} {
		err := meshAgentFailure(tc.status, []byte(tc.body))
		if err == nil || errors.Is(err, protocol.ErrUnknownOperation) {
			t.Errorf("%d %q mapped to sentinel: %v", tc.status, tc.body, err)
		}
	}
}

func TestMeshBridgeMapsOldParticipantResponse(t *testing.T) {
	db := testdb.New(t)
	t.Setenv("XUI_MESH_STATE_DIR", t.TempDir())
	if e := (&SettingService{}).SetMultiNodeMode(true); e != nil {
		t.Fatal(e)
	}
	var mu sync.Mutex
	status := http.StatusUnprocessableEntity
	body := `{"error":"unknown mesh operation"}`
	seen := 0
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		defer mu.Unlock()
		if r.URL.Path != "/api/v1/mesh" || r.Method != http.MethodPost {
			t.Errorf("unexpected request %s %s", r.Method, r.URL.Path)
		}
		seen++
		w.WriteHeader(status)
		_, _ = w.Write([]byte(body))
	}))
	defer srv.Close()
	n := seedNode(t, db, "test-node", srv.URL)
	payload := json.RawMessage(fmt.Sprintf(`{"uuid":"node-%d","operation":"etcd-sync","data":{"cluster":"n1=https://10.203.0.1:2391"}}`, n.Id))
	// Real production path: meshBridge maps the old image's 422 to the sentinel.
	if _, e := meshBridge(context.Background(), "mesh-agent", payload); !errors.Is(e, protocol.ErrUnknownOperation) {
		t.Fatalf("meshBridge did not map old participant error: %v", e)
	}
	mu.Lock()
	status, body = http.StatusNotFound, `{"error":"unknown mesh operation"}`
	mu.Unlock()
	if _, e := meshBridge(context.Background(), "mesh-agent", payload); e == nil || errors.Is(e, protocol.ErrUnknownOperation) {
		t.Fatalf("404 mapped to sentinel: %v", e)
	}
	mu.Lock()
	status, body = http.StatusBadGateway, "bad gateway"
	mu.Unlock()
	if _, e := meshBridge(context.Background(), "mesh-agent", payload); e == nil || errors.Is(e, protocol.ErrUnknownOperation) {
		t.Fatalf("502 mapped to sentinel: %v", e)
	}
	mu.Lock()
	defer mu.Unlock()
	if seen != 3 {
		t.Fatalf("requests seen = %d", seen)
	}
}
