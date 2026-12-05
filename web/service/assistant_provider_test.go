package service

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"

	"github.com/konstpic/sharx-code/v2/database/testdb"
)

func TestAssistantWebProviderKeyIsWriteOnlyAndBoundToURL(t *testing.T) {
	testdb.New(t)
	a := &Assistant{}
	t.Setenv("SHARX_ASSISTANT_BASE_URL", "")
	t.Setenv("SHARX_ASSISTANT_MODEL", "")
	s, err := a.Status()
	if err != nil || s.Mode != "builtin" || s.ModelURL != assistantModelURL || s.Enabled {
		t.Fatal(s.Mode, err)
	}
	cfg := s.AssistantConfig
	cfg.Mode = "remote"
	cfg.Model = "qa"
	cfg.BaseURL = "https://models.example.org/v1"
	key := "test-provider-key"
	if err = a.Configure(cfg, &key); err != nil {
		t.Fatal(err)
	}
	s, err = a.Status()
	public, _ := json.Marshal(s)
	raw, errDB := (&SettingService{}).getString("assistantProvider")
	if err != nil || errDB != nil || !s.HasKey || strings.Contains(raw, key) || strings.Contains(string(public), key) {
		t.Fatal("key leaked or missing")
	}
	cfg.Model = "other"
	if err = a.Configure(cfg, nil); err != nil {
		t.Fatal(err)
	}
	stored, _ := assistantConfig()
	e, close, err := a.endpoint(context.Background(), stored)
	close()
	if err != nil || e.key != key {
		t.Fatal("key lost on model change")
	}
	cfg.BaseURL = "https://another.example.org/v1"
	if err = a.Configure(cfg, nil); err != nil {
		t.Fatal(err)
	}
	s, _ = a.Status()
	if s.HasKey {
		t.Fatal("key transferred to another provider")
	}
	cfg.Mode = "builtin"
	cfg.ModelURL = "file:///tmp/download"
	if a.Configure(cfg, nil) == nil {
		t.Fatal("accepted non-HTTPS model URL")
	}
}
func TestAssistantDownloadChecksHashAndModelFormat(t *testing.T) {
	t.Setenv("XUI_DATA_FOLDER", t.TempDir())
	if err := os.MkdirAll(assistantDir(), 0700); err != nil {
		t.Fatal(err)
	}
	const payload = "GGUF-test-data"
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { fmt.Fprint(w, payload) }))
	defer srv.Close()
	sha := fmt.Sprintf("%x", sha256.Sum256([]byte(payload)))
	var n int64
	progress := func(current, _ int64) { n = current }
	if e := fetchAssistantAsset(context.Background(), srv.URL, strings.Repeat("0", 64), 100, true, progress); e == nil {
		t.Fatal("accepted wrong digest")
	}
	if e := fetchAssistantAsset(context.Background(), srv.URL, sha, 4, true, progress); e == nil {
		t.Fatal("accepted oversized download")
	}
	if e := fetchAssistantAsset(context.Background(), srv.URL, sha, 100, true, progress); e != nil || n != int64(len(payload)) || !hasAssistantAsset(sha) {
		t.Fatal("valid download", e)
	}
	if e := fetchAssistantAsset(context.Background(), srv.URL, "", 100, true, progress); e != nil {
		t.Fatal(e)
	}
	cached := assistantAsset(assistantModelCacheID(srv.URL, ""))
	actual, err := os.ReadFile(cached + ".sha256")
	if err != nil || string(actual) != sha {
		t.Fatal("computed digest missing", err)
	}
	info, _ := os.Stat(assistantAsset(sha))
	if info.Mode().Perm()&0111 != 0 {
		t.Fatal("model data is executable")
	}
}
func TestAssistantNewObjectReferences(t *testing.T) {
	snap := assistantInventory{Rows: map[string][]assistantResource{"hosts": {{ID: 1, Name: "Old"}}}}
	for _, tc := range []struct {
		q    string
		want int
	}{{"хост для подключения #1, затем пакет из нового хоста", 0}, {"добавь ещё хост и создай пакет из хоста #1", 1}} {
		steps := []AssistantStep{{Tool: "create_host"}, {Tool: "create_bundle", HostIDs: []int{1}}}
		assistantNewReferences(tc.q, snap, steps)
		if steps[1].HostIDs[0] != tc.want {
			t.Fatal(tc.q)
		}
	}
}

func TestAssistantNamedReadPreservesOneRequestedRoot(t *testing.T) {
	for _, tc := range []struct {
		q, resource string
		id          int
	}{{"Глянь ноду номер 76767, живая?", "nodes", 76767}, {"Что внутри пакета #4?", "bundles", 4}} {
		r, ok := assistantNamedRead(tc.q)
		if !ok || r.ID != tc.id || r.Resource != tc.resource {
			t.Fatal(r)
		}
	}
	if _, ok := assistantNamedRead("сравни пакет #4 и пакет #5"); ok {
		t.Fatal("collapsed two requested objects")
	}
}

