package service

import (
	"testing"

	"github.com/konstpic/sharx-code/v2/web/entity"
)

// TestValidateFailoverProbeSettings covers the CodeRabbit finding: Xray parses
// burstObservatory interval/timeout with time.ParseDuration, so a bare number
// such as "60" must be rejected at save time; empty keeps the built-in default.
func TestValidateFailoverProbeSettings(t *testing.T) {
	valid := []entity.AllSetting{
		{},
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
	if err := svc.UpdateAllSetting(&entity.AllSetting{SubJsonFailoverProbeInterval: "60"}); err == nil {
		t.Fatal("expected an error for a bare-number probe interval")
	}
	if err := svc.UpdateAllSetting(&entity.AllSetting{SubJsonFailoverProbeTimeout: "10"}); err == nil {
		t.Fatal("expected an error for a bare-number probe timeout")
	}
}
