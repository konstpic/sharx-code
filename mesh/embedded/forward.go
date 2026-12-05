package embedded

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"os"
	"time"

	"github.com/konstpic/sharx-code/v2/mesh/agent"
	"github.com/konstpic/sharx-code/v2/mesh/protocol"
)

const emptyForwards = `{"rules":[]}`

var errForwardIdentity = errors.New("relay source or exit does not match this mesh enrollment")

// An older panel omits source. Bind it to the current enrollment and persist
// that explicit address, so it cannot silently follow a different identity.
func (s *Service) ownForward(raw []byte) ([]byte, error) {
	var q struct {
		Rules []struct {
			ID     string            `json:"id"`
			Target string            `json:"target"`
			Source json.RawMessage   `json:"source"`
			Maps   []json.RawMessage `json:"maps"`
		} `json:"rules"`
	}
	if err := json.Unmarshal(raw, &q); err != nil || q.Rules == nil {
		return nil, errors.New("invalid relay rules")
	}
	if len(q.Rules) == 0 {
		return []byte(emptyForwards), nil
	}
	cfg, err := s.config()
	if err != nil {
		return nil, err
	}
	if !protocol.Overlay(cfg.Overlay) || !protocol.Name.MatchString(cfg.Name) {
		return nil, errForwardIdentity
	}
	data, err := os.ReadFile(cfg.NodesFile)
	if err != nil {
		return nil, err
	}
	var nodes map[string]protocol.Node
	if err = json.Unmarshal(data, &nodes); err != nil {
		return nil, err
	}
	if protocol.Validate(nodes) != nil || nodes[cfg.Name].Overlay != cfg.Overlay {
		return nil, errForwardIdentity
	}
	overlay, _ := json.Marshal(cfg.Overlay)
	for i := range q.Rules {
		r := &q.Rules[i]
		var src *string
		if len(r.Source) != 0 && (json.Unmarshal(r.Source, &src) != nil || src == nil || (*src != "" && *src != cfg.Overlay)) {
			return nil, errForwardIdentity
		}
		if !protocol.Name.MatchString(r.ID) || !protocol.Overlay(r.Target) || r.Target == cfg.Overlay || nodes[r.ID].Overlay != r.Target {
			return nil, errForwardIdentity
		}
		if r.Maps == nil {
			return nil, errors.New("missing relay port maps")
		}
		r.Source = overlay
	}
	return json.Marshal(q)
}

func (s *Service) restoreForwards(ctx context.Context) {
	delay := 3 * time.Second
	for ctx.Err() == nil {
		err := s.syncForward(ctx, nil, agent.Forward)
		if err == nil || errors.Is(err, errForwardIdentity) {
			return
		}
		select {
		case <-ctx.Done():
			return
		case <-time.After(delay):
			delay = min(2*delay, time.Minute)
		}
	}
}

// A nil request restores the latest committed set. Reading the file and
// running the firewall operation share a lock with live pushes and removal.
func (s *Service) syncForward(ctx context.Context, request []byte, apply func(context.Context, string) error) (result error) {
	s.forwardMu.Lock()
	defer s.forwardMu.Unlock()
	defer func() {
		if ctx.Err() == nil {
			s.error(result)
		}
	}()
	if err := ctx.Err(); err != nil {
		return err
	}
	committed := s.path("forwards.json")
	old, err := os.ReadFile(committed)
	if err != nil && !os.IsNotExist(err) {
		return err
	}
	restore := request == nil
	if restore {
		if os.IsNotExist(err) {
			return nil
		}
		request = old
	}
	next, err := s.ownForward(request)
	if err != nil {
		if restore && errors.Is(err, errForwardIdentity) {
			// A persisted explicit source is from another enrollment. Leave the
			// file intact for recovery but do not keep stale live forwarding.
			if clear := s.stageForward(ctx, []byte(emptyForwards), apply); clear != nil {
				return clear
			}
		}
		return err
	}
	// Clearing a fresh, never-enrolled service is already complete. When a
	// prior file exists the cleanup still works if config.json was lost.
	if old == nil && string(next) == emptyForwards {
		if _, e := os.Stat(s.path("config.json")); os.IsNotExist(e) {
			return nil
		}
	}
	previous := []byte(emptyForwards)
	if old != nil {
		if bound, e := s.ownForward(old); e == nil {
			previous = bound
		}
	}
	if err = s.stageForward(ctx, next, apply); err != nil {
		if restore {
			// Retry with the unchanged durable file once the overlay is up.
			return err
		}
		return s.restoreAfterForwardError(ctx, previous, apply, err)
	}
	if bytes.Equal(next, old) {
		return nil
	}
	if err = agent.Write(committed, next, 0600); err != nil {
		// A directory sync can fail after Write has already renamed the file.
		// Restore both the prior durable bytes and the corresponding live rules.
		if old != nil {
			err = errors.Join(err, agent.Write(committed, old, 0600))
		} else if e := os.Remove(committed); e != nil && !os.IsNotExist(e) {
			err = errors.Join(err, e)
		}
		return s.restoreAfterForwardError(ctx, previous, apply, err)
	}
	return nil
}

func (s *Service) restoreAfterForwardError(ctx context.Context, previous []byte, apply func(context.Context, string) error, cause error) error {
	cleanup, cancel := context.WithTimeout(context.WithoutCancel(ctx), 10*time.Second)
	defer cancel()
	if err := s.stageForward(cleanup, previous, apply); err != nil {
		return errors.Join(cause, errors.New("could not restore the previous relay rules"), err)
	}
	return cause
}

func (s *Service) stageForward(ctx context.Context, payload []byte, apply func(context.Context, string) error) error {
	tmp := s.path("forwards.next.json")
	defer os.Remove(tmp)
	if err := agent.Write(tmp, payload, 0600); err != nil {
		return err
	}
	return apply(ctx, tmp)
}
