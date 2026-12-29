package netif

import (
	"net"
	"net/netip"
	"strings"
	"testing"
)

func card(name, ip string) candidate {
	return candidate{Interface{name, netip.MustParseAddr(ip)}, net.FlagUp | net.FlagBroadcast, true}
}

var tunnel = candidate{Interface{"utun4", netip.MustParseAddr("100.64.0.1")}, net.FlagUp | net.FlagPointToPoint, false}

func TestADefaultRouteOnTheLANIsUsed(t *testing.T) {
	got, err := pick([]candidate{card("bridge100", "10.1.0.1"), card("en0", "192.168.1.5")}, netip.MustParseAddr("192.168.1.5"))
	if err != nil || got.Name != "en0" {
		t.Fatal(got, err)
	}
}

func TestATunnelDefaultRouteFallsBackToTheOnlyLANInterface(t *testing.T) {
	got, err := pick([]candidate{tunnel, card("en0", "192.168.1.5"), card("en5", "169.254.3.3")}, tunnel.IP)
	if err != nil || got.Name != "en0" {
		t.Fatal(got, err)
	}
}

func TestSeveralLANInterfacesBehindATunnelAreListedInTheError(t *testing.T) {
	_, err := pick([]candidate{tunnel, card("en0", "192.168.1.5"), card("en7", "10.0.0.2")}, tunnel.IP)
	if err == nil {
		t.Fatal("picked one")
	}
	for _, want := range []string{"en0 (192.168.1.5)", "en7 (10.0.0.2)", "--interface"} {
		if !strings.Contains(err.Error(), want) {
			t.Errorf("%q lacks %q", err, want)
		}
	}
}
