package service

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"sync"
	"time"

	"github.com/konstpic/sharx-code/v2/database/model"
	"github.com/konstpic/sharx-code/v2/util/rollout"
)

// DockerRolloutOptions selects only workers. The first ID is always upgraded alone.
type DockerRolloutOptions struct {
	NodeIDs       []int  `json:"nodeIds"`
	TargetVersion string `json:"targetVersion"`
	BatchSize     int    `json:"batchSize"`
}

func (o DockerRolloutOptions) valid() bool {
	if len(o.NodeIDs) < 1 || len(o.NodeIDs) > 100 || o.BatchSize < 1 || o.BatchSize > 5 || !rollout.Upgrade("2.18.0", o.TargetVersion) {
		return false
	}
	seen := make(map[int]bool)
	for _, id := range o.NodeIDs {
		if id <= 0 || seen[id] {
			return false
		}
		seen[id] = true
	}
	return true
}

type rolloutClient interface {
	Rollout(context.Context, *model.Node, rollout.Request) (rollout.Result, error)
}

func (e *realDockerUpdateEnv) Rollout(ctx context.Context, n *model.Node, c rollout.Request) (result rollout.Result, err error) {
	client, err := e.nodes.createHTTPClient(n, 7*time.Second)
	if err != nil {
		return result, err
	}
	client.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	data, _ := json.Marshal(c)
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, nodeRequestBaseURL(n)+"/api/v1/docker-updater/rollout", bytes.NewReader(data))
	if err != nil {
		return result, err
	}
	req.Header.Set("Content-Type", "application/json")
	if err = e.nodes.setNodeAuthHeader(n, req); err != nil {
		return result, err
	}
	resp, err := client.Do(req)
	if err != nil {
		return result, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return result, fmt.Errorf("worker guard HTTP %d", resp.StatusCode)
	}
	if err = json.NewDecoder(io.LimitReader(resp.Body, 2048)).Decode(&result); err != nil {
		return result, err
	}
	if result.JobID != c.JobID || result.State == "" {
		return result, errors.New("mismatched transaction")
	}
	return result, nil
}

func StartDockerRollout(o DockerRolloutOptions) (*DockerUpdateJob, error) {
	return dockerUpdateJobRunner().startRollout(o)
}

func (r *dockerUpdateRunner) enabledWorkers() (map[int]*model.Node, error) {
	if !r.env.MultiNode() {
		return nil, errors.New("multi-node mode required")
	}
	nodes, err := r.env.ListNodes()
	if err != nil {
		return nil, err
	}
	active := make(map[int]*model.Node, len(nodes))
	for _, n := range nodes {
		if n != nil && n.Enable {
			active[n.Id] = n
		}
	}
	return active, nil
}

func (r *dockerUpdateRunner) startRollout(o DockerRolloutOptions) (*DockerUpdateJob, error) {
	r.startMu.Lock()
	defer r.startMu.Unlock()
	if !o.valid() {
		return nil, errors.New("select 1–100 distinct workers, batch size 1–5 and a stable version newer than 2.18.0")
	}
	r.mu.Lock()
	running := r.running
	r.mu.Unlock()
	if running {
		return nil, errors.New("an update is already running")
	}
	active, err := r.enabledWorkers()
	if err != nil {
		return nil, err
	}
	now := r.env.Now().UnixMilli()
	job := &DockerUpdateJob{
		ID: newJobID(), State: DockerUpdateJobRunning, Phase: "preflight", MultiNode: true, StartedAt: now, UpdatedAt: now,
		TargetVersion: o.TargetVersion, BatchSize: o.BatchSize,
		Panel: DockerUpdateJobPanel{Status: DockerUpdateStepSkipped, VersionBefore: r.env.PanelVersion()},
	}
	for _, id := range o.NodeIDs {
		n := active[id]
		if n == nil {
			return nil, fmt.Errorf("worker #%d unavailable or disabled", id)
		}
		job.Nodes = append(job.Nodes, DockerUpdateJobNode{ID: id, Name: n.Name, Enable: true, Status: DockerUpdateStepPending, VersionBefore: n.WorkerVersion})
	}
	if err := r.env.Save(job); err != nil {
		return nil, errors.New("could not save rollout plan")
	}
	r.mu.Lock()
	r.job = cloneJob(job)
	r.running = true
	r.mu.Unlock()
	go r.run(context.Background(), false)
	return job, nil
}

