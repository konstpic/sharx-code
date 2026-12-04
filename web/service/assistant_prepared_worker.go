package service

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/netip"
	"os"
	"strconv"
	"strings"
	"time"
	"unicode"

	"github.com/konstpic/sharx-code/v2/database"
	"github.com/konstpic/sharx-code/v2/database/model"
	"gorm.io/gorm"
)

// Only operator configuration supplies the worker API origin. Plans and
// model responses may select the configured name but cannot set this address.
type assistantPreparedWorker struct {
	name, api, publicHost string
	publicPort            int
}

// AssistantWorkerConfig contains only the two operator-selected endpoints and the
// display name. Worker credentials are already managed by PanelPairingService.
type AssistantWorkerConfig struct {
	Name       string `json:"name"`
	APIURL     string `json:"apiUrl"`
	PublicHost string `json:"publicHost"`
	PublicPort int    `json:"publicPort"`
}

func environmentWorkerConfig() AssistantWorkerConfig {
	cfg := AssistantWorkerConfig{Name: os.Getenv("XUI_ASSISTANT_WORKER_NAME"), APIURL: os.Getenv("XUI_ASSISTANT_WORKER_API_URL"), PublicHost: os.Getenv("XUI_ASSISTANT_WORKER_PUBLIC_HOST"), PublicPort: 443}
	if p := strings.TrimSpace(os.Getenv("XUI_ASSISTANT_WORKER_PUBLIC_PORT")); p != "" {
		cfg.PublicPort, _ = strconv.Atoi(p)
	}
	return cfg
}

func savedWorkerConfig() (cfg AssistantWorkerConfig, saved bool, err error) {
	raw, err := (&SettingService{}).getString("assistantPreparedWorker")
	if err != nil {
		return cfg, false, err
	}
	if raw == "" {
		return environmentWorkerConfig(), false, nil
	}
	err = json.Unmarshal([]byte(raw), &cfg)
	return cfg, true, err
}

func configuredAssistantWorker() (assistantPreparedWorker, error) {
	cfg, _, err := savedWorkerConfig()
	if err != nil {
		return assistantPreparedWorker{}, err
	}
	return cfg.validated()
}

func (cfg AssistantWorkerConfig) validated() (assistantPreparedWorker, error) {
	t := assistantPreparedWorker{name: strings.TrimSpace(cfg.Name), api: assistantExplicitNodeURL(strings.TrimSpace(cfg.APIURL)), publicHost: strings.TrimSpace(cfg.PublicHost), publicPort: cfg.PublicPort}
	ip, err := netip.ParseAddr(t.publicHost)
	validHost := err == nil && ip.Unmap().IsGlobalUnicast() && ip.Zone() == ""
	if err != nil {
		h := strings.ToLower(t.publicHost)
		validHost = len(h) <= 253 && nodeRegistrationHost.MatchString(h) && h != "localhost" && !strings.HasSuffix(h, ".localhost") && strings.Trim(h, "0123456789.") != ""
	}
	if t.name == "" || len(t.name) > 50 || strings.IndexFunc(t.name, unicode.IsControl) >= 0 || t.api == "" || !validHost || t.publicPort < 1 || t.publicPort > 65535 {
		return assistantPreparedWorker{}, errors.New("supply a worker name, HTTP(S) API origin with an explicit port, public hostname or IP and port 1–65535")
	}
	return t, nil
}

func assistantPreparedWorkerTarget() (name, publicAddress string, publicPort int, err error) {
	target, err := configuredAssistantWorker()
	return target.name, target.publicHost, target.publicPort, err
}