func TestAssistantDirectToolIsOnlyAProposal(t *testing.T) {
	for _, input := range []string{
		`{"kind":"verify_proxy","inboundId":9,"clientId":4}`,
		`{"tool":"verify_proxy","inboundId":9,"clientId":4}`,
		`{"kind":"plan","steps":[{"tool":"verify_proxy","inboundId":9,"clientId":4}]}`,
	} {
		got, err := decodeAssistantDecision(input)
		if err != nil || got.Kind != "plan" || len(got.Steps) != 1 {
			t.Fatal(got, err)
		}
		step := got.Steps[0]
		if step.Tool != "verify_proxy" || step.InboundID != 9 || step.ClientID != 4 {
			t.Fatal(step)
		}
	}
	if _, err := decodeAssistantDecision(`{"tool":"verify_proxy","inboundId":9,"unknown":"anything"}`); err == nil {
		t.Fatal("accepted unknown tool argument")
	}
}

func TestAssistantEnvironmentKeyStaysWithItsProvider(t *testing.T) {
	testdb.New(t)
	t.Setenv("SHARX_ASSISTANT_BASE_URL", "https://env.example/v1")
	t.Setenv("SHARX_ASSISTANT_MODEL", "env-model")
	t.Setenv("SHARX_ASSISTANT_API_KEY", "test-env-only")
	a := &Assistant{}
	s, err := a.Status()
	if err != nil || s.Mode != "env" || !s.HasKey {
		t.Fatal(s.Mode, err)
	}
	cfg := s.AssistantConfig
	cfg.Mode = "remote"
	cfg.BaseURL = "https://web.example/v1"
	if err = a.Configure(cfg, nil); err != nil {
		t.Fatal(err)
	}
	saved, err := assistantConfig()
	if err != nil {
		t.Fatal(err)
	}
	endpoint, close, err := a.endpoint(context.Background(), saved)
	defer close()
	if err != nil || endpoint.key != "" {
		t.Fatal("environment key crossed providers", err)
	}
}

func TestAssistantProviderBearerTransport(t *testing.T) {
	for _, tc := range []struct {
		url          string
		keyed, valid bool
	}{
		{"https://models.example/v1", true, true}, {"http://models.example/v1", true, false},
		{"http://models.example/v1", false, true}, {"http://127.0.0.1:8080/v1", true, true},
		{"http://[::1]:8080/v1", true, true}, {"http://127.0.0.1.example/v1", true, false},
		{"http://127.0.0.1@models.example/v1", true, false},
	} {
		if assistantProviderURL(tc.url, tc.keyed) != tc.valid {
			t.Fatal(tc.url)
		}
	}
	t.Setenv("SHARX_ASSISTANT_BASE_URL", "http://models.example/v1")
	t.Setenv("SHARX_ASSISTANT_MODEL", "qa")
	t.Setenv("SHARX_ASSISTANT_API_KEY", "test-only")
	e, ok := assistantEnvironment()
	if ok {
		t.Fatal("unsafe environment accepted")
	}
	if _, err := assistantDecide(context.Background(), e, nil, 8); err != errAssistantProviderTransport {
		t.Fatal("expected transport rejection before provider I/O", err)
	}
}
func TestAssistantProviderNeverForwardsRedirectedBearer(t *testing.T) {
	for _, code := range []int{http.StatusFound, http.StatusTemporaryRedirect, http.StatusPermanentRedirect} {
		dest := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) { t.Error("redirect followed") }))
		hops := 0
		src := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			hops++
			if r.Header.Get("Authorization") != "Bearer test-only" {
				t.Error("missing original bearer")
			}
			http.Redirect(w, r, dest.URL, code)
		}))
		_, err := assistantDecide(context.Background(), assistantEndpoint{src.URL, "test", "test-only"}, nil, 8)
		src.Close()
		dest.Close()
		if hops != 1 || err == nil {
			t.Fatalf("redirect %d (%d requests): %v", code, hops, err)
		}
	}
}
func TestAssistantProviderRejectsLegacyPlaintextBearer(t *testing.T) {
	testdb.New(t)
	a := &Assistant{}
	cfg := AssistantConfig{Mode: "remote", BaseURL: "http://models.example/v1", Model: "test"}
	key := "test-only"
	if err := a.Configure(cfg, &key); err != errAssistantProviderTransport {
		t.Fatal(err)
	}
	// An existing sealed record is rejected even before attempting decryption.
	b, _ := json.Marshal(storedAssistantProvider{AssistantConfig: cfg, Sealed: "legacy-sealed-value"})
	if err := (&SettingService{}).setString("assistantProvider", string(b)); err != nil {
		t.Fatal(err)
	}
	st, err := a.Status()
	if err != nil || st.Configured {
		t.Fatal("legacy transport appears usable", err)
	}
	saved, _ := assistantConfig()
	if _, _, err := a.endpoint(context.Background(), saved); err != errAssistantProviderTransport {
		t.Fatal(err)
	}
	if err := a.Configure(cfg, nil); err != errAssistantProviderTransport {
		t.Fatal("key retained on HTTP", err)
	}
	empty := ""
	if err := a.Configure(cfg, &empty); err != nil {
		t.Fatal("clearing legacy key failed", err)
	}
}
