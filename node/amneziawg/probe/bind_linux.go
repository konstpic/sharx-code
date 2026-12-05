//go:build linux

package probe

import (
	"golang.org/x/sys/unix"
	"syscall"
)

func bindDevice(iface string) func(string, string, syscall.RawConn) error {
	return func(_, _ string, rc syscall.RawConn) error {
		var e error
		if err := rc.Control(func(fd uintptr) { e = unix.SetsockoptString(int(fd), unix.SOL_SOCKET, unix.SO_BINDTODEVICE, iface) }); err != nil {
			return err
		}
		return e
	}
}
