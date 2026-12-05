//go:build !linux

package probe

import (
	"errors"
	"syscall"
)

func bindDevice(string) func(string, string, syscall.RawConn) error {
	return func(string, string, syscall.RawConn) error { return errors.New("AWG interface probes require Linux") }
}
