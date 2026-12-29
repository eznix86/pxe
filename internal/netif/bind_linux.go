package netif

import (
	"errors"
	"syscall"

	"golang.org/x/sys/unix"
)

const privilegeHint = "run as root, or grant the capabilities with: sudo setcap cap_net_bind_service,cap_net_raw+ep /path/to/pxe"

func bindToDevice(name string) func(string, string, syscall.RawConn) error {
	return func(_, _ string, raw syscall.RawConn) error {
		var sockErr error
		err := raw.Control(func(fd uintptr) {
			sockErr = unix.BindToDevice(int(fd), name)
		})
		return errors.Join(err, sockErr)
	}
}
