package api

import (
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/golang-jwt/jwt/v5"
	"github.com/konstpic/sharx-code/v2/node/auth"
	nodexray "github.com/konstpic/sharx-code/v2/node/xray"
	core "github.com/konstpic/sharx-code/v2/xray"
)

func listenerTestAPI(t *testing.T, m *nodexray.Manager) func(string, bool) (int, nodexray.InboundListenerStatus) {
	t.Helper()
	var key [32]byte
	if _, err := rand.Read(key[:]); err != nil {
		t.Fatal(err)
	}
	pair := &auth.Bundle{AuthSecret: hex.EncodeToString(key[:])}
	s := Server{xrayManager: m, pairing: pair}
	token, err := jwt.NewWithClaims(jwt.SigningMethodHS256, jwt.RegisteredClaims{Issuer: auth.JWTIssuer, Audience: jwt.ClaimStrings{auth.JWTAudience}, ExpiresAt: jwt.NewNumericDate(time.Now().Add(time.Minute))}).SignedString([]byte(pair.AuthSecret))
	if err != nil {
		t.Fatal(err)
	}
	r := gin.New()
	r.Use(s.authMiddleware())
	r.GET("/api/v1/inbound-listener", s.inboundListener)
	return func(query string, authorized bool) (int, nodexray.InboundListenerStatus) {
		req := httptest.NewRequest(http.MethodGet, "/api/v1/inbound-listener?"+query, nil)
		if authorized {
			req.Header.Set("Authorization", "Bearer "+token)
		}
		w := httptest.NewRecorder()
		r.ServeHTTP(w, req)
		var status nodexray.InboundListenerStatus
		if err := json.Unmarshal(w.Body.Bytes(), &status); err != nil {
			t.Fatal(err)
		}
		return w.Code, status
	}
}

func TestInboundListenerAccess(t *testing.T) {
	request := listenerTestAPI(t, &nodexray.Manager{})
	for _, q := range []string{"", "tag=", "tag=x&tag=y", "tag=x&port=80", "tag=%0A"} {
		if code, _ := request(q, true); code != 400 {
			t.Fatalf("%q: %d", q, code)
		}
	}
	if code, _ := request("tag=user", false); code != 401 {
		t.Fatal(code)
	}
	if code, r := request("tag=user", true); code != 200 || r.ConfigStatus != "unknown" || r.SocketStatus != "unknown" {
		t.Fatal(code, r)
	}
}

// Run inside a dedicated Linux test namespace with a real, operator-provided binary.
func TestInboundListenerIsolatedXray(t *testing.T) {
	source := os.Getenv("SHARX_TEST_ISOLATED_XRAY")
	if source == "" {
		t.Skip("requires an isolated Linux namespace and a supplied Xray executable")
	}
	bin := t.TempDir()
	t.Setenv("XUI_BIN_FOLDER", bin)
	if err := os.Symlink(source, filepath.Join(bin, core.GetBinaryName())); err != nil {
		t.Fatal(err)
	}
	m := &nodexray.Manager{}
	err := m.ApplyConfig([]byte(`{"log":{"loglevel":"warning"},"inbounds":[{"tag":"test-listener","listen":"127.0.0.1","port":19841,"protocol":"vless","settings":{"clients":[],"decryption":"none"}}],"outbounds":[{"protocol":"freedom","tag":"direct"}]}`))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = m.Stop() })
	request := listenerTestAPI(t, m)
	until := time.Now().Add(5 * time.Second)
	for {
		code, r := request("tag=test-listener", true)
		if code == 200 && r.ConfigStatus == "present" && r.SocketStatus == "observed" && r.Transport == "tcp" {
			break
		}
		if time.Now().After(until) {
			t.Fatalf("HTTP %d, listener %+v", code, r)
		}
		time.Sleep(50 * time.Millisecond)
	}
	for _, q := range []string{"tag=api", "tag=unknown"} {
		if code, r := request(q, true); code != 200 || r.ConfigStatus != "absent" || r.SocketStatus != "unknown" {
			t.Fatal(code, r)
		}
	}
	p := m.GetProcess()
	if p.RunningPID() <= 0 {
		t.Fatal("missing supervised PID")
	}
	if err := m.Stop(); err != nil {
		t.Fatal(err)
	}
	deadline := time.Now().Add(time.Second)
	for p.RunningPID() != 0 && time.Now().Before(deadline) {
		time.Sleep(10 * time.Millisecond)
	}
	if p.RunningPID() != 0 {
		t.Fatal("PID still reported after exit")
	}
	if code, r := request("tag=test-listener", true); code != 200 || r.ConfigStatus != "unknown" || r.SocketStatus != "unknown" {
		t.Fatal(code, r)
	}

}