func (r *dockerUpdateRunner) endRollout(message string) {
	r.update(func(j *DockerUpdateJob) {
		j.FinishedAt = r.env.Now().UnixMilli()
		j.State, j.Phase = DockerUpdateJobDone, "done"
		if message == "" {
			return
		}
		j.State, j.Phase, j.Message = DockerUpdateJobFailed, "stopped", message
		for i := range j.Nodes {
			n := &j.Nodes[i]
			if n.Status == DockerUpdateStepPending {
				n.Status = DockerUpdateStepSkipped
			}
			if !stepFinal(n.Status) {
				n.Status = DockerUpdateStepError
				n.Message = "Check the host rollback journal"
			}
		}
	})
}

func (r *dockerUpdateRunner) failRolloutNode(i int, reason string) {
	r.updateNode(i, func(n *DockerUpdateJobNode) { n.Status = DockerUpdateStepError; n.Message = reason })
}

func (r *dockerUpdateRunner) runRollout(ctx context.Context, j *DockerUpdateJob) {
	client, ok := r.env.(rolloutClient)
	req := rollout.Request{JobID: j.ID, Target: j.TargetVersion, Action: "check"}
	if !ok || !req.Valid() || j.BatchSize < 1 || j.BatchSize > 5 || len(j.Nodes) < 1 || len(j.Nodes) > 100 {
		r.endRollout("Invalid rollout plan")
		return
	}
	if j.Phase == "preflight" {
		workers, err := r.enabledWorkers()
		if err != nil {
			r.endRollout("Workers unavailable")
			return
		}
		// Check every host before starting the canary. Older workers or hosts without
		// an independent rollback guard must never fall back to Watchtower.
		for i, n := range j.Nodes {
			var result rollout.Result
			worker := workers[n.ID]
			if worker != nil {
				result, err = client.Rollout(ctx, worker, req)
			}
			if worker == nil || err != nil || result.State != rollout.Ready || !rollout.Upgrade(result.Version, j.TargetVersion) {
				r.failRolloutNode(i, "Check worker version, Docker Hub image and rollback guard")
				r.endRollout("Preflight failed. No workers updated.")
				return
			}
			// A worker can also host mesh routing and an etcd voter. Never
			// restart two such members concurrently, regardless of batch size.
			if result.Mesh || result.Etcd {
				j.BatchSize = 1
			}
			if err = r.update(func(job *DockerUpdateJob) {
				job.BatchSize = j.BatchSize
				n := &job.Nodes[i]
				n.RequireMesh, n.RequireEtcd = result.Mesh, result.Etcd
				n.VersionBefore = result.Version
				n.RequireXray, n.RequireTelemt, n.RequireAWG, n.RequireWeb = result.Xray, result.Telemt, result.AWG, result.Web
			}); err != nil {
				r.endRollout("Cannot save health checks")
				return
			}
		}
	}
	for first := 0; first < len(j.Nodes); {
		last := min(first+j.BatchSize, len(j.Nodes))
		phase := "batch"
		if first == 0 {
			last = 1
			phase = "canary"
		}
		if err := r.update(func(j *DockerUpdateJob) { j.Phase = phase }); err != nil {
			r.endRollout("Cannot save rollout progress")
			return
		}
		workers, err := r.enabledWorkers()
		if err != nil {
			r.endRollout("Workers unavailable")
			return
		}
		var wg sync.WaitGroup
		for i := first; i < last; i++ {
			n := r.snapshotNode(i)
			if stepFinal(n.Status) {
				continue
			}
			worker := workers[n.ID]
			if worker == nil {
				r.failRolloutNode(i, "Worker unavailable or disabled")
				continue
			}
			wg.Go(func() { r.rolloutWorker(ctx, client, i, worker, req) })
		}
		wg.Wait()
		for i := first; i < last; i++ {
			if r.snapshotNode(i).Status != DockerUpdateStepUpdated {
				r.endRollout("Health gate failed. Later batches stopped.")
				return
			}
		}
		first = last
	}
	r.endRollout("")
}

