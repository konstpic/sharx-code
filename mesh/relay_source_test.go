package mesh

import (
	"context"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func TestForwardDeliveryUsesEachEntryOverlay(t *testing.T) {
	slot := 2
	sent := map[string][][]string{}
	c := Controller{ctx: context.Background(), ports: map[string]int{"443": 3}, enrolled: map[string]Enrolled{
		"b1": {Node: "balancer-1", Role: "entry", Overlay: "10.203.0.5", Transport: "embedded"},
		"n3": {Node: "node-3", Role: "entry", Overlay: "10.203.0.7", Transport: "embedded"},
		"n2": {Node: "node-2", Role: "exit", Overlay: "10.203.0.2", Slot: &slot},
	}, relays: map[string]*RelayState{"n2": {On: true}}, bridge: func(_ context.Context, action string, b json.RawMessage) (any, error) {
		if action == "ports" {
			return []int{443}, nil
		}
		var q struct {
			UUID, Operation string
			Data            struct {
				Rules []struct {
					ID, Source, Target string
					Maps               [][]any
				}
			}
		}
		if action != "mesh-agent" || json.Unmarshal(b, &q) != nil || q.Operation != "forward" || q.Data.Rules == nil {
			t.Fatal("incorrect relay delivery")
		}
		rows := []string{}
		for _, r := range q.Data.Rules {
			if r.ID != "n2" || r.Target != "10.203.0.2" || len(r.Maps) != 2 {
				t.Fatal("incorrect exit or maps")
			}
			rows = append(rows, r.Source)
		}
		sent[q.UUID] = append(sent[q.UUID], rows)
		return struct{}{}, nil
	}}
	if e := c.pushForwards("", false); e != nil {
		t.Fatal(e)
	}
	if s := sent["node-3"]; len(s) != 1 || len(s[0]) != 1 || s[0][0] != "10.203.0.7" {
		t.Fatal("wrong node entry source")
	}
	if s := sent["balancer-1"]; len(s) != 1 || len(s[0]) != 1 || s[0][0] != "10.203.0.5" {
		t.Fatal("wrong balancer entry source")
	}
	if e := c.pushForwards("n2", false); e != nil {
		t.Fatal(e)
	}
	for _, k := range []string{"node-3", "balancer-1"} {
		if s := sent[k]; len(s) != 2 || len(s[1]) != 0 {
			t.Fatal("disable did not flush both entries")
		}
	}
	c.enrolled["n4"] = Enrolled{Node: "node-4", Role: "entry", Overlay: "10.203.0.7", Transport: "embedded"}
	if e := c.pushForwards("", false); e == nil {
		t.Fatal("ambiguous enrollment accepted")
	}
	for _, s := range sent {
		if len(s) != 2 {
			t.Fatal("partially delivered invalid batch")
		}
	}
}

func TestSSHForwardRollbackAndColdStartRetry(t *testing.T) {
	bash, e := exec.LookPath("bash")
	if e != nil {
		t.Skip("bash unavailable")
	}
	dir := t.TempDir()
	systemctl := `#!/bin/sh
if test "$1" = restart; then
    cat rules.json >> "$ACTIVATIONS"
    if grep -q rejected rules.json; then exit 1; fi
fi
`
	if e := os.WriteFile(filepath.Join(dir, "systemctl"), []byte(systemctl), 0700); e != nil {
		t.Fatal(e)
	}
	// macOS hosts running these tests do not ship Linux util-linux.
	if _, e := exec.LookPath("flock"); e != nil {
		if e = os.WriteFile(filepath.Join(dir, "flock"), []byte("#!/bin/sh\nexit 0\n"), 0700); e != nil {
			t.Fatal(e)
		}
	}
	t.Setenv("ACTIVATIONS", filepath.Join(dir, "activations"))
	t.Setenv("PATH", dir+string(os.PathListSeparator)+os.Getenv("PATH"))
	work := filepath.Join(dir, "state")
	script := strings.Replace(installSSHForwards, "dir=/etc/sharx-meshfwd", `dir="$TEST_STATE"`, 1)
	t.Setenv("TEST_STATE", work)
	run := func(b string) error {
		cmd := exec.Command(bash, "-c", script)
		cmd.Stdin = strings.NewReader(b)
		return cmd.Run()
	}
	initial := `{"rules":[]}` + "\n"
	if e := run(initial); e != nil {
		t.Fatal(e)
	}
	if e := run("rejected\n"); e == nil {
		t.Fatal("reported success after failed activation")
	}
	got, e := os.ReadFile(filepath.Join(work, "rules.json"))
	if e != nil || string(got) != initial {
		t.Fatal("lost prior SSH config")
	}
	calls, e := os.ReadFile(os.Getenv("ACTIVATIONS"))
	if e != nil || string(calls) != initial+"rejected\n"+initial {
		t.Fatal("failed activation did not reapply prior map")
	}
	for _, line := range []string{"Restart=on-failure", "RestartSec=5s", "StartLimitBurst=20"} {
		if !strings.Contains(sshForwardUnit, line) {
			t.Fatal("cold boot retry policy missing", line)
		}
	}
}
