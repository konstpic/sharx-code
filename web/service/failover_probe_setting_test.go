package service

import (
	"strings"
	"testing"

	"github.com/konstpic/sharx-code/v2/web/entity"
)

// TestValidateFailoverProbeSettings covers the CodeRabbit finding: Xray parses
// burstObservatory interval/timeout with time.ParseDuration, so a bare number
// such as "60" must be rejected at save time; empty keeps the built-in default.
func TestValidateFailoverProbeSettings(t *testing.T) {
	valid := []entity.AllSetting{
		{},
		{SubJsonFailoverProbeDestination: "https://[2001:db8::1]:8443/204"},
		{SubJsonFailoverProbeInterval: "60s", SubJsonFailoverProbeTimeout: "10s"},
		{SubJsonFailoverProbeInterval: "1m30s", SubJsonFailoverProbeTimeout: "500ms"},
		{SubJsonFailoverProbeInterval: " 60s ", SubJsonFailoverProbeTimeout: ""},
	}
	for i, as := range valid {
		as := as
		if err := validateFailoverProbeSettings(&as); err != nil {
			t.Fatalf("valid case %d: unexpected error: %v", i, err)
		}
	}
	invalid := []entity.AllSetting{
		{SubJsonFailoverProbeDestination: "http://[not-ipv6]/"},
		{SubJsonFailoverProbeDestination: "http://2001:db8::1/"},
		{SubJsonFailoverProbeDestination: "https://example.test/a#fragment"},
		{SubJsonFailoverProbeDestination: "https://example.test/invalid path"},
		{SubJsonFailoverProbeDestination: "https://example.test:0"},
		{SubJsonFailoverProbeInterval: "-5m"},
		{SubJsonFailoverProbeTimeout: "0s"},
		{SubJsonFailoverProbeInterval: "60"},
		{SubJsonFailoverProbeTimeout: "10"},
		{SubJsonFailoverProbeInterval: "60 seconds"},
		{SubJsonFailoverProbeTimeout: "soon"},
	}
	for i, as := range invalid {
		as := as
		if err := validateFailoverProbeSettings(&as); err == nil {
			t.Fatalf("invalid case %d (%+v): expected an error", i, as)
		}
	}
}

func TestUpdateAllSettingRejectsNonDurationProbe(t *testing.T) {
	svc := SettingService{}
	for _, tc := range []struct {
		field    string
		interval string
		timeout  string
	}{
		{"subJsonFailoverProbeInterval", "60", "10s"},
		{"subJsonFailoverProbeTimeout", "60s", "10"},
	} {
		t.Run(tc.field, func(t *testing.T) {
			settings := entity.AllSetting{
				LoginMaxFails: 5, LoginFailWindowSec: 300, LoginBanSec: 600,
				SubJsonFailoverProbeInterval: tc.interval,
				SubJsonFailoverProbeTimeout:  tc.timeout,
			}
			if err := settings.CheckValid(); err != nil {
				t.Fatalf("unexpected general settings error: %v", err)
			}
			if err := svc.UpdateAllSetting(&settings); err == nil || !strings.Contains(err.Error(), tc.field) {
				t.Fatalf("expected a validation error for %s, got %v", tc.field, err)
			}
		})
	}
}
