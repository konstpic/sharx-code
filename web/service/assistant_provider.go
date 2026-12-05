package service

import (
	"context"
	"encoding/json"
	"errors"
	"net/netip"
	"net/url"
	"os"
	"strings"
	"time"

	"github.com/konstpic/sharx-code/v2/web/authn"
)

const assistantModelURL = "https://huggingface.co/Qwen/Qwen3-4B-GGUF/resolve/bc640142c66e1fdd12af0bd68f40445458f3869b/Qwen3-4B-Q4_K_M.gguf"
const assistantModelSHA = "7485fe6f11af29433bc51cab58009521f205840f5b4ae3a32fa7f92e8534fdf5"

type AssistantConfig struct {
	Mode     string `json:"mode"`
	BaseURL  string `json:"baseUrl"`
	Model    string `json:"model"`
	ModelURL string `json:"modelUrl"`
	SHA      string `json:"sha256"`
}

type storedAssistantProvider struct {
	AssistantConfig
	Sealed string `json:"sealed,omitempty"`
}

type AssistantStatus struct {
	AssistantConfig
	Enabled     bool              `json:"enabled"`
	Configured  bool              `json:"configured"`
	HasKey      bool              `json:"hasKey"`
	Environment bool              `json:"environment"`
	Download    assistantDownload `json:"download"`
}
type assistantEndpoint struct{ url, model, key string }

func assistantURL(raw string, httpsOnly bool) bool {
	u, err := url.Parse(raw)
	return len(raw) <= 2048 && err == nil && u.Hostname() != "" && u.User == nil && (httpsOnly || u.RawQuery == "") && u.Fragment == "" && (u.Scheme == "https" || !httpsOnly && u.Scheme == "http")
}

var errAssistantProviderTransport = errors.New("Use HTTPS for a provider with an API key, or an explicit loopback IP for a local provider")

func assistantProviderURL(raw string, keyed bool) bool {
	if !assistantURL(raw, false) {
		return false
	}
	u, _ := url.Parse(raw)
	if !keyed || u.Scheme == "https" {
		return true
	}
	// A literal loopback address cannot be redirected by DNS and bypasses the
	// default HTTP proxy. The built-in inference process binds to 127.0.0.1.
	ip, err := netip.ParseAddr(u.Hostname())
	return err == nil && ip.Unmap().IsLoopback()
}

func assistantEnvironment() (assistantEndpoint, bool) {
	p := assistantEndpoint{strings.TrimRight(strings.TrimSpace(os.Getenv("SHARX_ASSISTANT_BASE_URL")), "/"), strings.TrimSpace(os.Getenv("SHARX_ASSISTANT_MODEL")), os.Getenv("SHARX_ASSISTANT_API_KEY")}
	return p, assistantProviderURL(p.url, p.key != "") && p.model != ""
}

func assistantConfig() (storedAssistantProvider, error) {
	var saved storedAssistantProvider
	raw, err := (&SettingService{}).getString("assistantProvider")
	if err != nil {
		return saved, err
	}
	if raw != "" {
		err = json.Unmarshal([]byte(raw), &saved)
		return saved, err
	}
	saved.Mode = "builtin"
	if e, _ := assistantEnvironment(); assistantURL(e.url, false) && e.model != "" {
		saved.Mode = "env"
	}
	saved.ModelURL = assistantModelURL
	saved.SHA = assistantModelSHA
	return saved, nil
}

func (a *Assistant) Status() (AssistantStatus, error) {
	a.mu.Lock()
	defer a.mu.Unlock()
	var status AssistantStatus
	cfg, err := assistantConfig()
	if err != nil {
		return status, err
	}
	status.AssistantConfig = cfg.AssistantConfig
	status.Enabled, err = a.Enabled()
	if err != nil {
		return status, err
	}
	env, ok := assistantEnvironment()
	status.Environment = ok
	status.Configured = true
	switch cfg.Mode {
	case "builtin":
		status.Download = a.local.status(cfg)
		if status.Enabled && status.Download.State == "new" {
			a.local.prepare(cfg)
			status.Download = a.local.status(cfg)
		}
	case "remote":
		status.HasKey = cfg.Sealed != ""
		status.Configured = assistantProviderURL(cfg.BaseURL, status.HasKey) && cfg.Model != ""
	case "env":
		status.Configured = ok
		status.Model = env.model
		status.BaseURL = env.url
		status.HasKey = env.key != ""
	default:
		status.Configured = false
	}
	return status, nil
}