// Verify the protected native status response before inserting a row. In
// particular a successful public /health does not authenticate the worker.
func verifyAssistantWorker(ctx context.Context, node *model.Node) error {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, nodeRequestBaseURL(node)+"/api/v1/status", nil)
	if err != nil {
		return err
	}
	if err := (&NodeService{}).setNodeAuthHeader(node, req); err != nil {
		return err
	}
	client := http.Client{Timeout: 5 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	resp, err := client.Do(req)
	if err != nil {
		return fmt.Errorf("could not reach configured worker: %w", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("configured worker rejected status request (HTTP %d)", resp.StatusCode)
	}
	var st struct {
		Running      *bool  `json:"running"`
		SharxVersion string `json:"sharxVersion"`
	}
	if err := json.NewDecoder(io.LimitReader(resp.Body, 1<<20)).Decode(&st); err != nil || st.Running == nil || st.SharxVersion == "" {
		return errors.New("configured worker returned an invalid status response")
	}
	node.WorkerVersion = st.SharxVersion
	return nil
}

func registerAssistantPreparedWorker(ctx context.Context, expectedName string) (int, string, error) {
	t, err := configuredAssistantWorker()
	if err != nil || expectedName != t.name {
		return 0, "", errors.New("prepared worker configuration does not match the plan")
	}
	return t.register(ctx)
}

func (t assistantPreparedWorker) register(ctx context.Context) (int, string, error) {
	on, err := (&SettingService{}).GetMultiNodeMode()
	if err != nil || !on {
		return 0, "", errors.New("worker registration requires multi-node mode")
	}
	n := model.Node{Name: t.name, Address: t.api, Enable: true, Status: "online"}
	if _, err = (&NodeService{}).PrepareNodePairing(&n); err != nil {
		return 0, "", err
	}
	start := time.Now()
	if err = verifyAssistantWorker(ctx, &n); err != nil {
		return 0, "", err
	}
	n.ResponseTime = time.Since(start).Milliseconds()
	n.LastCheck = time.Now().Unix()
	err = database.GetDB().WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		// Native registration can insert into the same table. Serialize the short
		// lookup + insert, keeping network I/O outside this transaction.
		if err := tx.Exec("LOCK TABLE nodes IN SHARE ROW EXCLUSIVE MODE").Error; err != nil {
			return err
		}
		var existing []model.Node
		if err := tx.Where("name = ? OR rtrim(address, '/') = ?", n.Name, n.Address).Find(&existing).Error; err != nil {
			return err
		}
		if len(existing) == 0 {
			return tx.Create(&n).Error
		}
		if len(existing) != 1 || existing[0].Name != n.Name || strings.TrimRight(existing[0].Address, "/") != n.Address || !existing[0].Enable || !existing[0].IsPairingMode() {
			return errors.New("an existing node conflicts with the prepared worker")
		}
		n.Id = existing[0].Id
		return tx.Model(&n).Updates(map[string]any{"worker_version": n.WorkerVersion, "last_check": n.LastCheck, "response_time": n.ResponseTime, "status": n.Status}).Error
	})
	if err != nil {
		return 0, "", err
	}
	return n.Id, n.Name, nil
}

func (t assistantPreparedWorker) config() AssistantWorkerConfig {
	return AssistantWorkerConfig{Name: t.name, APIURL: t.api, PublicHost: t.publicHost, PublicPort: t.publicPort}
}

// PreparedWorkerSettings only publishes values after validation, so a mistaken
// URL containing credentials in the environment can never appear in the UI.
func (*Assistant) PreparedWorkerSettings() (AssistantWorkerConfig, bool, error) {
	cfg, saved, err := savedWorkerConfig()
	if err != nil {
		return AssistantWorkerConfig{}, false, err
	}
	t, err := cfg.validated()
	if err != nil {
		if saved {
			return AssistantWorkerConfig{}, true, err
		}
		return AssistantWorkerConfig{PublicPort: 443}, false, nil
	}
	return t.config(), saved, nil
}

func (a *Assistant) ConfigurePreparedWorker(cfg *AssistantWorkerConfig) error {
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.busy {
		return errors.New("wait for the active assistant action to finish")
	}
	raw := ""
	if cfg != nil {
		t, err := cfg.validated()
		if err != nil {
			return err
		}
		data, err := json.Marshal(t.config())
		if err != nil {
			return err
		}
		raw = string(data)
	}
	if err := (&SettingService{}).setString("assistantPreparedWorker", raw); err != nil {
		return err
	}
	for id, plan := range a.plans {
		for _, step := range plan.Steps {
			if step.Tool == "register_worker" {
				delete(a.plans, id)
				break
			}
		}
	}
	return nil
}
