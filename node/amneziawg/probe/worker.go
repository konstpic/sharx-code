package probe

import (
	"bytes"
	"context"
	"encoding/hex"
	"encoding/json"
	"net"
	"net/http"
	"net/netip"
	"sync/atomic"
	"time"
)

// Run is limited to a single in-tunnel peer resolved from the live AWG interface.
func Run(ctx context.Context, iface string, local, peer netip.Addr) Result {
	r := Result{Status: "unavailable"}
	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	d := net.Dialer{Control: bindDevice(iface), LocalAddr: &net.UDPAddr{IP: local.AsSlice()}}
	udp, err := d.DialContext(ctx, "udp", endpoint(peer, CommandPort))
	if err != nil {
		return r
	}
	defer udp.Close()
	stop := context.AfterFunc(ctx, func() { udp.Close() })
	defer stop()
	exchange := func(msg []byte, budget time.Duration) []byte {
		deadline := time.Now().Add(budget)
		if d, ok := ctx.Deadline(); ok && d.Before(deadline) {
			deadline = d
		}
		udp.SetDeadline(deadline)
		if _, e := udp.Write(msg); e != nil {
			return nil
		}
		reply := make([]byte, 513)
		n, e := udp.Read(reply)
		if e != nil || n > 512 {
			return nil
		}
		return reply[:n]
	}
	datagram := func(n int) bool {
		msg, e := newPacket('D', n)
		if e != nil {
			return false
		}
		return string(exchange(msg, 650*time.Millisecond)) == hashHex(msg)
	}
	r.SmallDatagramOK = datagram(1200)
	if !r.SmallDatagramOK {
		r.Status = "responder_unavailable"
		return r
	}
	r.LargeDatagramOK = datagram(1350)
	msg, e := newPacket('F', 512)
	if e != nil {
		return r
	}
	token := hex.EncodeToString(msg[5:37])
	lc := net.ListenConfig{Control: bindDevice(iface)}
	listener, e := lc.Listen(ctx, "tcp", endpoint(local, OriginPort))
	if e != nil {
		r.Status = "origin_unavailable"
		return r
	}
	var smallUsed, largeUsed atomic.Bool
	var written atomic.Int64
	srv := http.Server{ReadHeaderTimeout: 2 * time.Second, WriteTimeout: 7 * time.Second, MaxHeaderBytes: 4096, Handler: http.HandlerFunc(func(w http.ResponseWriter, q *http.Request) {
		serveOrigin(w, q, peer, token, &smallUsed, &largeUsed, &written)
	})}
	defer srv.Close()
	go srv.Serve(listener)
	reply := exchange(msg, 7*time.Second)
	if len(reply) <= 32 || !bytes.Equal(reply[:32], msg[5:37]) {
		r.Status = "receipt_unavailable"
		return r
	}
	var got Result
	if json.Unmarshal(reply[32:], &got) != nil || got.FileBytes < 0 || got.FileBytes > FileBytes || got.DurationMS < 0 || got.DurationMS > 7500 {
		return r
	}
	r.SmallOK = got.SmallOK && smallUsed.Load()
	r.FileBytes = got.FileBytes
	r.DurationMS = got.DurationMS
	switch {
	case r.SmallOK && largeUsed.Load() && got.FileBytes == FileBytes && written.Load() == FileBytes && got.SHA256 == FileSHA256:
		r.Status = "verified"
		r.SHA256 = FileSHA256
	case r.SmallOK && largeUsed.Load() && got.FileBytes > 0 && got.FileBytes < FileBytes:
		r.Status = "partial"
	default:
		r.Status = "not_verified"
	}
	return r
}
