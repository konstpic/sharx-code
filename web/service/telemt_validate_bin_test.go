package service

import (
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/konstpic/sharx-code/v2/database/model"
)

func testTelemtChecker(t *testing.T, script string) {
	t.Helper()
	if runtime.GOOS == "windows" {
		t.Skip("test executable is a shell script")
	}
	bin := filepath.Join(t.TempDir(), "telemt")
	if err := os.WriteFile(bin, []byte("#!/bin/sh\nset -eu\n"+script), 0700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("TELEMT_BIN", bin)
}

func TestTelemtPreSaveIsOffline(t *testing.T) {
	testTelemtChecker(t, `
if [ "$1" = "--version" ]; then echo "telemt 3.5.17"; exit 0; fi
[ "$1" = "healthcheck" ]
[ -f "$2" ]
grep -q 'max_connections = 1234' "$2"
grep -q '203.0.113.10:443' "$2"
grep -q 'validate' "$2"
! grep -q 'auth_header' "$2" || exit 5
awk '/^\[server.api\]$/{api=1; next} /^\[/{api=0} api&&/^enabled = false$/{ok=1} END{exit !ok}' "$2"
echo "$2" > "$CHECK_PATH"
`)
	marker := filepath.Join(t.TempDir(), "path")
	t.Setenv("CHECK_PATH", marker)
	in := &model.Inbound{Protocol: model.Telemt, Port: 8443, Enable: true, Settings: `{"telemt":{"apiAuthHeader":"dummy","maxConnections":1234,"web":{"enabled":true,"vhostHost":"example.invalid"}}}`}
	original := *in
	if err := ValidateTelemtInbound(in); err != nil {
		t.Fatal(err)
	}
	file, err := os.ReadFile(marker)
	if err != nil {
		t.Fatal("validation not invoked", err)
	}
	if _, err := os.Stat(strings.TrimSpace(string(file))); !os.IsNotExist(err) {
		t.Fatal("temporary input not removed")
	}
	if in.Settings != original.Settings || in.Tag != original.Tag {
		t.Fatal("preflight modified the inbound")
	}
}

func TestTelemtPreSaveRejectsAndRedacts(t *testing.T) {
	testTelemtChecker(t, `
if [ "$1" = "--version" ]; then echo "3.5.17"; exit 0; fi
echo 'config load failed: rpc_proxy_req_every: invalid value dummy-sensitive-output' >&2
exit 1
`)
	in := &model.Inbound{Protocol: model.Telemt, Enable: true, Port: 8443, Settings: `{"telemt":{}}`}
	err := ValidateTelemtInbound(in)
	if err == nil || !strings.Contains(err.Error(), "rpc_proxy_req_every") || strings.Contains(err.Error(), "dummy-sensitive-output") {
		t.Fatalf("bad rejection: %v", err)
	}
	in.Enable = false
	if err := ValidateTelemtInbound(in); err != nil {
		t.Fatal(err)
	}
}

func TestTelemtPreSaveUnsupportedBinary(t *testing.T) {
	in := &model.Inbound{Protocol: model.Telemt, Enable: true, Port: 8443, Settings: `{"telemt":{}}`}
	t.Setenv("TELEMT_BIN", filepath.Join(t.TempDir(), "missing"))
	if err := ValidateTelemtInbound(in); err != nil {
		t.Fatal(err)
	}
	testTelemtChecker(t, `
if [ "$1" = "--version" ]; then echo "telemt 3.1.1"; exit 0; fi
exit 7
`)
	if err := ValidateTelemtInbound(in); err != nil {
		t.Fatal(err)
	}
	in.Settings = `{"telemt":{"params":{"bogus":true}}}`
	if err := ValidateTelemtInbound(in); err == nil {
		t.Fatal("catalog validation was skipped")
	}
}

func TestTelemtReleaseBinary(t *testing.T) {
	bin := os.Getenv("SHARX_TEST_TELEMT")
	if bin == "" {
		t.Skip("requires a release binary")
	}
	t.Setenv("TELEMT_BIN", bin)
	in := &model.Inbound{Protocol: model.Telemt, Enable: true, Port: 8443, Settings: `{"telemt":{}}`}
	if err := ValidateTelemtInbound(in); err != nil {
		t.Fatal(err)
	}
	in.Settings = `{"telemt":{"params":{"server.client_mss":"1200","server.client_mss_bulk":"1400","server.client_mss_prefix":"full"}}}`
	if err := validateTelemtCandidate(in); err != nil {
		t.Fatalf("3.5.18 catalog: %v", err)
	}
	if err := checkTelemtSource(bin, []byte("[server\n")); err == nil || !strings.Contains(err.Error(), "configuration rejected") {
		t.Fatalf("malformed TOML should fail validation, got %v", err)
	}
}
