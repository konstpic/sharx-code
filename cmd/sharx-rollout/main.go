// Command sharx-rollout runs on a Docker Compose worker host, independently of the
// worker it supervises. It has no network listener and accepts no remote command,
// service, Compose path, registry, image or rollback reference.
package main

import (
	"crypto/rand"
	"crypto/subtle"
	"encoding/hex"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"log"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"sync"
	"time"

	"github.com/konstpic/sharx-code/v2/util/rollout"
)

const stateDir = "/var/lib/sharx-rollout"

type engine interface {
	current() (string, error)
	pull(string) (string, error)
	replace(string) error
}

type transaction struct {
	Minimum  rollout.Health
	JobID    string
	Target   string
	Previous string
	State    string
}

type guard struct {
	mu      sync.Mutex
	engine  engine
	journal string
	tx      transaction
	token   string
	window  time.Duration
}

func atomicWrite(path string, data []byte) error {
	dir := filepath.Dir(path)
	f, err := os.CreateTemp(dir, ".rollout-*")
	if err != nil {
		return err
	}
	defer os.Remove(f.Name())
	_, err = f.Write(data)
	if err == nil {
		err = f.Sync()
	}
	if e := f.Close(); err == nil {
		err = e
	}
	if err != nil {
		return err
	}
	if err = os.Rename(f.Name(), path); err != nil {
		return err
	}
	d, err := os.Open(dir)
	if err != nil {
		return err
	}
	defer d.Close()
	return d.Sync()
}

// save must succeed before launching any destructive operation or confirming it.
func (g *guard) save(tx transaction) error {
	data, err := json.Marshal(tx)
	if err != nil {
		return err
	}
	if err = atomicWrite(g.journal, data); err != nil {
		return err
	}
	g.tx = tx
	log.Printf("rollout %s: %s", tx.JobID, tx.State)
	return nil
}

func (g *guard) recover() error {
	data, err := os.ReadFile(g.journal)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	if err = json.Unmarshal(data, &g.tx); err != nil {
		return err
	}
	switch g.tx.State {
	case rollout.Pulling:
		tx := g.tx
		tx.State = rollout.Failed
		return g.save(tx)
	case rollout.Applying, rollout.Awaiting, rollout.Reverting:
		g.revert(g.tx.JobID)
	case rollout.Confirmed, rollout.Failed, rollout.Reverted, rollout.RollbackFailed:
	default:
		return fmt.Errorf("unknown journal state")
	}
	return nil
}

var rejected = errors.New("guard declined request")

func (g *guard) process(r rollout.Request) (string, error) {
	if !r.Valid() {
		return "", rejected
	}
	g.mu.Lock()
	defer g.mu.Unlock()
	tx := g.tx
	if r.JobID == tx.JobID {
		if r.Target != tx.Target || r.Action == "check" {
			return "", rejected
		}
		if r.Action == "confirm" && tx.State == rollout.Awaiting {
			if *r.Minimum != tx.Minimum {
				return "", rejected
			}
			tx.State = rollout.Confirmed
			if err := g.save(tx); err != nil {
				return "", err
			}
		}
		return tx.State, nil
	}
	if r.Action != "check" && r.Action != "start" {
		return "", rejected
	}
	switch tx.State {
	case "", rollout.Confirmed, rollout.Failed, rollout.Reverted:
	default:
		return "", rejected
	}
	previous, err := g.engine.current()
	if err != nil {
		return "", err
	}
	if r.Action == "check" {
		return rollout.Ready, nil
	}
	tx = transaction{Minimum: *r.Minimum, JobID: r.JobID, Target: r.Target, Previous: previous, State: rollout.Pulling}
	if err = g.save(tx); err != nil {
		return "", err
	}
	go g.apply(tx)
	return tx.State, nil
}

