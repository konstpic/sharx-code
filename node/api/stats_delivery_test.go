package api

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/konstpic/sharx-code/v2/node/statsnapshot"
	"github.com/konstpic/sharx-code/v2/node/xray"
)

func TestStatsDeliverySurvivesRestart(t *testing.T) {
	t.Setenv("SHARX_NODE_DATA_DIR", t.TempDir())
	reads := 0
	collect := func(statsnapshot.Poll) (*xray.NodeStats, error) {
		reads++
		return &xray.NodeStats{OnlineClients: []string{"fixture"}}, nil
	}
	first, err := new(statsDelivery).next("", collect)
	if err != nil {
		t.Fatal(err)
	}
	restarted := new(statsDelivery)
	replay, err := restarted.next("", collect)
	if err != nil {
		t.Fatal(err)
	}
	if first.BatchID == "" || replay.BatchID != first.BatchID || reads != 1 || len(replay.OnlineClients) != 1 {
		t.Fatal("lost pending batch on restart")
	}
	next, err := restarted.next(first.BatchID, collect)
	if err != nil {
		t.Fatal(err)
	}
	if next.BatchID == first.BatchID || reads != 2 {
		t.Fatal("acknowledgment did not advance the batch")
	}
}

func TestStatsDeliveryFailedSave(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("SHARX_NODE_DATA_DIR", dir)
	path := filepath.Join(dir, "pending-stats.json")
	source := filepath.Join(dir, "sidecar.json")
	d := new(statsDelivery)
	reads := 0
	collect := func(p statsnapshot.Poll) (*xray.NodeStats, error) {
		reads++
		var n int
		if err := p.Load(source, &n); err != nil {
			return nil, err
		}
		if err := p.Save(source, n+1); err != nil {
			return nil, err
		}
		if reads == 1 {
			// Fail the rename after the sidecar sample has been collected.
			if err := os.Mkdir(path, 0700); err != nil {
				return nil, err
			}
		}
		return &xray.NodeStats{}, nil
	}
	if _, err := d.next("", collect); err == nil {
		t.Fatal("failed save reported as successful")
	}
	if _, err := os.Stat(source); !os.IsNotExist(err) {
		t.Fatal("sidecar baseline advanced without a saved batch")
	}
	if err := os.Remove(path); err != nil {
		t.Fatal(err)
	}
	saved, err := d.next("", collect)
	if err != nil || reads != 1 {
		t.Fatalf("retry resampled traffic: reads=%d err=%v", reads, err)
	}
	restarted := new(statsDelivery)
	if _, err := restarted.next(saved.BatchID, collect); err != nil {
		t.Fatal(err)
	}
	if got := string(restarted.pending.Baselines[source]); got != "2" {
		t.Fatalf("baseline after restart: %q", got)
	}
}
