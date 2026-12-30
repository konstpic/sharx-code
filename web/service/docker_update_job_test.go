package service

import (
	"context"
	"encoding/json"
	"errors"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/konstpic/sharx-code/v2/database/model"
	"github.com/konstpic/sharx-code/v2/database/testdb"
	"github.com/konstpic/sharx-code/v2/util/dockerupdater"
)

type fakeNode struct {
	id        int
	name      string
	colocated bool
	oldV      string
	newV      string
	// mode: "normal" restarts into newV; "uptodate" never restarts; "hardfail" is rejected by the updater.
	mode string
	// killsPanel: triggering this node also recreates the panel (shared Watchtower).
	killsPanel  bool
	triggeredAt time.Time
}

type fakeBalancer struct {
	id          int
	name        string
	oldV        string
	newV        string
	mode        string // same vocabulary as fakeNode.mode: "normal", "uptodate", "hardfail"
	triggeredAt time.Time
}

type fakeEnv struct {
	mu           sync.Mutex
	now          time.Time
	nodes        []*fakeNode
	balancers    []*fakeBalancer
	panelV       string
	panelNewV    string
	saved        string
	triggerOrder []string
	dead         bool
	panelKilled  bool
	panelMode    string // "restart" (default): panel restarts into panelNewV; "uptodate": trigger returns cleanly
}

func newFakeEnv(nodes ...*fakeNode) *fakeEnv {
	return &fakeEnv{now: time.Unix(1_800_000_000, 0), nodes: nodes, panelV: "1.7.22", panelNewV: "1.7.25"}
}

func (e *fakeEnv) node(id int) *fakeNode {
	for _, n := range e.nodes {
		if n.id == id {
			return n
		}
	}
	return nil
}

func (e *fakeEnv) ListNodes() ([]*model.Node, error) {
	e.mu.Lock()
	defer e.mu.Unlock()
	var out []*model.Node
	for _, n := range e.nodes {
		out = append(out, &model.Node{Id: n.id, Name: n.name, Enable: true, WorkerVersion: n.oldV})
	}
	return out, nil
}
func (e *fakeEnv) MultiNode() bool { return true }

func (e *fakeEnv) RolloutManaged(_ context.Context, n *model.Node) (bool, error) {
	e.mu.Lock()
	defer e.mu.Unlock()
	return e.node(n.Id).mode == "rollout", nil
}

func (e *fakeEnv) balancer(id int) *fakeBalancer {
	for _, b := range e.balancers {
		if b.id == id {
			return b
		}
	}
	return nil
}

func (e *fakeEnv) ListBalancers() ([]*model.Balancer, error) {
	e.mu.Lock()
	defer e.mu.Unlock()
	var out []*model.Balancer
	for _, b := range e.balancers {
		out = append(out, &model.Balancer{Id: b.id, Name: b.name, Enable: true, AgentVersion: b.oldV})
	}
	return out, nil
}

func (e *fakeEnv) TriggerBalancer(ctx context.Context, m *model.Balancer) error {
	e.mu.Lock()
	defer e.mu.Unlock()
	if e.dead {
		return errors.New("process killed")
	}
	fb := e.balancer(m.Id)
	fb.triggeredAt = e.now
	e.triggerOrder = append(e.triggerOrder, fb.name)
	switch fb.mode {
	case "hardfail":
		return errors.New("updater: lookup watchtower: no such host")
	case "uptodate":
		return nil
	default:
		return &transientTriggerError{err: errors.New("EOF")}
	}
}

func (e *fakeEnv) ProbeBalancer(ctx context.Context, m *model.Balancer) (dockerBalancerProbe, error) {
	e.mu.Lock()
	defer e.mu.Unlock()
	if e.dead {
		return dockerBalancerProbe{}, errors.New("process killed")
	}
	fb := e.balancer(m.Id)
	if fb.triggeredAt.IsZero() || fb.mode != "normal" {
		return dockerBalancerProbe{Online: true, Version: fb.oldV}, nil
	}
	dt := e.now.Sub(fb.triggeredAt)
	switch {
	case dt < 3*time.Second:
		return dockerBalancerProbe{Online: true, Version: fb.oldV}, nil
	case dt < 15*time.Second:
		return dockerBalancerProbe{}, errors.New("connection refused")
	default:
		return dockerBalancerProbe{Online: true, Version: fb.newV}, nil
	}
}
func (e *fakeEnv) IsColocated(n *model.Node) bool {
	e.mu.Lock()
	defer e.mu.Unlock()
	return e.node(n.Id).colocated
}

