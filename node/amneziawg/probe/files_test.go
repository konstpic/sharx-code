package probe

import (
	"io"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"sync/atomic"
	"testing"
)

func TestAWGOriginPinnedPeerTokenAndFile(t *testing.T) {
	if hashHex(artifact()) != FileSHA256 {
		t.Fatal("the published reference digest changed")
	}
	peer := netip.MustParseAddr("10.47.0.2")
	var su, lu atomic.Bool
	var written atomic.Int64
	for _, tc := range []struct {
		source, token, path string
		code                int
	}{{"10.47.0.3:1234", "proof", "/file", 404}, {"10.47.0.2:1111", "wrong", "/file", 404}, {"10.47.0.2:1111", "proof", "/other", 404}, {"10.47.0.2:1111", "proof", "/small", 200}, {"10.47.0.2:1111", "proof", "/file", 200}, {"10.47.0.2:1111", "proof", "/file", 404}} {
		req := httptest.NewRequest(http.MethodGet, "http://tunnel.invalid"+tc.path, nil)
		req.RemoteAddr = tc.source
		req.Header.Set("X-SharX-Probe", tc.token)
		w := httptest.NewRecorder()
		serveOrigin(w, req, peer, "proof", &su, &lu, &written)
		resp := w.Result()
		data, _ := io.ReadAll(resp.Body)
		resp.Body.Close()
		if resp.StatusCode != tc.code {
			t.Fatal(resp.StatusCode, tc.path)
		}
		if resp.StatusCode == 200 && tc.path == "/file" && (hashHex(data) != FileSHA256 || written.Load() != FileBytes) {
			t.Fatal("wrong full artifact")
		}
	}
}
