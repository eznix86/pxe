package netif

import (
	"errors"
	"net"
	"syscall"

	"golang.org/x/sys/unix"
)

const privilegeHint = "on macOS run without a firewall or sandbox that blocks listening"

func bindToDevice(name string) func(string, string, syscall.RawConn) error {
	return func(_, _ string, raw syscall.RawConn) error {
		iface, err := net.InterfaceByName(name)
		if err != nil {
			return err
		}
		var sockErr error
		err = raw.Control(func(fd uintptr) {
			sockErr = unix.SetsockoptInt(int(fd), unix.IPPROTO_IP, unix.IP_BOUND_IF, iface.Index)
		})
		return errors.Join(err, sockErr)
	}
}
