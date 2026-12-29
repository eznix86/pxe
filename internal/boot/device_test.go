package boot

import (
	"net"
	"net/netip"
	"testing"
)

func TestEveryReplySocketIsBoundToTheChosenInterface(t *testing.T) {
	server, err := Start(Config{Dirs: []string{t.TempDir()}, Layout: testLayout, ServerIP: loopback, ListenIP: loopback, Device: loopbackDevice})
	if err != nil {
		t.Fatal(err)
	}
	defer server.Close()
	transfer, err := server.dialClient(netip.AddrPortFrom(loopback, 9))
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = transfer.Close() }()
	for name, conn := range map[string]*net.UDPConn{"proxy DHCP": server.dhcp, "boot request": server.pxe, "TFTP": server.tftp, "TFTP transfer": transfer} {
		if !boundTo(t, conn, loopbackDevice) {
			t.Errorf("%s is not bound to %s", name, loopbackDevice)
		}
	}
}