func (e *fakeEnv) TriggerNode(ctx context.Context, n *model.Node) error {
	e.mu.Lock()
	defer e.mu.Unlock()
	if e.dead {
		return errors.New("process killed")
	}
	fn := e.node(n.Id)
	fn.triggeredAt = e.now
	e.triggerOrder = append(e.triggerOrder, fn.name)
	if fn.killsPanel {
		e.panelV = e.panelNewV
		e.panelKilled = true
		e.dead = true
	}
	switch fn.mode {
	case "rollout":
		return errRolloutManaged
	case "hardfail":
		return errors.New("updater: lookup watchtower: no such host")
	case "uptodate":
		return nil
	default:
		// The node restarts under the request, so the panel sees the connection drop.
		return &transientTriggerError{err: errors.New("EOF")}
	}
}

func (e *fakeEnv) ProbeNode(ctx context.Context, n *model.Node) (dockerNodeProbe, error) {
	e.mu.Lock()
	defer e.mu.Unlock()
	if e.dead {
		return dockerNodeProbe{}, errors.New("process killed")
	}
	fn := e.node(n.Id)
	if fn.triggeredAt.IsZero() || fn.mode != "normal" {
		return dockerNodeProbe{Online: true, Version: fn.oldV}, nil
	}
	dt := e.now.Sub(fn.triggeredAt)
	switch {
	case dt < 3*time.Second:
		return dockerNodeProbe{Online: true, Version: fn.oldV}, nil
	case dt < 15*time.Second:
		return dockerNodeProbe{}, errors.New("connection refused")
	default:
		return dockerNodeProbe{Online: true, Version: fn.newV}, nil
	}
}

func (e *fakeEnv) PanelVersion() string {
	e.mu.Lock()
	defer e.mu.Unlock()
	return e.panelV
}

func (e *fakeEnv) TriggerPanel(ctx context.Context) error {
	e.mu.Lock()
	defer e.mu.Unlock()
	if e.dead {
		return errors.New("process killed")
	}
	e.triggerOrder = append(e.triggerOrder, "PANEL")
	if e.panelMode == "uptodate" {
		return nil
	}
	e.panelV = e.panelNewV
	e.dead = true // Watchtower recreates the container we are running in
	e.panelKilled = true
	return errors.New("EOF")
}

func (e *fakeEnv) PrepWorkers() error   { return nil }
func (e *fakeEnv) FinishWorkers() error { return nil }

func (e *fakeEnv) Load() (*DockerUpdateJob, error) {
	e.mu.Lock()
	defer e.mu.Unlock()
	if e.saved == "" {
		return nil, nil
	}
	var j DockerUpdateJob
	if err := json.Unmarshal([]byte(e.saved), &j); err != nil {
		return nil, err
	}
	return &j, nil
}

func (e *fakeEnv) Save(j *DockerUpdateJob) error {
	e.mu.Lock()
	defer e.mu.Unlock()
	if e.dead {
		return nil // a killed process cannot persist anything
	}
	v, err := marshalJob(j)
	e.saved = v
	return err
}

func (e *fakeEnv) Now() time.Time {
	e.mu.Lock()
	defer e.mu.Unlock()
	return e.now
}

func (e *fakeEnv) Sleep(ctx context.Context, d time.Duration) error {
	e.mu.Lock()
	if e.dead {
		e.mu.Unlock()
		return errors.New("process killed")
	}
	e.now = e.now.Add(d)
	e.mu.Unlock()
	time.Sleep(time.Millisecond) // let the fake nodes progress in real time; the fake clock alone would time out first
	return nil
}

