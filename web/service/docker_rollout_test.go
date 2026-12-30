package service

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/konstpic/sharx-code/v2/database/model"
	"github.com/konstpic/sharx-code/v2/util/rollout"
)

type rolloutSim struct {
	recoveredState string
	meshID         int
	*fakeEnv
	events                                     []string
	polls                                      map[int]int
	unsupported, unhealthy, old, drop, timeout int
	failSave                                   bool
}

func simulator() *rolloutSim {
	s := &rolloutSim{fakeEnv: newFakeEnv(), polls: make(map[int]int)}
	for id := 1; id <= 5; id++ {
		s.nodes = append(s.nodes, &fakeNode{id: id, name: fmt.Sprintf("worker %d", id), oldV: "2.18.0"})
	}
	return s
}

func (s *rolloutSim) Save(j *DockerUpdateJob) error {
	for _, n := range j.Nodes {
		if s.failSave && n.Status == DockerUpdateStepTriggering {
			return errors.New("disk full")
		}
	}
	return s.fakeEnv.Save(j)
}

func (s *rolloutSim) Rollout(_ context.Context, n *model.Node, c rollout.Request) (rollout.Result, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	id := n.Id
	result := rollout.Result{JobID: c.JobID, State: rollout.Ready, Version: n.WorkerVersion, Xray: true, AWG: 2, Telemt: 3, Web: 1}
	result.Mesh, result.Etcd = id == s.meshID, id == s.meshID
	s.events = append(s.events, fmt.Sprintf("%s%d", c.Action, id))
	if id == s.unsupported {
		return result, errors.New("guard absent")
	}
	switch c.Action {
	case "check":
		return result, nil
	case "start":
		result.State = rollout.Pulling
		if id == s.drop {
			return result, errors.New("lost response")
		}
	case "status":
		s.polls[id]++
		if id == 1 && s.recoveredState != "" {
			if s.polls[id] == 1 {
				return result, errors.New("temporary disconnect")
			}
			result.State = s.recoveredState
			if result.State == rollout.Confirmed || result.State == rollout.Awaiting {
				result.Version = c.Target
			}
			return result, nil
		}
		if id == s.timeout {
			return result, errors.New("host offline")
		}
		if (id == s.old || id == s.unhealthy) && s.polls[id] >= 5 {
			result.State = rollout.Reverted
			return result, nil
		}
		result.State = rollout.Awaiting
		if id != s.old {
			result.Version = c.Target
		}
		if id == s.unhealthy {
			result.AWG--
		}
		if id == s.drop && s.polls[id] == 3 {
			return result, errors.New("unavailable")
		}
	case "confirm":
		result.State = rollout.Confirmed
		result.Version = c.Target
	}
	return result, nil
}

func planFor(ids ...int) DockerRolloutOptions {
	return DockerRolloutOptions{NodeIDs: ids, BatchSize: 2, TargetVersion: "2.18.1"}
}

func runSim(t *testing.T, s *rolloutSim) *DockerUpdateJob {
	t.Helper()
	r := newDockerUpdateRunner(s, testTiming())
	if _, err := r.startRollout(planFor(4, 3, 2, 1)); err != nil {
		t.Fatal(err)
	}
	j := waitJob(t, r)
	if j.Panel.Status != DockerUpdateStepSkipped || len(s.triggerOrder) != 0 || slices.Contains(s.events, "start5") {
		t.Fatal("unselected worker, panel or legacy updater triggered")
	}
	return j
}

func TestRolloutCanaryAndBatches(t *testing.T) {
	s := simulator()
	s.drop = 4
	j := runSim(t, s)
	if j.State != DockerUpdateJobDone || len(j.Nodes) != 4 || s.polls[4] != 6 {
		t.Fatalf("job %+v, events %v", j, s.events)
	}
	for _, before := range []string{"check1", "check2", "check3", "check4"} {
		if slices.Index(s.events, before) > slices.Index(s.events, "start4") {
			t.Fatal("skipped group preflight")
		}
	}
	for _, id := range []string{"2", "3"} {
		if slices.Index(s.events, "start"+id) < slices.Index(s.events, "confirm4") || slices.Index(s.events, "start1") < slices.Index(s.events, "confirm"+id) {
			t.Fatalf("worker bypassed health gate: %v", s.events)
		}
	}
	for _, n := range j.Nodes {
		if n.Status != DockerUpdateStepUpdated || n.VersionAfter != j.TargetVersion {
			t.Fatalf("unverified node %+v", n)
		}
	}
}

