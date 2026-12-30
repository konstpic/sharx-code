package service

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"

	"github.com/konstpic/sharx-code/v2/config"
	"github.com/konstpic/sharx-code/v2/database"
	"github.com/konstpic/sharx-code/v2/database/model"
)

// isLocalHost reports whether host (an IP or a name) points at this machine: loopback, one of the
// local interface addresses, or a name that resolves to one of them.
func isLocalHost(host string, local []net.IP, lookup func(string) ([]string, error)) bool {
	host = strings.Trim(strings.TrimSpace(host), "[]")
	if host == "" {
		return false
	}
	if strings.EqualFold(host, "localhost") {
		return true
	}
	ips := []net.IP{}
	if ip := net.ParseIP(host); ip != nil {
		ips = append(ips, ip)
	} else if lookup != nil {
		addrs, err := lookup(host)
		if err != nil {
			return false
		}
		for _, a := range addrs {
			if ip := net.ParseIP(a); ip != nil {
				ips = append(ips, ip)
			}
		}
	}
	for _, ip := range ips {
		if ip.IsLoopback() {
			return true
		}
		for _, l := range local {
			if l.Equal(ip) {
				return true
			}
		}
	}
	return false
}

func localInterfaceIPs() []net.IP {
	addrs, err := net.InterfaceAddrs()
	if err != nil {
		return nil
	}
	var out []net.IP
	for _, a := range addrs {
		switch v := a.(type) {
		case *net.IPNet:
			out = append(out, v.IP)
		case *net.IPAddr:
			out = append(out, v.IP)
		}
	}
	return out
}

func hostOfNode(n *model.Node) string {
	u, err := url.Parse(nodeRequestBaseURL(n))
	if err != nil {
		return ""
	}
	return u.Hostname()
}

type realDockerUpdateEnv struct {
	nodes     NodeService
	balancers BalancerService
}

func (e *realDockerUpdateEnv) ListNodes() ([]*model.Node, error) { return e.nodes.GetAllNodes() }

func (e *realDockerUpdateEnv) MultiNode() bool {
	multi, err := (&SettingService{}).GetMultiNodeMode()
	return err == nil && multi
}

func (e *realDockerUpdateEnv) IsColocated(n *model.Node) bool {
	lookup := func(h string) ([]string, error) {
		ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
		defer cancel()
		return net.DefaultResolver.LookupHost(ctx, h)
	}
	return isLocalHost(hostOfNode(n), localInterfaceIPs(), lookup)
}

func (e *realDockerUpdateEnv) TriggerNode(ctx context.Context, n *model.Node) error {
	return e.nodes.TriggerDockerUpdaterOnNode(ctx, n)
}

// RolloutManaged reconciles a lost trigger response without asking the worker
// to update again. Older agents expose only "enabled" or lack this route.
func (e *realDockerUpdateEnv) RolloutManaged(ctx context.Context, n *model.Node) (bool, error) {
	client, err := e.nodes.createHTTPClient(n, 5*time.Second)
	if err != nil {
		return false, err
	}
	client.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, nodeRequestBaseURL(n)+"/api/v1/docker-updater", nil)
	if err != nil {
		return false, err
	}
	if err = e.nodes.setNodeAuthHeader(n, req); err != nil {
		return false, err
	}
	resp, err := client.Do(req)
	if err != nil {
		return false, err
	}
	defer resp.Body.Close()
	switch resp.StatusCode {
	case http.StatusNotFound, http.StatusMethodNotAllowed:
		return false, nil
	case http.StatusOK:
		var status struct{ Enabled, RolloutManaged bool }
		if err := json.NewDecoder(io.LimitReader(resp.Body, 4096)).Decode(&status); err != nil {
			return false, err
		}
		return status.RolloutManaged && !status.Enabled, nil
	default:
		return false, fmt.Errorf("worker updater status: HTTP %d", resp.StatusCode)
	}
}