// revive simulates the new panel process after the container was recreated.
func (e *fakeEnv) revive() {
	e.mu.Lock()
	e.dead = false
	e.mu.Unlock()
}

func testTiming() dockerUpdateTiming {
	return dockerUpdateTiming{
		Poll:         2 * time.Second,
		Settle:       20 * time.Second,
		NodeTimeout:  5 * time.Minute,
		PanelSettle:  30 * time.Second,
		ResumeSettle: 30 * time.Second,
		ResumeWindow: 20 * time.Minute,
	}
}

func waitJob(t *testing.T, r *dockerUpdateRunner) *DockerUpdateJob {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		j := r.Snapshot()
		if j != nil && j.State != DockerUpdateJobRunning {
			return j
		}
		time.Sleep(2 * time.Millisecond)
	}
	t.Fatalf("job did not finish: %+v", r.Snapshot())
	return nil
}

func nodeByName(j *DockerUpdateJob, name string) DockerUpdateJobNode {
	for _, n := range j.Nodes {
		if n.Name == name {
			return n
		}
	}
	return DockerUpdateJobNode{}
}

type resumeManagedEnv struct {
	*fakeEnv
	queries int
}

func (e *resumeManagedEnv) RolloutManaged(ctx context.Context, n *model.Node) (bool, error) {
	e.queries++
	if e.queries == 1 {
		return false, errors.New("temporary disconnect")
	}
	return e.fakeEnv.RolloutManaged(ctx, n)
}

func TestDockerUpdateJobResumeLostManagedReply(t *testing.T) {
	env := &resumeManagedEnv{fakeEnv: newFakeEnv(&fakeNode{id: 1, name: "staged", oldV: "2.18.0", mode: "rollout"})}
	now := env.Now().UnixMilli()
	j := &DockerUpdateJob{
		ID: "123456abcdef", State: DockerUpdateJobRunning, Phase: "workers", MultiNode: true, StartedAt: now, UpdatedAt: now,
		Nodes: []DockerUpdateJobNode{
			{ID: 1, Enable: true, Name: "staged", Status: DockerUpdateStepTriggering, TriggeredAt: now, VersionBefore: "2.18.0"},
			{ID: 2, Enable: true, Name: "legacy", Status: DockerUpdateStepUpdated, VersionAfter: "2.18.1"},
		},
		Panel: DockerUpdateJobPanel{Status: DockerUpdateStepPending, VersionBefore: env.PanelVersion()},
	}
	if err := env.Save(j); err != nil {
		t.Fatal(err)
	}
	r := newDockerUpdateRunner(env, testTiming())
	r.Resume()
	got := waitJob(t, r)
	if env.queries != 2 || strings.Join(env.triggerOrder, ",") != "PANEL" || got.State != DockerUpdateJobDone ||
		got.Nodes[0].Status != DockerUpdateStepSkipped || got.Nodes[0].Message != "sharx-rollout" || got.Nodes[0].VersionAfter != "" {
		t.Fatalf("unexpected resumed job: %+v, status checks %d, triggers %v", got, env.queries, env.triggerOrder)
	}
}

func TestDockerUpdateJobManagedStatusCompatibility(t *testing.T) {
	testdb.New(t)
	for _, tc := range []struct {
		name                 string
		status               int
		body                 string
		wantManaged, wantErr bool
	}{
		{"managed", 200, `{"enabled":false,"rolloutManaged":true}`, true, false},
		{"watchtower", 200, `{"enabled":true,"rolloutManaged":false}`, false, false},
		{"legacy", 200, `{"enabled":false}`, false, false},
		{"missing", 404, "", false, false},
		{"unavailable", 503, "", false, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.Method != http.MethodGet || r.URL.Path != "/api/v1/docker-updater" || r.Header.Get("Authorization") == "" {
					t.Error("expected authenticated read-only status check")
					w.WriteHeader(http.StatusBadRequest)
					return
				}
				w.WriteHeader(tc.status)
				_, _ = w.Write([]byte(tc.body))
			}))
			defer srv.Close()
			got, err := (&realDockerUpdateEnv{}).RolloutManaged(t.Context(), &model.Node{Address: srv.URL})
			if got != tc.wantManaged || (err != nil) != tc.wantErr {
				t.Fatalf("got managed=%t, err=%v", got, err)
			}
		})
	}
}

