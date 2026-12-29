package boot

import (
	"net"
	"testing"

	"golang.org/x/sys/unix"
)

const loopbackDevice = "lo0"

func boundTo(t *testing.T, conn *net.UDPConn, name string) bool {
	t.Helper()
	raw, err := conn.SyscallConn()
	if err != nil {
		t.Fatal(err)
	}
	iface, err := net.InterfaceByName(name)
	if err != nil {
		t.Fatal(err)
	}
	var got int
	var sockErr error
	if err := raw.Control(func(fd uintptr) { got, sockErr = unix.GetsockoptInt(int(fd), unix.IPPROTO_IP, unix.IP_BOUND_IF) }); err != nil || sockErr != nil {
		t.Fatal(err, sockErr)
	}
	return got == iface.Index
}