func (g *guard) apply(tx transaction) {
	next, err := g.engine.pull(tx.Target)
	// A manual change during the pull invalidates the rollback snapshot.
	current, checkErr := g.engine.current()
	g.mu.Lock()
	if err != nil || checkErr != nil || current != tx.Previous || current == next {
		tx.State = rollout.Failed
		if g.save(tx) != nil {
			log.Print("cannot save pull failure, restart guard")
		}
		g.mu.Unlock()
		return
	}
	tx.State = rollout.Applying
	err = g.save(tx)
	g.mu.Unlock()
	if err != nil {
		log.Print("cannot save rollback journal, restart guard")
		return
	}
	if err = g.engine.replace(next); err != nil {
		g.revert(tx.JobID)
		return
	}
	g.mu.Lock()
	tx.State = rollout.Awaiting
	err = g.save(tx)
	g.mu.Unlock()
	if err != nil {
		g.revert(tx.JobID)
		return
	}
	// The panel may disappear along with the new container. Only an authenticated
	// confirmation for this exact transaction can prevent the local rollback.
	time.AfterFunc(g.window, func() { g.revert(tx.JobID) })
}

func (g *guard) revert(jobID string) {
	g.mu.Lock()
	tx := g.tx
	if tx.JobID != jobID || (tx.State != rollout.Applying && tx.State != rollout.Awaiting && tx.State != rollout.Reverting) {
		g.mu.Unlock()
		return
	}
	tx.State = rollout.Reverting
	// Even if the disk is full, the previous durable state also calls for rollback.
	if g.save(tx) != nil {
		g.tx = tx
	}
	g.mu.Unlock()
	err := g.engine.replace(tx.Previous)
	g.mu.Lock()
	defer g.mu.Unlock()
	tx.State = rollout.Reverted
	if err != nil {
		tx.State = rollout.RollbackFailed
	}
	if g.save(tx) != nil {
		log.Print("cannot persist rollback result, restart guard")
	}
}

func (g *guard) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if r.Method != "POST" || r.URL.Path != "/rollout" ||
		subtle.ConstantTimeCompare([]byte(r.Header.Get("Authorization")), []byte("Bearer "+g.token)) != 1 {
		w.WriteHeader(http.StatusForbidden)
		return
	}
	var req rollout.Request
	decoder := json.NewDecoder(http.MaxBytesReader(w, r.Body, 2048))
	decoder.DisallowUnknownFields()
	if decoder.Decode(&req) != nil || decoder.Decode(new(any)) != io.EOF || !req.Valid() {
		w.WriteHeader(http.StatusBadRequest)
		return
	}
	state, err := g.process(req)
	if err != nil {
		w.WriteHeader(http.StatusConflict)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(rollout.Result{JobID: req.JobID, State: state})
}

func main() {
	file := flag.String("compose", "", "absolute path of the trusted Compose file for service node")
	flag.Parse()
	if !filepath.IsAbs(*file) {
		log.Fatal("-compose must be absolute")
	}
	for _, dir := range []string{stateDir, filepath.Dir(rollout.Socket)} {
		if err := os.MkdirAll(dir, 0700); err != nil {
			log.Fatal(err)
		}
		if err := os.Chmod(dir, 0700); err != nil {
			log.Fatal(err)
		}
	}
	token := make([]byte, 32)
	if _, err := rand.Read(token); err != nil {
		log.Fatal(err)
	}
	g := guard{engine: docker{compose: *file}, journal: stateDir + "/state.json", token: hex.EncodeToString(token), window: 2 * time.Minute}
	if err := g.lock(); err != nil {
		log.Fatal(err)
	}
	if err := g.recover(); err != nil {
		log.Fatal(err)
	}
	if err := atomicWrite(rollout.Token, []byte(g.token)); err != nil {
		log.Fatal(err)
	}
	_ = os.Remove(rollout.Socket)
	listener, err := net.Listen("unix", rollout.Socket)
	if err != nil {
		log.Fatal(err)
	}
	if err := os.Chmod(rollout.Socket, 0600); err != nil {
		log.Fatal(err)
	}
	server := http.Server{Handler: &g, ReadTimeout: 4 * time.Second, WriteTimeout: 12 * time.Second, IdleTimeout: 5 * time.Second, MaxHeaderBytes: 4096}
	log.Fatal(server.Serve(listener))
}
