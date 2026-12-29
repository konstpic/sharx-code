//go:build linux || darwin

package main

import (
	"golang.org/x/sys/unix"
	"os"
	"os/exec"
	"syscall"
)

func lockExclusive(f *os.File) error { return unix.Flock(int(f.Fd()), unix.LOCK_EX|unix.LOCK_NB) }

// Compose is a child CLI plugin. Killing only the parent on timeout can leave
// an upgrade running in parallel with the recovery command.
func boundProcessGroup(cmd *exec.Cmd) {
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	cmd.Cancel = func() error { return unix.Kill(-cmd.Process.Pid, unix.SIGKILL) }
}
