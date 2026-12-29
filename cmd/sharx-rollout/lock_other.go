//go:build !linux && !darwin

package main

import (
	"errors"
	"os"
	"os/exec"
)

func lockExclusive(*os.File) error {
	return errors.New("use a Linux Docker host for the rollback guard")
}
func boundProcessGroup(*exec.Cmd) {}
