package boot

import (
	"errors"
	"net"
	"net/netip"
	"testing"
	"time"

	"github.com/insomniacslk/dhcp/dhcpv4"

	"github.com/eznix86/pxe/internal/event"
	"github.com/eznix86/pxe/internal/preseed"
)

func drain(f *fixture) []event.Event {
	done := make(chan []event.Event)
	go func() {
		var all []event.Event
		for e := range f.server.Events() {
			all = append(all, e)
		}
		done <- all
	}()
	time.Sleep(100 * time.Millisecond)
	f.server.Close()
	return <-done
}

func find[E event.Event](events []event.Event) (E, bool) {
	for _, e := range events {
		if found, ok := e.(E); ok {
			return found, true
		}
	}
	var none E
	return none, false
}

func assertOnlyTheClientFailed(t *testing.T, events []event.Event) {
	t.Helper()
	if _, ok := find[event.ClientFailed](events); !ok {
		t.Errorf("no client failure in %v", events)
	}
	if failed, ok := find[event.ServerFailed](events); ok {
		t.Errorf("server failed: %s", failed.Reason)
	}
}

func TestAnOfferThatCannotBeSentDoesNotStopTheServer(t *testing.T) {
	f := start(t, preseed.Options{}, func(c *Config) { c.OfferTo = netip.MustParseAddrPort("203.0.113.1:68") })
	const class = "PXEClient:Arch:00007"
	f.exchange(t, f.server.DHCPAddr(), packet(t, dhcpv4.MessageTypeDiscover, class, x64Firmware), 200*time.Millisecond)
	if f.exchange(t, f.server.PXEAddr(), packet(t, dhcpv4.MessageTypeRequest, class, x64Firmware), 3*time.Second) == nil {
		t.Error("no answer after the failed offer")
	}
	assertOnlyTheClientFailed(t, drain(f))
}

func TestTFTPSendsFromTheServerAddressAndAFailureThereIsNotFatal(t *testing.T) {
	f := start(t, preseed.Options{}, func(c *Config) { c.ServerIP = netip.MustParseAddr("203.0.113.1") })
	f.server.send(netip.AddrPortFrom(loopback, 9), "di/linux", nil)
	assertOnlyTheClientFailed(t, drain(f))
}

func TestTransfersPerClientAddressAreCapped(t *testing.T) {
	f := start(t, preseed.Options{})
	var last *net.UDPConn
	for range maxSessionsPerIP + 1 {
		conn, err := net.ListenUDP("udp4", &net.UDPAddr{IP: loopback.AsSlice()})
		if err != nil {
			t.Fatal(err)
		}
		defer func() { _ = conn.Close() }()
		if _, err := conn.WriteToUDPAddrPort([]byte("\x00\x01di/linux\x00octet\x00tsize\x000\x00"), f.server.TFTPAddr()); err != nil {
			t.Fatal(err)
		}
		last = conn
	}
	_ = last.SetReadDeadline(time.Now().Add(3 * time.Second))
	buf := make([]byte, 600)
	if _, err := last.Read(buf); err != nil || buf[1] != opError {
		t.Errorf("one transfer too many got opcode %d, error %v", buf[1], err)
	}
	assertOnlyTheClientFailed(t, drain(f))
}

func TestTransfersInTotalAreCapped(t *testing.T) {
	var s sessions
	for i := range maxSessions {
		if err := s.acquire(netip.AddrPortFrom(netip.AddrFrom4([4]byte{10, 0, 0, byte(i)}), 1000)); err != nil {
			t.Fatal(err)
		}
	}
	extra := netip.MustParseAddrPort("10.0.1.1:1000")
	if err := s.acquire(extra); !errors.Is(err, errBusy) {
		t.Fatalf("got %v", err)
	}
	s.release(netip.MustParseAddrPort("10.0.0.0:1000"))
	if err := s.acquire(extra); err != nil {
		t.Fatal(err)
	}
}

func TestAFileWhoseLastAcknowledgementIsLostCountsAsSent(t *testing.T) {
	previous := tftpTimeout
	tftpTimeout = 50 * time.Millisecond
	t.Cleanup(func() { tftpTimeout = previous })
	f := start(t, preseed.Options{})
	got := tftpFetch(t, f.server.TFTPAddr(), "di/bootnetx64.efi", transferPlan{block: 1024, window: 1, silentAtEnd: true})
	if len(got.data) != 3000 {
		t.Fatalf("received %d bytes", len(got.data))
	}
	time.Sleep(retries * 2 * tftpTimeout)
	events := drain(f)
	if _, ok := find[event.TransferFinished](events); !ok {
		t.Errorf("not finished: %v", events)
	}
}

func TestThePreseedRequestTellsWhichMachineAsked(t *testing.T) {
	f := start(t, preseed.Options{Hostname: "box"})
	httpGet(t, "http://"+f.server.HTTPAddr().String()+"/preseed.cfg/"+mac.String())
	got, ok := find[event.PreseedFetched](drain(f))
	if !ok || got.MAC != mac.String() || got.IP != loopback {
		t.Fatalf("got %+v, %v", got, ok)
	}
}
