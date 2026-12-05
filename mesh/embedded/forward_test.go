package embedded

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"os"
	"strings"
	"testing"

	"github.com/konstpic/sharx-code/v2/mesh/agent"
	"github.com/konstpic/sharx-code/v2/mesh/protocol"
)

const oldRule = `{"rules":[{"id":"n2","target":"10.203.0.2","maps":[["udp",55100,443]]}]}`

func forwardFixture(t *testing.T) *Service {
	t.Helper()
	s := &Service{dir: t.TempDir()}
	if err := agent.Atomic(s.path("config.json"), agent.Config{Name: "b1", Overlay: "10.203.0.1", NodesFile: s.path("nodes.json")}); err != nil {
		t.Fatal(err)
	}
	key := base64.StdEncoding.EncodeToString(make([]byte, 32))
	if err := agent.Atomic(s.path("nodes.json"), map[string]protocol.Node{
		"b1": {Overlay: "10.203.0.1", Underlay: "192.0.2.1", Pubkey: key},
		"n2": {Overlay: "10.203.0.2", Underlay: "192.0.2.2", Pubkey: key},
		"n9": {Overlay: "10.203.0.9", Underlay: "192.0.2.9", Pubkey: key},
	}); err != nil {
		t.Fatal(err)
	}
	return s
}
func readForwardTest(t *testing.T, path string) []byte {
	t.Helper()
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return b
}
func TestEmbeddedForwardLegacyIdentityAndExplicitDisable(t *testing.T) {
	s := forwardFixture(t)
	ctx := context.Background()
	path := s.path("forwards.json")
	var applied [][]byte
	apply := func(_ context.Context, file string) error {
		applied = append(applied, readForwardTest(t, file))
		return nil
	}
	if err := agent.Write(path, []byte(oldRule), 0600); err != nil {
		t.Fatal(err)
	}
	if err := s.syncForward(ctx, nil, apply); err != nil {
		t.Fatal(err)
	}
	stored := readForwardTest(t, path)
	if len(applied) != 1 || !bytes.Equal(applied[0], stored) || !bytes.Contains(stored, []byte(`"source":"10.203.0.1"`)) {
		t.Fatal("did not migrate legacy file to own source")
	}
	emptySource := strings.Replace(oldRule, `"id":`, `"source":"","id":`, 1)
	if err := s.syncForward(ctx, []byte(emptySource), apply); err != nil {
		t.Fatal(err)
	}
	for _, invalid := range []string{strings.Replace(string(stored), "10.203.0.1", "10.203.0.9", 1), strings.Replace(string(stored), "10.203.0.2", "10.203.0.9", 1), strings.Replace(emptySource, `"source":""`, `"source":null`, 1), `{"rules":null}`, `{}`, `null`} {
		if err := s.syncForward(ctx, []byte(invalid), apply); err == nil {
			t.Fatal("accepted wrong identity or missing rule set")
		}
	}
	if len(applied) != 2 || !bytes.Equal(readForwardTest(t, path), stored) {
		t.Fatal("invalid request affected live or stored map")
	}
	if err := agent.Atomic(s.path("config.json"), agent.Config{Name: "n9", Overlay: "10.203.0.9", NodesFile: s.path("nodes.json")}); err != nil {
		t.Fatal(err)
	}
	if err := s.syncForward(ctx, nil, apply); !errors.Is(err, errForwardIdentity) {
		t.Fatal("previous enrollment followed a changed identity", err)
	}
	if string(applied[len(applied)-1]) != emptyForwards || !bytes.Equal(readForwardTest(t, path), stored) {
		t.Fatal("stale live mapping or lost previous file")
	}
	current := strings.Replace(string(stored), "10.203.0.1", "10.203.0.9", 1)
	if err := s.syncForward(ctx, []byte(current), apply); err != nil {
		t.Fatal(err)
	}
	if !bytes.Contains(readForwardTest(t, path), []byte(`"source":"10.203.0.9"`)) {
		t.Fatal("new enrollment did not recover")
	}
	for _, damaged := range []bool{false, true} {
		if damaged {
			if err := os.WriteFile(s.path("config.json"), []byte("{"), 0600); err != nil {
				t.Fatal(err)
			}
		} else if err := os.Remove(s.path("config.json")); err != nil {
			t.Fatal(err)
		}
		if err := s.syncForward(ctx, []byte(emptyForwards), apply); err != nil {
			t.Fatal(err)
		}
		if string(applied[len(applied)-1]) != emptyForwards || string(readForwardTest(t, path)) != emptyForwards {
			t.Fatal("explicit cleanup did not clear runtime and disk")
		}
	}
}
func TestEmbeddedForwardKeepsConfirmedSetOnPartialFailure(t *testing.T) {
	s := forwardFixture(t)
	var state []byte
	start := func(_ context.Context, path string) error { state = readForwardTest(t, path); return nil }
	if err := s.syncForward(context.Background(), []byte(oldRule), start); err != nil {
		t.Fatal(err)
	}
	committed := readForwardTest(t, s.path("forwards.json"))
	var calls int
	newRule := strings.Replace(oldRule, "55100", "55101", 1)
	if e := s.syncForward(context.Background(), []byte(newRule), func(ctx context.Context, file string) error {
		calls++
		_ = start(ctx, file)
		if calls == 1 {
			return errors.New("filter table was not applied")
		}
		return nil
	}); e == nil {
		t.Fatal("reported success on partial failure")
	}
	if calls != 2 || !bytes.Equal(committed, state) || !bytes.Equal(committed, readForwardTest(t, s.path("forwards.json"))) {
		t.Fatal("did not restore confirmed rules")
	}
}
func TestConcurrentRestoreAndPushReadLatestMap(t *testing.T) {
	s := forwardFixture(t)
	if e := agent.Write(s.path("forwards.json"), []byte(oldRule), 0600); e != nil {
		t.Fatal(e)
	}
	inApply, resume := make(chan struct{}), make(chan struct{})
	done := make(chan error, 2)
	next := []byte(strings.Replace(oldRule, "55100", "55101", 1))
	go func() {
		done <- s.syncForward(context.Background(), next, func(context.Context, string) error { close(inApply); <-resume; return nil })
	}()
	<-inApply
	var observed []byte
	go func() {
		done <- s.syncForward(context.Background(), nil, func(_ context.Context, path string) error {
			var err error
			observed, err = os.ReadFile(path)
			return err
		})
	}()
	close(resume)
	for range 2 {
		if err := <-done; err != nil {
			t.Fatal(err)
		}
	}
	if !json.Valid(observed) || !bytes.Contains(observed, []byte("55101")) || !bytes.Equal(observed, readForwardTest(t, s.path("forwards.json"))) {
		t.Fatal("startup restored a superseded map")
	}
}