func TestDockerUpdateJobMixedWorkers(t *testing.T) {
	env := newFakeEnv(
		&fakeNode{id: 1, name: "staged", oldV: "2.18.0", mode: "rollout"},
		&fakeNode{id: 2, name: "legacy", oldV: "2.17.9", newV: "2.18.1", mode: "normal"},
	)
	r := newDockerUpdateRunner(env, testTiming())
	if _, err := r.Start(); err != nil {
		t.Fatal(err)
	}
	j := waitJob(t, r)
	staged := nodeByName(j, "staged")
	if j.State != DockerUpdateJobDone || j.Panel.Status != DockerUpdateStepUpdated ||
		nodeByName(j, "legacy").Status != DockerUpdateStepUpdated ||
		staged.Status != DockerUpdateStepSkipped || staged.Message != "sharx-rollout" || staged.VersionAfter != "" {
		t.Fatalf("unexpected mixed update: %+v", j)
	}
}

func TestDockerUpdateRecognizesOnlyManagedConflict(t *testing.T) {
	db := testdb.New(t)
	if err := (&SettingService{}).SetMultiNodeMode(true); err != nil {
		t.Fatal(err)
	}
	for _, worker := range []struct {
		name   string
		status int
		code   string
	}{
		{"staged", http.StatusConflict, dockerupdater.RolloutManagedCode},
		{"legacy", http.StatusOK, ""},
		{"misconfigured", http.StatusBadRequest, ""},
		{"other conflict", http.StatusConflict, "OTHER"},
		{"wrong status", http.StatusBadRequest, dockerupdater.RolloutManagedCode},
	} {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.Method != http.MethodPost || r.URL.Path != "/api/v1/docker-updater/trigger" {
				http.NotFound(w, r)
				return
			}
			w.WriteHeader(worker.status)
			_ = json.NewEncoder(w).Encode(map[string]string{"code": worker.code})
		}))
		t.Cleanup(srv.Close)
		seedNode(t, db, worker.name, srv.URL)
	}
	results := TriggerWorkersDockerUpdate(t.Context())
	if len(results) != 5 {
		t.Fatalf("got %d worker results", len(results))
	}
	for _, result := range results {
		ok := result.Name == "legacy" || result.Name == "staged"
		if result.OK != ok || result.Skipped != (result.Name == "staged") || (result.Error == "") != ok {
			t.Fatalf("incorrect update result for %q", result.Name)
		}
	}
}

func TestDockerUpdateJob_remoteFirstThenLocalThenPanel(t *testing.T) {
	env := newFakeEnv(
		&fakeNode{id: 1, name: "local", colocated: true, oldV: "1.7.22", newV: "1.7.25", mode: "normal"},
		&fakeNode{id: 2, name: "remoteA", oldV: "1.7.22", newV: "1.7.25", mode: "normal"},
		&fakeNode{id: 3, name: "remoteB", oldV: "1.7.22", newV: "1.7.25", mode: "normal"},
	)
	r := newDockerUpdateRunner(env, testTiming())
	if _, err := r.Start(); err != nil {
		t.Fatal(err)
	}
	j := waitJob(t, r)

	order := strings.Join(env.triggerOrder, ",")
	if !strings.HasSuffix(order, "local,PANEL") {
		t.Fatalf("co-located node and panel must go last, got %s", order)
	}
	for _, n := range j.Nodes {
		if n.Status != DockerUpdateStepUpdated || n.VersionAfter != "1.7.25" {
			t.Fatalf("%s: %+v", n.Name, n)
		}
	}
	if j.State != DockerUpdateJobDone || j.Panel.Status != DockerUpdateStepUpdated {
		t.Fatalf("job = %+v", j)
	}
}

