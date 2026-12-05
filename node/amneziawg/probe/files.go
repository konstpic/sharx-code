package probe

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/binary"
	"encoding/hex"
	"io"
	"net"
	"net/http"
	"net/netip"
	"strconv"
	"sync"
	"sync/atomic"
	"time"
)

const (
	FileBytes   = 1 << 20
	SmallBytes  = 512
	CommandPort = 47189
	OriginPort  = 47190
)

var artifact = sync.OnceValue(func() []byte {
	data := make([]byte, FileBytes)
	var seed [40]byte
	copy(seed[:], "SharX AWG diagnostic artifact v1")
	for offset := 0; offset < len(data); offset += 32 {
		binary.BigEndian.PutUint64(seed[32:], uint64(offset))
		block := sha256.Sum256(seed[:])
		copy(data[offset:], block[:])
	}
	return data
})

func hashHex(b []byte) string { h := sha256.Sum256(b); return hex.EncodeToString(h[:]) }

const FileSHA256 = "86178e111601f019a7cc90f59d150b3d0ce11f13991978fbace03bbf43e55ea0"

var smallHash = sync.OnceValue(func() string { return hashHex(artifact()[:SmallBytes]) })

type Result struct {
	SmallOK         bool   `json:"smallOK"`
	SmallDatagramOK bool   `json:"smallDatagramOK"`
	LargeDatagramOK bool   `json:"largeDatagramOK"`
	Status          string `json:"status"`
	FileBytes       int64  `json:"fileBytes"`
	SHA256          string `json:"sha256,omitempty"`
	DurationMS      int64  `json:"durationMs"`
}

const magic = "SXP1"

func endpoint(a netip.Addr, p int) string { return net.JoinHostPort(a.String(), strconv.Itoa(p)) }
func newPacket(op byte, n int) ([]byte, error) {
	p := make([]byte, n)
	if _, err := rand.Read(p); err != nil {
		return nil, err
	}
	copy(p, magic)
	p[4] = op
	return p, nil
}

// ServeOrigin exposes only the two immutable objects to the selected tunnel IP
// once each. The random per-attempt header prevents unsolicited downloads.
func serveOrigin(w http.ResponseWriter, r *http.Request, peer netip.Addr, token string, smallUsed, largeUsed *atomic.Bool, delivered *atomic.Int64) {
	remote, err := netip.ParseAddrPort(r.RemoteAddr)
	if err != nil || remote.Addr().Unmap() != peer || r.Method != "GET" || subtle.ConstantTimeCompare([]byte(r.Header.Get("X-SharX-Probe")), []byte(token)) != 1 {
		http.NotFound(w, r)
		return
	}
	var b []byte
	switch r.URL.Path {
	case "/small":
		if smallUsed.Swap(true) {
			http.NotFound(w, r)
			return
		}
		b = artifact()[:SmallBytes]
	case "/file":
		if largeUsed.Swap(true) {
			http.NotFound(w, r)
			return
		}
		b = artifact()
	default:
		http.NotFound(w, r)
		return
	}
	w.Header().Set("Content-Length", strconv.Itoa(len(b)))
	w.Header().Set("Content-Type", "application/octet-stream")
	w.Header().Set("Cache-Control", "no-store")
	if len(b) == SmallBytes {
		w.Write(b)
		return
	}
	for offset := 0; offset < 2048; offset += 256 {
		n, e := w.Write(b[offset : offset+256])
		delivered.Add(int64(n))
		if e != nil {
			return
		}
		if e = http.NewResponseController(w).Flush(); e != nil {
			return
		}
		select {
		case <-r.Context().Done():
			return
		case <-time.After(35 * time.Millisecond):
		}
	}
	n, _ := w.Write(b[2048:])
	delivered.Add(int64(n))
}

func download(ctx context.Context, client *http.Client, addr netip.Addr, token, path string, limit int64) (int64, string) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, "http://"+endpoint(addr, OriginPort)+"/"+path, nil)
	if err != nil {
		return 0, ""
	}
	req.Header.Set("X-SharX-Probe", token)
	r, err := client.Do(req)
	if err != nil {
		return 0, ""
	}
	defer r.Body.Close()
	if r.StatusCode != http.StatusOK || r.ContentLength != limit {
		return 0, ""
	}
	h := sha256.New()
	n, e := io.Copy(h, io.LimitReader(r.Body, limit+1))
	if e != nil || n != limit {
		return n, ""
	}
	return n, hex.EncodeToString(h.Sum(nil))
}
