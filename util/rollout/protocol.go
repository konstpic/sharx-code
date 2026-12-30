// Package rollout defines the narrow RPC shared by the panel, worker and local rollback guard.
package rollout

import (
	"regexp"
	"strconv"
	"strings"
)

const (
	Socket         = "/run/sharx-rollout/guard.sock"
	Token          = "/run/sharx-rollout/token"
	Ready          = "ready"
	Pulling        = "pulling"
	Applying       = "applying"
	Awaiting       = "awaiting"
	Confirmed      = "confirmed"
	Reverting      = "reverting"
	Reverted       = "reverted"
	Failed         = "failed"
	RollbackFailed = "rollback_failed"
)

// Health is the last known working set of processes on the worker.
type Health struct {
	Mesh   bool `json:"mesh"`
	Etcd   bool `json:"etcd"`
	Xray   bool `json:"xray"`
	Telemt int  `json:"telemt"`
	AWG    int  `json:"awg"`
	Web    int  `json:"web"`
}

func (h Health) SatisfiedBy(r Result) bool {
	return h.Mesh == r.Mesh && h.Etcd == r.Etcd && (!h.Xray || r.Xray) && r.Telemt >= h.Telemt && r.AWG >= h.AWG && r.Web >= h.Web
}

type Request struct {
	Minimum *Health `json:"minimum,omitempty"`
	Action  string  `json:"action"`
	JobID   string  `json:"jobId"`
	Target  string  `json:"target"`
}

type Result struct {
	Mesh    bool   `json:"mesh"`
	Etcd    bool   `json:"etcd"`
	State   string `json:"state"`
	JobID   string `json:"jobId"`
	Version string `json:"version"`
	Xray    bool   `json:"xray"`
	Telemt  int    `json:"telemt"`
	AWG     int    `json:"awg"`
	Web     int    `json:"web"`
}

var job = regexp.MustCompile(`^[0-9a-f]{12}$`)
var version = regexp.MustCompile(`^(0|[1-9][0-9]{0,4})(\.(0|[1-9][0-9]{0,4})){2}$`)

func (r Request) Valid() bool {
	if r.Action == "confirm" || r.Action == "start" {
		if r.Minimum == nil || r.Minimum.Telemt < 0 || r.Minimum.AWG < 0 || r.Minimum.Web < 0 {
			return false
		}
	} else if r.Minimum != nil {
		return false
	}
	switch r.Action {
	case "check", "start", "status", "confirm":
		return job.MatchString(r.JobID) && Upgrade("2.18.0", r.Target)
	}
	return false
}

// Upgrade accepts only a higher, stable, canonical release tag.
func Upgrade(from, to string) bool {
	if !version.MatchString(from) || !version.MatchString(to) {
		return false
	}
	target := strings.Split(to, ".")
	for i, s := range strings.Split(from, ".") {
		a, _ := strconv.Atoi(s)
		b, _ := strconv.Atoi(target[i])
		if a != b {
			return a < b
		}
	}
	return false
}