// ProbeNode reads the node's unauthenticated /health: reachability and the running build version.
func (e *realDockerUpdateEnv) ProbeNode(ctx context.Context, n *model.Node) (dockerNodeProbe, error) {
	cctx, cancel := context.WithTimeout(ctx, 4*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(cctx, http.MethodGet, nodeRequestBaseURL(n)+"/health", nil)
	if err != nil {
		return dockerNodeProbe{}, err
	}
	resp, err := (&http.Client{Timeout: 5 * time.Second}).Do(req)
	if err != nil {
		return dockerNodeProbe{}, err
	}
	defer resp.Body.Close()
	body, _ := io.ReadAll(io.LimitReader(resp.Body, 64<<10))
	if resp.StatusCode != http.StatusOK {
		return dockerNodeProbe{}, fmt.Errorf("health: HTTP %d", resp.StatusCode)
	}
	var h map[string]interface{}
	_ = json.Unmarshal(body, &h)
	return dockerNodeProbe{Online: true, Version: extractNodeWorkerVersion(h)}, nil
}

func (e *realDockerUpdateEnv) ListBalancers() ([]*model.Balancer, error) { return e.balancers.List() }

func (e *realDockerUpdateEnv) TriggerBalancer(ctx context.Context, b *model.Balancer) error {
	return e.balancers.TriggerDockerUpdaterOnBalancer(ctx, b)
}

// ProbeBalancer reads the balancer agent's unauthenticated /health: reachability and agent version.
func (e *realDockerUpdateEnv) ProbeBalancer(ctx context.Context, b *model.Balancer) (dockerBalancerProbe, error) {
	cctx, cancel := context.WithTimeout(ctx, 4*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(cctx, http.MethodGet, balancerAgentBaseURL(b)+"/health", nil)
	if err != nil {
		return dockerBalancerProbe{}, err
	}
	resp, err := (&http.Client{Timeout: 5 * time.Second}).Do(req)
	if err != nil {
		return dockerBalancerProbe{}, err
	}
	defer resp.Body.Close()
	body, _ := io.ReadAll(io.LimitReader(resp.Body, 64<<10))
	if resp.StatusCode != http.StatusOK {
		return dockerBalancerProbe{}, fmt.Errorf("health: HTTP %d", resp.StatusCode)
	}
	var h map[string]interface{}
	_ = json.Unmarshal(body, &h)
	version, _ := h["agentVersion"].(string)
	return dockerBalancerProbe{Online: true, Version: strings.TrimSpace(version)}, nil
}

func (e *realDockerUpdateEnv) PanelVersion() string { return strings.TrimSpace(config.GetVersion()) }

func (e *realDockerUpdateEnv) TriggerPanel(ctx context.Context) error {
	return TriggerPanelDockerUpdate(ctx)
}

func (e *realDockerUpdateEnv) PrepWorkers() error { return PrepWorkersForDockerUpdate() }

func (e *realDockerUpdateEnv) FinishWorkers() error { return FinishWorkersForDockerUpdate() }

func (e *realDockerUpdateEnv) Load() (*DockerUpdateJob, error) {
	s := SettingService{}
	setting, err := s.getSetting(dockerUpdateJobSettingKey)
	if database.IsNotFound(err) || (err == nil && strings.TrimSpace(setting.Value) == "") {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var j DockerUpdateJob
	if err := json.Unmarshal([]byte(setting.Value), &j); err != nil {
		return nil, err
	}
	return &j, nil
}

func (e *realDockerUpdateEnv) Save(j *DockerUpdateJob) error {
	v, err := marshalJob(j)
	if err != nil {
		return err
	}
	return (&SettingService{}).saveSetting(dockerUpdateJobSettingKey, v)
}

func (e *realDockerUpdateEnv) Now() time.Time { return time.Now() }

func (e *realDockerUpdateEnv) Sleep(ctx context.Context, d time.Duration) error {
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-time.After(d):
		return nil
	}
}

var (
	dockerUpdateRunnerMu  sync.Mutex
	dockerUpdateRunnerVal *dockerUpdateRunner
)

func dockerUpdateJobRunner() *dockerUpdateRunner {
	dockerUpdateRunnerMu.Lock()
	defer dockerUpdateRunnerMu.Unlock()
	if dockerUpdateRunnerVal == nil {
		dockerUpdateRunnerVal = newDockerUpdateRunner(&realDockerUpdateEnv{}, defaultDockerUpdateTiming())
	}
	return dockerUpdateRunnerVal
}

// StartDockerUpdateJob starts (or returns the running) panel + workers update job.
func StartDockerUpdateJob() (*DockerUpdateJob, error) { return dockerUpdateJobRunner().Start() }

// GetDockerUpdateJob returns the current or last update job, or nil if there never was one.
func GetDockerUpdateJob() *DockerUpdateJob { return dockerUpdateJobRunner().Snapshot() }

// ResumeDockerUpdateJob continues an update job interrupted by a panel restart. Call once at startup.
func ResumeDockerUpdateJob() { dockerUpdateJobRunner().Resume() }
