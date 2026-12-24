// Package statsnapshot manages cumulative sidecar counters during one stats poll.
package statsnapshot

import (
	"encoding/json"

	"github.com/konstpic/sharx-code/v2/node/nodecache"
)

// Poll's zero value reads and updates per-instance files (local panel and legacy
// workers). Replay workers stage counters in a private copy of the pending batch.
// Keys come from the manager, never use keys from disk as file write targets.
type Poll struct {
	Baselines map[string]json.RawMessage
	ReadOnly  bool
}

func (p Poll) Load(path string, value any) error {
	if data, ok := p.Baselines[path]; ok {
		return json.Unmarshal(data, value)
	}
	// Seed the first replay batch from the worker's pre-upgrade snapshots.
	_, err := nodecache.Load(path, value)
	return err
}

func (p Poll) Save(path string, value any) error {
	if p.ReadOnly {
		return nil
	}
	if p.Baselines == nil {
		return nodecache.Save(path, value)
	}
	data, err := json.Marshal(value)
	if err != nil {
		return err
	}
	p.Baselines[path] = data
	return nil
}