func TestDockerUpdateJob_droppedConnectionIsNotAnError(t *testing.T) {
	// The updater's HTTP call dies with the node it is updating — that must count as success.
	env := newFakeEnv(&fakeNode{id: 1, name: "n1", oldV: "1.7.22", newV: "1.7.25", mode: "normal"})
	r := newDockerUpdateRunner(env, testTiming())
	_, _ = r.Start()
	j := waitJob(t, r)
	if n := nodeByName(j, "n1"); n.Status != DockerUpdateStepUpdated || n.Message != "" {
		t.Fatalf("n1 = %+v", n)
	}
}

func TestDockerUpdateJob_alreadyLatestNodeIsUpToDateNotFailed(t *testing.T) {
	env := newFakeEnv(
		&fakeNode{id: 1, name: "moved", oldV: "1.7.22", newV: "1.7.25", mode: "normal"},
		&fakeNode{id: 2, name: "current", oldV: "1.7.25", newV: "1.7.25", mode: "uptodate"},
	)
	r := newDockerUpdateRunner(env, testTiming())
	_, _ = r.Start()
	j := waitJob(t, r)
	if n := nodeByName(j, "current"); n.Status != DockerUpdateStepUpToDate {
		t.Fatalf("current = %+v", n)
	}
	if j.State != DockerUpdateJobDone {
		t.Fatalf("state = %s", j.State)
	}
}

func TestDockerUpdateJob_nodeLeftBehindIsFlagged(t *testing.T) {
	env := newFakeEnv(
		&fakeNode{id: 1, name: "ok", oldV: "1.7.22", newV: "1.7.25", mode: "normal"},
		&fakeNode{id: 2, name: "stuck", oldV: "1.7.22", newV: "1.7.25", mode: "uptodate"},
	)
	r := newDockerUpdateRunner(env, testTiming())
	_, _ = r.Start()
	j := waitJob(t, r)
	n := nodeByName(j, "stuck")
	if n.Status != DockerUpdateStepError || !strings.Contains(n.Message, "1.7.25") {
		t.Fatalf("stuck = %+v", n)
	}
	if j.State != DockerUpdateJobFailed {
		t.Fatalf("state = %s", j.State)
	}
	if nodeByName(j, "ok").Status != DockerUpdateStepUpdated {
		t.Fatalf("healthy node must not be affected: %+v", nodeByName(j, "ok"))
	}
}

func TestDockerUpdateJob_updaterRejectionFailsOnlyThatNode(t *testing.T) {
	env := newFakeEnv(
		&fakeNode{id: 1, name: "bad", oldV: "1.7.22", newV: "1.7.25", mode: "hardfail"},
		&fakeNode{id: 2, name: "good", oldV: "1.7.22", newV: "1.7.25", mode: "normal"},
	)
	r := newDockerUpdateRunner(env, testTiming())
	_, _ = r.Start()
	j := waitJob(t, r)
	if n := nodeByName(j, "bad"); n.Status != DockerUpdateStepError || !strings.Contains(n.Message, "watchtower") {
		t.Fatalf("bad = %+v", n)
	}
	if nodeByName(j, "good").Status != DockerUpdateStepUpdated {
		t.Fatalf("good = %+v", nodeByName(j, "good"))
	}
}

