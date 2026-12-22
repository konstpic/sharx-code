package service

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"

	"github.com/konstpic/sharx-code/v2/database/model"
	telemtinstall "github.com/konstpic/sharx-code/v2/telemt/install"
	toml "github.com/pelletier/go-toml/v2"
)

// Validate the structured fields and extra parameters together, without loading
// customer credentials or looking up a WEB address on the panel's DNS server.
// Binding, DNS and per-node overrides are resolved when the node is configured.
func validateTelemtCandidate(in *model.Inbound) error {
	candidate := *in
	candidate.Tag = "validate"
	users := []TelemtAccessUser{{Username: "validate", Secret: "0123456789abcdef0123456789abcdef", Enable: true}}
	raw, err := buildTelemtToml(&candidate, users, "", 0, "", func(_ string, port int) (string, error) {
		return fmt.Sprintf("203.0.113.10:%d", port), nil
	})
	if err != nil {
		return err
	}
	var doc map[string]any
	if err := toml.Unmarshal([]byte(raw), &doc); err != nil {
		return fmt.Errorf("telemt: invalid generated TOML: %w", err)
	}
	// Never expand node-side include files on the panel.
	if _, ok := doc["include"]; ok {
		return nil
	}
	server, _ := doc["server"].(map[string]any)
	api, _ := server["api"].(map[string]any)
	if api == nil {
		return fmt.Errorf("telemt: missing server.api section")
	}
	// healthcheck parses and validates the file before checking this flag. When
	// disabled it returns immediately, without binding sockets or probing an API.
	api["enabled"] = false
	delete(api, "auth_header")
	data, err := toml.Marshal(doc)
	if err != nil {
		return fmt.Errorf("telemt: cannot prepare configuration for validation")
	}
	return checkTelemtSource(telemtinstall.ResolveBinaryPath(), data)
}

func checkTelemtSource(bin string, data []byte) error {
	path, err := filepath.Abs(bin)
	if err != nil {
		return nil
	}
	if st, err := os.Stat(path); err != nil || st.IsDir() {
		return nil
	}
	ctx, cancel := context.WithTimeout(context.Background(), 4*time.Second)
	defer cancel()
	// Unknown commands can start the daemon on old builds. Never try the
	// subcommand unless the local version supports it. The catalog and the
	// existing node-version checks still apply even without a local executable.
	version, err := exec.CommandContext(ctx, path, "--version").Output()
	if err != nil {
		return nil
	}
	v := strings.TrimSpace(strings.TrimPrefix(strings.ToLower(strings.TrimSpace(string(version))), "telemt"))
	if _, ok := telemtVersionParts(v); !ok || telemtVersionLess(v, "3.4.10") {
		return nil
	}
	dir, err := os.MkdirTemp("", "telemt-validate-")
	if err != nil {
		return fmt.Errorf("telemt: cannot create validation directory: %w", err)
	}
	defer os.RemoveAll(dir)
	cfgPath := filepath.Join(dir, "config.toml")
	if err := os.WriteFile(cfgPath, data, 0600); err != nil {
		return fmt.Errorf("telemt: cannot write validation file: %w", err)
	}
	cmd := exec.CommandContext(ctx, path, "healthcheck", cfgPath)
	cmd.Dir = dir
	text, err := cmd.CombinedOutput()
	if err == nil {
		return nil
	}
	if ctx.Err() != nil {
		return fmt.Errorf("telemt: configuration validation timed out")
	}
	// Rust TOML diagnostics can include source lines with upstream credentials.
	// Return only catalog keys, never the command's raw output.
	msg := string(text)
	if strings.Contains(msg, "config load failed:") {
		key := ""
		for _, param := range TelemtParamCatalog() {
			if len(param.Key) > len(key) && strings.Contains(msg, param.Key) {
				key = param.Key
			}
		}
		if key != "" {
			return fmt.Errorf("telemt: configuration rejected by %s (check %s)", v, key)
		}
		return fmt.Errorf("telemt: configuration rejected by %s", v)
	}
	return fmt.Errorf("telemt: configuration validation failed: %w", err)
}
