package api

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"sync"
	"sync/atomic"
	"testing"

	"github.com/konstpic/sharx-code/v2/node/amneziawg"
	"github.com/konstpic/sharx-code/v2/node/telemt"
	"github.com/konstpic/sharx-code/v2/node/xray"
)

// Exercise the actual managers without installing binaries or touching host
// interfaces. Only the fixture executables are visible through PATH.
func sidecarStatsFixture(t *testing.T, kind string) (*Server, func(int64)) {
	t.Helper()
	if runtime.GOOS == "windows" {
		t.Skip("sidecar fixtures require a POSIX shell")
	}
	d := t.TempDir()
	t.Setenv("SHARX_NODE_DATA_DIR", d)
	s := &Server{xrayManager: &xray.Manager{}}
	script := func(name, body string) string {
		t.Helper()
		path := filepath.Join(d, name)
		if err := os.WriteFile(path, []byte("#!/bin/sh\n"+body+"\n"), 0700); err != nil {
			t.Fatal(err)
		}
		return path
	}
	sleep, err := exec.LookPath("sleep")
	if err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", d)
	t.Setenv("FIXTURE_SLEEP", sleep)
	daemon := script("daemon", `exec "$FIXTURE_SLEEP" 60`)
	if kind == "awg" {
		for _, name := range []string{"ip", "sysctl", "iptables"} {
			script(name, "exit 0")
		}
		t.Setenv("AMNEZIAWG_BIN", daemon)
		t.Setenv("AWG_BIN", script("mockawg", `if [ "$3" = dump ]; then
	printf 'sample\t-\t-\t-\t0\t%s\t0\t0\n' "$AUDIT_RX"
fi`))
		s.amneziawgManager = amneziawg.NewManager()
		s.amneziawgManager.SetWorkRoot(d)
		t.Cleanup(s.amneziawgManager.Stop)
		if err := s.amneziawgManager.Apply([]amneziawg.Payload{{Tag: "sample", Iface: "fixture"}}); err != nil {
			t.Fatal(err)
		}
		return s, func(n int64) { t.Setenv("AUDIT_RX", fmt.Sprint(n)) }
	}
	var reading atomic.Int64
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/metrics" {
			fmt.Fprintf(w, "telemt_user_octets_from_client_total{user=\"sample\"} %d\n", reading.Load())
			return
		}
		if kind == "prometheus" {
			t.Error("unexpected fallback to JSON")
		}
		fmt.Fprintf(w, `{"ok":true,"data":[{"username":"sample","total_octets":%d}]}`, reading.Load())
	}))
	t.Cleanup(srv.Close)
	cfg := fmt.Sprintf("[server.api]\nenabled = true\nlisten = %q\n", srv.Listener.Addr().String())
	if kind == "prometheus" {
		cfg = fmt.Sprintf("[server]\nmetrics_listen = %q\n", srv.URL) + cfg
	}
	t.Setenv("TELEMT_BIN", daemon)
	s.telemtManager = telemt.NewManager()
	s.telemtManager.SetWorkRoot(d)
	t.Cleanup(s.telemtManager.Stop)
	if err := s.telemtManager.Apply([]telemt.Payload{{Tag: "sample", Toml: cfg}}); err != nil {
		t.Fatal(err)
	}
	return s, reading.Store
}

func totalClientBytes(result *xray.NodeStats) int64 {
	var n int64
	for _, r := range result.ClientTraffic {
		n += r.Up + r.Down
	}
	return n
}

func TestAuditSidecarRead(t *testing.T) {
	for _, kind := range []string{"awg", "telemt", "prometheus"} {
		t.Run(kind, func(t *testing.T) {
			s, set := sidecarStatsFixture(t, kind)
			get := func(reset bool, value int64) int64 {
				t.Helper()
				set(value)
				result, err := s.collectStats(reset)
				if err != nil {
					t.Fatal(err)
				}
				return totalClientBytes(result)
			}
			if get(false, 50) != 0 || get(true, 100) != 0 || get(true, 150) != 50 {
				t.Fatal("baseline failed")
			}
			display := get(false, 250)
			charged := get(true, 280)
			if display != 100 || charged != 130 {
				t.Fatalf("display=%d, accounted=%d, want 100 and 130", display, charged)
			}

			// Migrate the pre-replay baseline, then retry after worker restart.
			set(320)
			first, err := s.statsDelivery.next("", s.sampleStats)
			if err != nil || totalClientBytes(first) != 40 {
				t.Fatalf("first batch: %+v %v", first, err)
			}
			s.statsDelivery = statsDelivery{}
			if get(false, 360) != 40 {
				t.Fatal("read lost the saved baseline")
			}
			replay, err := s.statsDelivery.next("", s.sampleStats)
			if err != nil || replay.BatchID != first.BatchID || totalClientBytes(replay) != 40 {
				t.Fatal("lost batch after restart")
			}

			// Concurrent readers may see either side of the reset. All retries
			// with the same ack must see exactly one new batch.
			set(410)
			var wg sync.WaitGroup
			ids := make(chan string, 4)
			for i := 0; i < 4; i++ {
				wg.Add(2)
				go func() {
					defer wg.Done()
					result, err := s.collectStats(false)
					if err != nil || (totalClientBytes(result) != 0 && totalClientBytes(result) != 90) {
						t.Errorf("display: %+v %v", result, err)
					}
				}()
				go func() {
					defer wg.Done()
					result, err := s.statsDelivery.next(first.BatchID, s.sampleStats)
					if err != nil || totalClientBytes(result) != 90 {
						t.Errorf("accounting: %+v %v", result, err)
						return
					}
					ids <- result.BatchID
				}()
			}
			wg.Wait()
			close(ids)
			var id string
			for batchID := range ids {
				if batchID == "" || batchID == first.BatchID || (id != "" && id != batchID) {
					t.Fatal("multiple batches for one ack")
				}
				id = batchID
			}
			if get(true, 425) != 15 || get(false, 440) != 15 {
				t.Fatal("legacy reset lost the replay baseline")
			}
		})
	}
}