func (a *Assistant) Configure(cfg AssistantConfig, key *string) error {
	a.mu.Lock()
	defer a.mu.Unlock()
	old, err := assistantConfig()
	if err != nil {
		return err
	}
	cfg.BaseURL = strings.TrimRight(strings.TrimSpace(cfg.BaseURL), "/")
	cfg.Model = strings.TrimSpace(cfg.Model)
	cfg.ModelURL = strings.TrimSpace(cfg.ModelURL)
	cfg.SHA = strings.ToLower(strings.TrimSpace(cfg.SHA))
	if cfg.ModelURL == "" {
		cfg.ModelURL = assistantModelURL
	}
	if cfg.ModelURL == assistantModelURL {
		cfg.SHA = assistantModelSHA
	}
	if !assistantURL(cfg.ModelURL, true) || (cfg.SHA != "" && !validAssistantDigest(cfg.SHA)) {
		return errors.New("Supply an HTTPS GGUF URL and a valid optional SHA-256")
	}
	if cfg.Mode == "remote" && (!assistantURL(cfg.BaseURL, false) || len(cfg.Model) == 0 || len(cfg.Model) > 160) {
		return errors.New("Supply an API base URL and model identifier")
	}
	if cfg.Mode == "env" {
		if _, ok := assistantEnvironment(); !ok {
			return errors.New("Environment provider is not configured")
		}
	}
	if cfg.Mode != "builtin" && cfg.Mode != "remote" && cfg.Mode != "env" {
		return errors.New("Unknown provider mode")
	}
	next := storedAssistantProvider{AssistantConfig: cfg}
	if old.BaseURL == cfg.BaseURL {
		next.Sealed = old.Sealed
	}
	if key != nil {
		if len(*key) > 8192 {
			return errors.New("Provider key is too long")
		}
		if *key == "" {
			next.Sealed = ""
		} else {
			secret, e := (&SettingService{}).GetSecret()
			if e != nil || len(secret) == 0 {
				return errors.New("Panel secret unavailable")
			}
			next.Sealed, err = authn.Seal(secret, *key)
			if err != nil {
				return err
			}
		}
	}
	if cfg.Mode == "remote" && !assistantProviderURL(cfg.BaseURL, next.Sealed != "") {
		return errAssistantProviderTransport
	}
	b, err := json.Marshal(next)
	if err != nil {
		return err
	}
	if err = (&SettingService{}).setString("assistantProvider", string(b)); err != nil {
		return err
	}
	a.cancelActiveRequests()
	a.plans = nil
	a.local.stop()
	on, err := a.Enabled()
	if err != nil {
		return err
	}
	if on && cfg.Mode == "builtin" {
		a.local.prepare(next)
	}
	return nil
}

func (a *Assistant) endpoint(ctx context.Context, cfg storedAssistantProvider) (assistantEndpoint, func(), error) {
	done := func() {}
	switch cfg.Mode {
	case "env":
		e, ok := assistantEnvironment()
		if ok {
			return e, done, nil
		}
	case "builtin":
		return a.local.start(ctx, cfg)
	case "remote":
		e := assistantEndpoint{url: cfg.BaseURL, model: cfg.Model}
		if !assistantProviderURL(cfg.BaseURL, cfg.Sealed != "") {
			return e, done, errAssistantProviderTransport
		}
		if cfg.Sealed != "" {
			secret, err := (&SettingService{}).GetSecret()
			if err != nil {
				return e, done, err
			}
			e.key, err = authn.Open(secret, cfg.Sealed)
			if err != nil {
				return e, done, errors.New("Provider key could not be decrypted")
			}
		}
		return e, done, nil
	}
	return assistantEndpoint{}, done, errors.New("Assistant provider is unavailable")
}

func (a *Assistant) TestProvider(ctx context.Context) error {
	ctx, done, err := a.begin(ctx, false)
	if err != nil {
		return err
	}
	defer done()
	cfg, err := assistantConfig()
	if err != nil {
		return err
	}
	if cfg.Mode == "builtin" {
		on, e := a.Enabled()
		if e != nil || !on {
			return errors.New("Enable the local assistant before testing")
		}
	}
	endpoint, close, err := a.endpoint(ctx, cfg)
	if err != nil {
		return err
	}
	defer close()
	probe, cancel := context.WithTimeout(ctx, 2*time.Minute)
	defer cancel()
	budget := 384
	if cfg.Mode == "builtin" {
		budget = 128
	}
	d, err := assistantDecide(probe, endpoint, []AssistantMessage{{"user", `Return exactly this JSON: {"kind":"report","reads":[{"resource":"nodes"}]}`}}, budget)
	if err != nil {
		return err
	}
	if d.Kind != "report" || len(d.Reads) != 1 || d.Reads[0].Resource != "nodes" {
		return errors.New("Provider did not return the requested structured response")
	}
	return nil
}
