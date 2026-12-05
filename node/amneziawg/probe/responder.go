package probe

import (
	"context"
	"encoding/hex"
	"encoding/json"
	"errors"
	"net"
	"net/http"
	"net/netip"
	"time"
)

// Serve runs on the existing client. The only possible HTTP destination is the
// configured tunnel gateway and the only possible commands are the fixed probes.
func Serve(ctx context.Context, iface string, local, worker netip.Addr) error {
	if iface == "" || !local.IsValid() || !worker.IsValid() || local == worker {
		return errors.New("invalid tunnel binding")
	}
	lc := net.ListenConfig{Control: bindDevice(iface)}
	pc, e := lc.ListenPacket(ctx, "udp", endpoint(local, CommandPort))
	if e != nil {
		return e
	}
	defer pc.Close()
	stop := context.AfterFunc(ctx, func() { pc.Close() })
	defer stop()
	tr := &http.Transport{DisableKeepAlives: true, DisableCompression: true, DialContext: (&net.Dialer{LocalAddr: &net.TCPAddr{IP: local.AsSlice()}, Control: bindDevice(iface)}).DialContext}
	defer tr.CloseIdleConnections()
	client := http.Client{Transport: tr, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	last := time.Time{}
	buf := make([]byte, 1351)
	for {
		n, remote, e := pc.ReadFrom(buf)
		if e != nil {
			return e
		}
		peer := remote.(*net.UDPAddr).AddrPort().Addr().Unmap()
		if peer != worker || n < 512 || string(buf[:4]) != magic {
			continue
		}
		var reply []byte
		switch buf[4] {
		case 'D':
			if n != 1200 && n != 1350 {
				continue
			}
			reply = []byte(hashHex(buf[:n]))
		case 'F':
			if n != 512 || time.Since(last) < time.Second {
				continue
			}
			last = time.Now()
			token := hex.EncodeToString(buf[5:37])
			started := time.Now()
			downloadCtx, cancel := context.WithTimeout(ctx, 6*time.Second)
			sn, sh := download(downloadCtx, &client, worker, token, "small", SmallBytes)
			n, h := download(downloadCtx, &client, worker, token, "file", FileBytes)
			cancel()
			receipt := Result{SmallOK: sn == SmallBytes && sh == smallHash(), FileBytes: n, SHA256: h, DurationMS: time.Since(started).Milliseconds()}
			data, _ := json.Marshal(receipt)
			reply = append(append([]byte{}, buf[5:37]...), data...)
		default:
			continue
		}
		if len(reply) <= n {
			pc.WriteTo(reply, remote)
		}
	}
}
