package netif

import (
	"net/netip"
	"strings"
	"testing"
)

func TestBusyPortErrorNamesThePortAndTheLikelyCause(t *testing.T) {
	loopback := netip.MustParseAddr("127.0.0.1")
	first, err := ListenUDP(loopback, 0, "")
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = first.Close() }()
	port := int(first.LocalAddr().(interface{ AddrPort() netip.AddrPort }).AddrPort().Port())
	_, err = ListenUDP(loopback, port, "")
	if err == nil || !strings.Contains(err.Error(), "already in use") || !strings.Contains(err.Error(), "dnsmasq") {
		t.Fatalf("got %v", err)
	}
}