// The reported bug: a node on the panel's own host shares its Watchtower, so triggering it
// recreates the panel too. The new panel process must finish the job with correct results.
func TestDockerUpdateJob_resumesAfterPanelIsRecreatedBySharedWatchtower(t *testing.T) {
	env := newFakeEnv(
		&fakeNode{id: 1, name: "local", colocated: true, killsPanel: true, oldV: "1.7.22", newV: "1.7.25", mode: "normal"},
		&fakeNode{id: 2, name: "remote", oldV: "1.7.22", newV: "1.7.25", mode: "normal"},
	)
	first := newDockerUpdateRunner(env, testTiming())
	if _, err := first.Start(); err != nil {
		t.Fatal(err)
	}
	// Wait until the "process" is killed by the shared Watchtower.
	deadline := time.Now().Add(5 * time.Second)
	for {
		env.mu.Lock()
		killed := env.panelKilled
		env.mu.Unlock()
		if killed {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("panel was never killed")
		}
		time.Sleep(2 * time.Millisecond)
	}
	time.Sleep(20 * time.Millisecond) // let the dead runner's goroutines unwind

	// New process: same database, new version.
	env.revive()
	env.mu.Lock()
	env.now = env.now.Add(40 * time.Second)
	env.node(1).newV = "1.7.25"
	env.node(1).mode = "normal"
	env.mu.Unlock()

	second := newDockerUpdateRunner(env, testTiming())
	second.Resume()
	j := waitJob(t, second)

	if j.State != DockerUpdateJobDone {
		t.Fatalf("state = %s: %+v", j.State, j)
	}
	if n := nodeByName(j, "remote"); n.Status != DockerUpdateStepUpdated {
		t.Fatalf("remote = %+v", n)
	}
	if n := nodeByName(j, "local"); n.Status != DockerUpdateStepUpdated || n.VersionAfter != "1.7.25" {
		t.Fatalf("local = %+v", n)
	}
	if j.Panel.Status != DockerUpdateStepUpdated || j.Panel.VersionAfter != "1.7.25" {
		t.Fatalf("panel = %+v", j.Panel)
	}
}

func TestDockerUpdateJob_panelRestartAfterItsOwnTriggerIsSuccess(t *testing.T) {
	env := newFakeEnv(&fakeNode{id: 1, name: "n", oldV: "1.7.22", newV: "1.7.25", mode: "normal"})
	first := newDockerUpdateRunner(env, testTiming())
	_, _ = first.Start()
	deadline := time.Now().Add(5 * time.Second)
	for {
		env.mu.Lock()
		killed := env.panelKilled
		env.mu.Unlock()
		if killed {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("panel never triggered")
		}
		time.Sleep(2 * time.Millisecond)
	}
	time.Sleep(20 * time.Millisecond)
	env.revive()

	second := newDockerUpdateRunner(env, testTiming())
	second.Resume()
	j := waitJob(t, second)
	if j.State != DockerUpdateJobDone || j.Panel.Status != DockerUpdateStepUpdated || j.Panel.VersionAfter != "1.7.25" {
		t.Fatalf("job = %+v", j)
	}
}

func TestDockerUpdateJob_panelAlreadyCurrentIsUpToDate(t *testing.T) {
	env := newFakeEnv(&fakeNode{id: 1, name: "n", oldV: "1.7.25", newV: "1.7.25", mode: "uptodate"})
	env.panelMode = "uptodate"
	env.panelV = "1.7.25"
	r := newDockerUpdateRunner(env, testTiming())
	_, _ = r.Start()
	j := waitJob(t, r)
	if j.Panel.Status != DockerUpdateStepUpToDate || j.State != DockerUpdateJobDone {
		t.Fatalf("job = %+v", j)
	}
}

func TestDockerUpdateJob_staleRunningJobIsAbandonedNotResumed(t *testing.T) {
	env := newFakeEnv(&fakeNode{id: 1, name: "n", oldV: "1.7.22", newV: "1.7.25", mode: "normal"})
	stale := &DockerUpdateJob{ID: "x", State: DockerUpdateJobRunning, Phase: "workers", UpdatedAt: env.now.Add(-time.Hour).UnixMilli(),
		Panel: DockerUpdateJobPanel{Status: DockerUpdateStepPending}, Nodes: []DockerUpdateJobNode{{ID: 1, Name: "n", Enable: true, Status: DockerUpdateStepRestarting, TriggeredAt: 1}}}
	_ = env.Save(stale)
	r := newDockerUpdateRunner(env, testTiming())
	r.Resume()
	got := r.Snapshot()
	if got.State != DockerUpdateJobFailed || got.Phase != "abandoned" {
		t.Fatalf("job = %+v", got)
	}
	if len(env.triggerOrder) != 0 {
		t.Fatalf("an abandoned job must not trigger anything: %v", env.triggerOrder)
	}
}

