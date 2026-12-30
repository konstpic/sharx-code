package main

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"regexp"
	"strings"
	"time"

	"github.com/konstpic/sharx-code/v2/util/rollout"
)

const repository = "docker.io/konstpic/sharxnode"
const override = stateDir + "/image.json"

var containerID = regexp.MustCompile(`^[0-9a-f]{12,64}$`)
var imageID = regexp.MustCompile(`^sha256:[0-9a-f]{64}$`)
var imageDigest = regexp.MustCompile(`^(docker\.io/)?konstpic/sharxnode@sha256:[0-9a-f]{64}$`)

type docker struct{ compose string }

func runDocker(timeout time.Duration, args ...string) (string, error) {
	ctx, cancel := context.WithTimeout(context.Background(), timeout)
	defer cancel()
	cmd := exec.CommandContext(ctx, "docker", args...)
	boundProcessGroup(cmd)
	cmd.WaitDelay = time.Second
	out, err := cmd.Output()
	if err != nil {
		return "", fmt.Errorf("docker operation failed")
	}
	return strings.TrimSpace(string(out)), nil
}

func digest(ref string) (string, error) {
	raw, err := runDocker(time.Second, "image", "inspect", "--format", "{{json .RepoDigests}}", ref)
	var refs []string
	if err != nil || json.Unmarshal([]byte(raw), &refs) != nil {
		return "", rejected
	}
	for _, d := range refs {
		if imageDigest.MatchString(d) {
			return d, nil
		}
	}
	return "", rejected
}

// Only the running, single-container worker with Watchtower explicitly disabled
// may be replaced. A local build, an unrelated repository or a scaled service fails closed.
func (d docker) current() (string, error) {
	id, err := runDocker(2*time.Second, "compose", "-f", d.compose, "ps", "-q", "node")
	if err != nil || !containerID.MatchString(id) {
		return "", rejected
	}
	line, err := runDocker(time.Second, "inspect", "--format", `{{.Image}} {{.State.Running}} {{index .Config.Labels "com.centurylinklabs.watchtower.enable"}}`, id)
	parts := strings.Fields(line)
	if err != nil || len(parts) != 3 || !imageID.MatchString(parts[0]) || parts[1] != "true" || parts[2] != "false" {
		return "", rejected
	}
	return digest(parts[0])
}

func (d docker) pull(target string) (string, error) {
	if !rollout.Upgrade("2.18.0", target) {
		return "", rejected
	}
	ref := repository + ":" + target
	if _, err := runDocker(3*time.Minute, "pull", "--quiet", ref); err != nil {
		return "", err
	}
	return digest(ref)
}

func (d docker) replace(ref string) error {
	if !imageDigest.MatchString(ref) {
		return rejected
	}
	data := fmt.Sprintf(`{"services":{"node":{"image":%q,"pull_policy":"never"}}}`, ref)
	if err := atomicWrite(override, []byte(data)); err != nil {
		return err
	}
	if _, err := runDocker(90*time.Second, "compose", "-f", d.compose, "-f", override, "up", "-d", "--force-recreate", "--no-deps", "--pull", "never", "--no-build", "node"); err != nil {
		return err
	}
	current, err := d.current()
	if err != nil || current != ref {
		return rejected
	}
	return nil
}

// Keep the lock descriptor alive for the lifetime of the process.
var lockFile *os.File

func (g *guard) lock() error {
	var err error
	lockFile, err = os.OpenFile(g.journal+".lock", os.O_CREATE|os.O_RDWR, 0600)
	if err != nil {
		return err
	}
	return lockExclusive(lockFile)
}