func (n DockerUpdateJobNode) minimumHealth() *rollout.Health {
	return &rollout.Health{Mesh: n.RequireMesh, Etcd: n.RequireEtcd, Xray: n.RequireXray, Telemt: n.RequireTelemt, AWG: n.RequireAWG, Web: n.RequireWeb}
}

func healthy(n DockerUpdateJobNode, result rollout.Result, target string) bool {
	return result.Version == target && n.minimumHealth().SatisfiedBy(result)
}

func (r *dockerUpdateRunner) rolloutWorker(ctx context.Context, client rolloutClient, i int, worker *model.Node, req rollout.Request) {
	n := r.snapshotNode(i)
	resuming := n.TriggeredAt != 0
	if !resuming {
		// Recheck the live baseline in case this batch waited a long time for the canary.
		result, err := client.Rollout(ctx, worker, req)
		if err != nil || result.State != rollout.Ready || !healthy(n, result, n.VersionBefore) {
			r.failRolloutNode(i, "Worker health or version changed before start")
			return
		}
		if err = r.updateNode(i, func(n *DockerUpdateJobNode) {
			n.RequireXray, n.RequireTelemt, n.RequireAWG, n.RequireWeb = result.Xray, result.Telemt, result.AWG, result.Web
			n.Status = DockerUpdateStepTriggering
			n.TriggeredAt = r.env.Now().UnixMilli()
		}); err != nil {
			r.failRolloutNode(i, "Cannot persist worker transaction")
			return
		}
		n = r.snapshotNode(i)
		// The connection can drop with the old container. A lost response is not a
		// failure or success. On panel restart, poll the saved job ID without replay.
		req.Action = "start"
		req.Minimum = n.minimumHealth()
		_, _ = client.Rollout(ctx, worker, req)
		r.updateNode(i, func(n *DockerUpdateJobNode) { n.Status = DockerUpdateStepRestarting })
	}
	deadline := time.UnixMilli(n.TriggeredAt).Add(9 * time.Minute)
	// A confirmed host can outlive a panel crash before the final save.
	// Allow a short read-only reconciliation window even after the original
	// deadline. Never send another start or a late confirmation.
	pollUntil := deadline
	if grace := r.env.Now().Add(30 * time.Second); resuming && grace.After(pollUntil) {
		pollUntil = grace
	}
	streak := 0
	for immediate := resuming; r.env.Now().Before(pollUntil); immediate = false {
		if !immediate && r.env.Sleep(ctx, r.timing.Poll) != nil {
			break
		}
		req.Action = "status"
		req.Minimum = nil
		result, err := client.Rollout(ctx, worker, req)
		if err != nil {
			streak = 0
			continue
		}
		if result.State == rollout.Awaiting && r.env.Now().Before(deadline) && healthy(n, result, req.Target) {
			streak++
			if streak < 3 {
				continue
			}
			req.Action = "confirm"
			req.Minimum = n.minimumHealth()
			result, err = client.Rollout(ctx, worker, req)
			if err != nil {
				streak = 0
				continue
			}
		} else {
			streak = 0
		}
		switch result.State {
		case rollout.Confirmed:
			if !healthy(n, result, req.Target) {
				r.failRolloutNode(i, "Health changed after confirmation")
				return
			}
			r.updateNode(i, func(n *DockerUpdateJobNode) { n.Status = DockerUpdateStepUpdated; n.VersionAfter = result.Version })
			return
		case rollout.Failed:
			r.failRolloutNode(i, "Image preparation failed")
			return
		case rollout.Reverted:
			message := "Previous image restored"
			if !healthy(n, result, n.VersionBefore) {
				message = "Previous image restored. Check worker health."
			}
			r.updateNode(i, func(n *DockerUpdateJobNode) {
				n.Status = DockerUpdateStepError
				n.VersionAfter = result.Version
				n.Message = message
			})
			return
		case rollout.RollbackFailed:
			r.failRolloutNode(i, "Rollback failed. Check host immediately.")
			return
		}
	}
	r.failRolloutNode(i, "No confirmation. Check the host rollback journal.")
}
