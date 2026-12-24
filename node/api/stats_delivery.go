package api

import (
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"sync"

	"github.com/google/uuid"
	"github.com/konstpic/sharx-code/v2/node/statsnapshot"
	"github.com/konstpic/sharx-code/v2/node/xray"
)

// Preserve the old on-disk NodeStats schema. Only the worker sees the sidecar
// baselines, which advance atomically with the batch that accounts for them.
type statsBatch struct {
	xray.NodeStats
	Baselines map[string]json.RawMessage `json:"sidecarBaselines,omitempty"`
}

// Keep one immutable response until the panel acknowledges its committed ID.
// An unanswered request and a retry after a worker restart see the same bytes.
type statsDelivery struct {
	mu      sync.Mutex
	pending *statsBatch
	saved   bool
}

type statsCollector func(statsnapshot.Poll) (*xray.NodeStats, error)

func (d *statsDelivery) next(ack string, collect statsCollector) (*xray.NodeStats, error) {
	return d.poll(true, true, ack, collect)
}

func (d *statsDelivery) poll(reset, replay bool, ack string, collect statsCollector) (*xray.NodeStats, error) {
	d.mu.Lock()
	defer d.mu.Unlock()
	dir := os.Getenv("SHARX_NODE_DATA_DIR")
	if dir == "" {
		dir = "/app/data"
	}
	path := filepath.Join(dir, "pending-stats.json")
	if d.pending == nil {
		b, err := os.ReadFile(path)
		if err == nil {
			var previous statsBatch
			if err = json.Unmarshal(b, &previous); err != nil {
				return nil, err
			}
			if previous.BatchID == "" {
				return nil, fmt.Errorf("pending stats missing batch ID")
			}
			d.pending = &previous
			d.saved = true
		} else if !errors.Is(err, os.ErrNotExist) {
			return nil, err
		}
	}
	var baselines map[string]json.RawMessage
	if d.pending != nil {
		baselines = d.pending.Baselines
	}
	if !reset {
		return collect(statsnapshot.Poll{ReadOnly: true, Baselines: baselines})
	}
	if !replay && d.pending == nil {
		return collect(statsnapshot.Poll{})
	}
	if replay && d.saved && d.pending.BatchID != ack {
		return &d.pending.NodeStats, nil
	}
	if err := os.MkdirAll(dir, 0700); err != nil {
		return nil, err
	}
	f, err := os.CreateTemp(dir, ".pending-stats-*")
	if err != nil {
		return nil, err
	}
	defer os.Remove(f.Name())
	defer f.Close()
	if d.pending != nil && !d.saved {
		// A previous disk failure left a sampled batch in memory. Persist
		// exactly that batch before permitting another destructive poll.
		if err := saveStatsBatch(f, path, d.pending); err != nil {
			return nil, err
		}
		d.saved = true
		if replay {
			return &d.pending.NodeStats, nil
		}
		return nil, errors.New("pending stats recovered, retry reset")
	}
	next := &statsBatch{Baselines: make(map[string]json.RawMessage, len(baselines))}
	maps.Copy(next.Baselines, baselines)
	result, err := collect(statsnapshot.Poll{Baselines: next.Baselines})
	if err != nil {
		return nil, err
	}
	if replay {
		result.BatchID = uuid.NewString()
		next.NodeStats = *result
		d.pending, d.saved = next, false
	} else {
		// An older panel can still use reset=true. Keep the unacknowledged
		// response intact, advancing only the baselines for this sample.
		next.NodeStats = d.pending.NodeStats
	}
	if err := saveStatsBatch(f, path, next); err != nil {
		return nil, err
	}
	d.pending, d.saved = next, true
	return result, nil
}

func saveStatsBatch(f *os.File, path string, batch *statsBatch) error {
	if err := json.NewEncoder(f).Encode(batch); err != nil {
		return err
	}
	if err := f.Sync(); err != nil {
		return err
	}
	if err := f.Close(); err != nil {
		return err
	}
	if err := os.Rename(f.Name(), path); err != nil {
		return err
	}
	parent, err := os.Open(filepath.Dir(path))
	if err != nil {
		return err
	}
	defer parent.Close()
	return parent.Sync()
}
