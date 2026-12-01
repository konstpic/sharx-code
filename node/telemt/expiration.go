package telemt

import (
	"bytes"
	"encoding/json"
	"fmt"
	"maps"
	"net"
	"net/http"
	"net/url"
	"reflect"
	"slices"
	"time"

	"github.com/pelletier/go-toml/v2"
)

// Split out the per-user dates, keeping all other TOML fields (including unknown ones)
// for comparison before taking the narrower live-update path.
func splitExpirations(config string) (map[string]any, map[string]string, bool) {
	var doc map[string]any
	if toml.Unmarshal([]byte(config), &doc) != nil {
		return nil, nil, false
	}
	access, ok := doc["access"].(map[string]any)
	if !ok {
		return nil, nil, false
	}
	dates := map[string]string{}
	if raw, exists := access["user_expirations"]; exists {
		entries, ok := raw.(map[string]any)
		if !ok {
			return nil, nil, false
		}
		for user, value := range entries {
			date, ok := value.(string)
			if !ok {
				return nil, nil, false
			}
			dates[user] = date
		}
		delete(access, "user_expirations")
	}
	return doc, dates, true
}

func (s *procState) applyExpirations(config string) (bool, error) {
	oldConfig, oldDates, ok := splitExpirations(s.config)
	if !ok {
		return false, nil
	}
	newConfig, newDates, ok := splitExpirations(config)
	if !ok || !reflect.DeepEqual(oldConfig, newConfig) {
		return false, nil
	}
	if len(s.pendingExpirations) == 0 && maps.Equal(oldDates, newDates) {
		return false, nil
	}

	var doc telemtTomlRoot
	if err := toml.Unmarshal([]byte(config), &doc); err != nil {
		return false, err
	}
	api := doc.Server.API
	if !api.Enabled {
		return false, fmt.Errorf("control API is disabled")
	}
	host, port, err := net.SplitHostPort(api.Listen)
	if err != nil {
		return false, fmt.Errorf("invalid control API listen address")
	}
	if host == "" || host == "0.0.0.0" {
		host = "127.0.0.1"
	} else if host == "::" {
		host = "::1"
	}
	base := "http://" + net.JoinHostPort(host, port)
	// Reconcile even if the next payload reverts a partially successful batch.
	if s.pendingExpirations == nil {
		s.pendingExpirations = map[string]bool{}
	}
	for user, date := range oldDates {
		if next, ok := newDates[user]; !ok || date != next {
			s.pendingExpirations[user] = true
		}
	}
	for user, date := range newDates {
		if old, ok := oldDates[user]; !ok || date != old {
			s.pendingExpirations[user] = true
		}
	}
	for _, user := range slices.Sorted(maps.Keys(s.pendingExpirations)) {
		var expiration *string
		if date, ok := newDates[user]; ok {
			expiration = &date
		}
		if err := patchExpiration(base, api.AuthHeader, user, expiration); err != nil {
			return false, fmt.Errorf("user %q: %w", user, err)
		}
	}
	s.pendingExpirations = nil
	return true, nil
}

var expirationHTTPClient = &http.Client{
	Timeout:       5 * time.Second,
	CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
}

func patchExpiration(base, auth, user string, date *string) error {
	body, err := json.Marshal(struct {
		Expiration *string `json:"expiration_rfc3339"`
	}{date})
	if err != nil {
		return err
	}
	req, err := http.NewRequest(http.MethodPatch, base+"/v1/users/"+url.PathEscape(user), bytes.NewReader(body))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/json")
	if auth != "" {
		req.Header.Set("Authorization", auth)
	}
	resp, err := expirationHTTPClient.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK && resp.StatusCode != http.StatusAccepted {
		return fmt.Errorf("control API returned HTTP %d", resp.StatusCode)
	}
	return nil
}
