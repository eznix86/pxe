package boot

import (
	"net"
	"testing"

	"golang.org/x/sys/unix"
)

const loopbackDevice = "lo"

func boundTo(t *testing.T, conn *net.UDPConn, name string) bool {
	t.Helper()
	raw, err := conn.SyscallConn()
	if err != nil {
		t.Fatal(err)
	}
	var got string
	var sockErr error
	if err := raw.Control(func(fd uintptr) { got, sockErr = unix.GetsockoptString(int(fd), unix.SOL_SOCKET, unix.SO_BINDTODEVICE) }); err != nil || sockErr != nil {
		t.Fatal(err, sockErr)
	}
	return got == name
}