func TestRolloutStopsOnFailure(t *testing.T) {
	for _, tc := range []struct {
		reason    string
		configure func(*rolloutSim)
		forbidden []string
	}{
		{"unsupported", func(s *rolloutSim) { s.unsupported = 1 }, []string{"start4"}},
		{"save", func(s *rolloutSim) { s.failSave = true }, []string{"start4"}},
		{"canary unhealthy", func(s *rolloutSim) { s.unhealthy = 4 }, []string{"confirm4", "start3", "start2"}},
		{"stale version", func(s *rolloutSim) { s.old = 4 }, []string{"confirm4", "start3", "start2"}},
		{"batch unhealthy", func(s *rolloutSim) { s.unhealthy = 3 }, []string{"confirm3", "start1"}},
		{"no response", func(s *rolloutSim) { s.timeout = 4 }, []string{"confirm4", "start3", "start2"}},
	} {
		t.Run(tc.reason, func(t *testing.T) {
			s := simulator()
			tc.configure(s)
			j := runSim(t, s)
			if j.State != DockerUpdateJobFailed || j.Nodes[3].Status == DockerUpdateStepUpdated {
				t.Fatalf("job %+v", j)
			}
			for _, event := range tc.forbidden {
				if slices.Contains(s.events, event) {
					t.Fatalf("unexpected %s", event)
				}
			}
			if s.unhealthy == 4 && !strings.Contains(j.Nodes[0].Message, "restored") {
				t.Fatal("rollback result missing")
			}
			if s.timeout == 4 && strings.Contains(j.Nodes[0].Message, "restored") {
				t.Fatal("assumed unverified rollback")
			}
		})
	}
}

func TestRolloutResumeObservesInFlightTransaction(t *testing.T) {
	s := simulator()
	now := s.Now().UnixMilli()
	j := &DockerUpdateJob{
		ID: "123456abcdef", State: DockerUpdateJobRunning, Phase: "canary", TargetVersion: "2.18.1", BatchSize: 2, StartedAt: now, UpdatedAt: now,
		Nodes: []DockerUpdateJobNode{
			{ID: 1, Enable: true, Status: DockerUpdateStepTriggering, TriggeredAt: now, VersionBefore: "2.18.0", RequireXray: true},
			{ID: 2, Enable: true, Status: DockerUpdateStepPending, VersionBefore: "2.18.0"},
		},
	}
	if err := s.Save(j); err != nil {
		t.Fatal(err)
	}
	r := newDockerUpdateRunner(s, testTiming())
	r.Resume()
	done := waitJob(t, r)
	if done.State != DockerUpdateJobDone || slices.Contains(s.events, "start1") || !slices.Contains(s.events, "start2") {
		t.Fatalf("incorrect resume: %+v %v", done, s.events)
	}
}

func TestRolloutRejectsInvalidPlans(t *testing.T) {
	s := simulator()
	r := newDockerUpdateRunner(s, testTiming())
	for _, o := range []DockerRolloutOptions{
		planFor(), planFor(1, 1), planFor(1, 6), planFor(-1),
		{NodeIDs: []int{1}, TargetVersion: "2.18.1", BatchSize: 6},
		{NodeIDs: []int{1}, TargetVersion: "latest", BatchSize: 1},
	} {
		if _, err := r.startRollout(o); err == nil {
			t.Fatalf("accepted %+v", o)
		}
	}
	if len(s.events) != 0 {
		t.Fatal("invalid plan reached worker")
	}
}

func TestRolloutSerializesMeshHosts(t *testing.T) {
	s := simulator()
	s.meshID = 2
	j := runSim(t, s)
	if j.State != DockerUpdateJobDone || j.BatchSize != 1 || !j.Nodes[2].RequireEtcd ||
		slices.Index(s.events, "start2") < slices.Index(s.events, "confirm3") {
		t.Fatalf("mesh workers must be serialized: %+v %v", j, s.events)
	}
}

func TestRolloutResumeAfterOriginalDeadline(t *testing.T) {
	for _, state := range []string{rollout.Confirmed, rollout.Reverted, rollout.RollbackFailed, rollout.Failed, rollout.Awaiting} {
		t.Run(state, func(t *testing.T) {
			s := simulator()
			s.recoveredState = state
			start := s.Now()
			when := start.Add(-10 * time.Minute).UnixMilli()
			j := &DockerUpdateJob{
				ID: "abcdef123456", State: DockerUpdateJobRunning, Phase: "canary", TargetVersion: "2.18.1", BatchSize: 2, StartedAt: when, UpdatedAt: when,
				Nodes: []DockerUpdateJobNode{
					{ID: 1, Enable: true, Status: DockerUpdateStepRestarting, TriggeredAt: when, VersionBefore: "2.18.0", RequireXray: true},
					{ID: 2, Enable: true, Status: DockerUpdateStepPending, VersionBefore: "2.18.0"},
				},
			}
			if err := s.Save(j); err != nil {
				t.Fatal(err)
			}
			r := newDockerUpdateRunner(s, testTiming())
			r.Resume()
			done := waitJob(t, r)
			if s.polls[1] < 2 || slices.Contains(s.events, "start1") || slices.Contains(s.events, "confirm1") {
				t.Fatalf("reconciliation must only query the existing transaction: %v", s.events)
			}
			if state == rollout.Confirmed {
				if done.State != DockerUpdateJobDone || done.Nodes[0].Status != DockerUpdateStepUpdated || !slices.Contains(s.events, "start2") {
					t.Fatalf("confirmed canary did not unblock the next worker: %+v", done)
				}
			} else if done.State != DockerUpdateJobFailed || slices.Contains(s.events, "start2") {
				t.Fatalf("unverified canary did not stop rollout: %+v", done)
			}
			if state == rollout.Reverted && !strings.Contains(done.Nodes[0].Message, "restored") {
				t.Fatal("rollback result lost")
			}
			if s.Now().Sub(start) > 31*time.Second {
				t.Fatal("resumed transaction got a fresh 9 minute deadline")
			}
		})
	}
}