func TestDockerUpdateJob_startWhileRunningReturnsSameJob(t *testing.T) {
	env := newFakeEnv(&fakeNode{id: 1, name: "n", oldV: "1.7.22", newV: "1.7.25", mode: "normal"})
	r := newDockerUpdateRunner(env, testTiming())
	a, _ := r.Start()
	b, _ := r.Start()
	if a.ID != b.ID {
		t.Fatalf("a second Start during a run must not create a new job: %s vs %s", a.ID, b.ID)
	}
	waitJob(t, r)
}

func TestDockerUpdateJob_balancerUpdatesAlongsideNodes(t *testing.T) {
	env := newFakeEnv(&fakeNode{id: 1, name: "node1", oldV: "1.7.22", newV: "1.7.25", mode: "normal"})
	env.balancers = []*fakeBalancer{
		{id: 1, name: "lb1", oldV: "2.1.9", newV: "2.2.0", mode: "normal"},
	}
	r := newDockerUpdateRunner(env, testTiming())
	if _, err := r.Start(); err != nil {
		t.Fatal(err)
	}
	j := waitJob(t, r)

	if len(j.Balancers) != 1 {
		t.Fatalf("expected 1 balancer in the job, got %+v", j.Balancers)
	}
	lb := j.Balancers[0]
	if lb.Status != DockerUpdateStepUpdated || lb.VersionAfter != "2.2.0" {
		t.Fatalf("balancer = %+v", lb)
	}
	if j.State != DockerUpdateJobDone {
		t.Fatalf("job = %+v", j)
	}
	found := false
	for _, name := range env.triggerOrder {
		if name == "lb1" {
			found = true
		}
	}
	if !found {
		t.Fatalf("balancer was never triggered: %v", env.triggerOrder)
	}
}

func TestDockerUpdateJob_balancerRejectionDoesNotFailNodes(t *testing.T) {
	env := newFakeEnv(&fakeNode{id: 1, name: "node1", oldV: "1.7.22", newV: "1.7.25", mode: "normal"})
	env.balancers = []*fakeBalancer{
		{id: 1, name: "lb1", oldV: "2.1.9", newV: "", mode: "hardfail"},
	}
	r := newDockerUpdateRunner(env, testTiming())
	if _, err := r.Start(); err != nil {
		t.Fatal(err)
	}
	j := waitJob(t, r)

	if j.Balancers[0].Status != DockerUpdateStepError {
		t.Fatalf("balancer should have failed: %+v", j.Balancers[0])
	}
	if j.Nodes[0].Status != DockerUpdateStepUpdated {
		t.Fatalf("a failed balancer must not affect nodes: %+v", j.Nodes[0])
	}
	if j.State != DockerUpdateJobFailed {
		t.Fatalf("job must be marked failed overall: %+v", j)
	}
}

func TestIsLocalHost(t *testing.T) {
	local := []net.IP{net.ParseIP("62.60.151.147"), net.ParseIP("10.0.0.5")}
	lookup := func(h string) ([]string, error) {
		if h == "vipfree.win" {
			return []string{"62.60.151.147"}, nil
		}
		return []string{"88.209.248.7"}, nil
	}
	cases := []struct {
		host string
		want bool
	}{
		{"62.60.151.147", true},
		{"127.0.0.1", true},
		{"localhost", true},
		{"[::1]", true},
		{"vipfree.win", true},
		{"88.209.248.7", false},
		{"other.example", false},
		{"", false},
	}
	for _, c := range cases {
		if got := isLocalHost(c.host, local, lookup); got != c.want {
			t.Errorf("isLocalHost(%q) = %v, want %v", c.host, got, c.want)
		}
	}
}

func TestVersionLess(t *testing.T) {
	cases := []struct {
		a, b string
		want bool
	}{
		{"1.7.22", "1.7.25", true},
		{"1.7.25", "1.7.22", false},
		{"1.7.25", "1.7.25", false},
		{"", "1.0.0", true},
		{"1.7.9", "1.7.10", true},
		{"v1.8.0", "1.7.99", false},
		{"1.7.25-rc1", "1.7.25", false},
	}
	for _, c := range cases {
		if got := versionLess(c.a, c.b); got != c.want {
			t.Errorf("versionLess(%q,%q) = %v, want %v", c.a, c.b, got, c.want)
		}
	}
}
