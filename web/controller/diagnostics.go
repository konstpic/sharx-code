package controller

import (
	"context"
	"crypto/x509"
	"encoding/json"
	"encoding/pem"
	"io"
	"net/http"
	"os"
	"regexp"
	"strings"
	"sync"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/konstpic/sharx-code/v2/config"
)

type certInfo struct {
	Service string `json:"service"`
	State   string `json:"state"`
	Expires int64  `json:"expires,omitempty"`
}

func certificate(service, path string, err error) certInfo {
	info := certInfo{Service: service, State: "unavailable"}
	if err != nil {
		return info
	}
	if path == "" {
		info.State = "unconfigured"
		return info
	}
	if st, e := os.Stat(path); e != nil || !st.Mode().IsRegular() {
		return info
	}
	f, e := os.Open(path)
	if e != nil {
		return info
	}
	defer f.Close()
	data, e := io.ReadAll(io.LimitReader(f, 1<<20))
	if e != nil {
		return info
	}
	block, _ := pem.Decode(data)
	if block == nil || block.Type != "CERTIFICATE" {
		return info
	}
	cert, e := x509.ParseCertificate(block.Bytes)
	if e != nil {
		return info
	}
	info.Expires = cert.NotAfter.Unix()
	now := time.Now()
	switch {
	case now.Before(cert.NotBefore):
		info.State = "notYetValid"
	case !now.Before(cert.NotAfter):
		info.State = "expired"
	case cert.NotAfter.Sub(now) <= 30*24*time.Hour:
		info.State = "expiring"
	default:
		info.State = "valid"
	}
	return info
}
func (a *ServerController) certificates(c *gin.Context) {
	path, err := a.settingService.GetCertFile()
	sub, subErr := a.settingService.GetSubCertFile()
	c.Header("Cache-Control", "no-store")
	jsonObj(c, []certInfo{certificate("panel", path, err), certificate("subscription", sub, subErr)}, nil)
}

type coreRelease struct {
	Name      string `json:"name"`
	Repo      string `json:"repo"`
	Bundled   string `json:"bundled"`
	Latest    string `json:"latest,omitempty"`
	Notes     string `json:"notes,omitempty"`
	CheckedAt int64  `json:"checkedAt"`
	Tags      bool   `json:"tags,omitempty"`
}

func officialCores() []coreRelease {
	return []coreRelease{
		{Name: "SharX", Repo: "konstpic/SharX", Bundled: config.GetVersion()},
		{Name: "Xray", Repo: "XTLS/Xray-core", Bundled: "26.12.22"},
		{Name: "Telemt", Repo: "telemt/telemt", Bundled: "3.5.18"},
		{Name: "AmneziaWG-go", Repo: "amnezia-vpn/amneziawg-go", Bundled: "3.1.20261221", Tags: true},
		{Name: "AmneziaWG tools", Repo: "amnezia-vpn/amneziawg-tools", Bundled: "3.1.20260812"},
	}
}

var stableTag = regexp.MustCompile(`^v?[0-9]{1,9}\.[0-9]{1,9}\.[0-9]{1,9}$`)

func (r *coreRelease) lookup(ctx context.Context, client *http.Client) {
	r.CheckedAt = time.Now().Unix()
	path := "/releases/latest"
	if r.Tags {
		path = "/tags?per_page=10"
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, "https://api.github.com/repos/"+r.Repo+path, nil)
	if err != nil {
		return
	}
	req.Header.Set("Accept", "application/vnd.github+json")
	req.Header.Set("User-Agent", "SharX-release-monitor")
	res, err := client.Do(req)
	if err != nil {
		return
	}
	defer res.Body.Close()
	if res.StatusCode != http.StatusOK {
		return
	}
	dec := json.NewDecoder(io.LimitReader(res.Body, 512<<10))
	if r.Tags {
		var tags []struct{ Name string }
		if dec.Decode(&tags) != nil {
			return
		}
		for _, tag := range tags {
			if stableTag.MatchString(tag.Name) {
				r.Latest = tag.Name
				break
			}
		}
		return
	}
	var data struct {
		Tag               string `json:"tag_name"`
		Body              string
		Draft, Prerelease bool
	}
	if dec.Decode(&data) != nil || data.Draft || data.Prerelease || !stableTag.MatchString(data.Tag) {
		return
	}
	r.Latest = data.Tag
	notes := []rune(strings.TrimSpace(data.Body))
	if len(notes) > 600 {
		notes = append(notes[:600], '…')
	}
	r.Notes = string(notes)
}

type releaseCache struct {
	mu      sync.Mutex
	rows    []coreRelease
	expires time.Time
}

var releases releaseCache

// Only explicit requests contact GitHub. Coalesce concurrent checks across sessions.
func (s *releaseCache) list(client *http.Client) []coreRelease {
	s.mu.Lock()
	defer s.mu.Unlock()
	if time.Now().Before(s.expires) {
		return s.rows
	}
	rows := officialCores()
	ctx, cancel := context.WithTimeout(context.Background(), 7*time.Second)
	defer cancel()
	var wg sync.WaitGroup
	for i := range rows {
		wg.Go(func() { rows[i].lookup(ctx, client) })
	}
	wg.Wait()
	ttl := time.Hour
	for _, r := range rows {
		if r.Latest == "" {
			ttl = 15 * time.Minute
			break
		}
	}
	s.rows = rows
	s.expires = time.Now().Add(ttl)
	return rows
}
func coreReleases(c *gin.Context) {
	client := &http.Client{CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	jsonObj(c, releases.list(client), nil)
}
