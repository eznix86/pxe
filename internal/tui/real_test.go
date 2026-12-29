package tui

import (
	"context"
	"encoding/binary"
	"io"
	"net"
	"net/http"
	"net/netip"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/insomniacslk/dhcp/dhcpv4"
	"github.com/insomniacslk/dhcp/iana"

	"github.com/eznix86/pxe/internal/app"
	"github.com/eznix86/pxe/internal/cache"
	"github.com/eznix86/pxe/internal/fakemirror"
	"github.com/eznix86/pxe/internal/netif"
	"github.com/eznix86/pxe/internal/versions"
)

type addresses interface {
	PXEAddr() netip.AddrPort
	DHCPAddr() netip.AddrPort
	TFTPAddr() netip.AddrPort
	HTTPAddr() netip.AddrPort
}

type recorded struct {
	app.App
	sessions chan app.Session
}

func (r recorded) Serve(ctx context.Context, ref string, o app.ServeOptions) (app.Session, error) {
	s, err := r.App.Serve(ctx, ref, o)
	if err == nil {
		r.sessions <- s
	}
	return s, err
}

type screen struct {
	mu   sync.Mutex
	view string
}

type watchedModel struct {
	Model
	screen *screen
}

func (w watchedModel) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	next, cmd := w.Model.Update(msg)
	w.Model = next.(Model)
	w.screen.mu.Lock()
	defer w.screen.mu.Unlock()
	w.screen.view = strings.Join(strings.Fields(w.View()), " ")
	return w, cmd
}

func (s *screen) wait(t *testing.T, ok func(string) bool) {
	t.Helper()
	for deadline := time.Now().Add(10 * time.Second); ; time.Sleep(10 * time.Millisecond) {
		s.mu.Lock()
		view := s.view
		s.mu.Unlock()
		if ok(view) {
			return
		}
		if time.Now().After(deadline) {
			t.Fatalf("screen: %s", view)
		}
	}
}

func shows(text string) func(string) bool {
	return func(view string) bool { return strings.Contains(view, text) }
}

func exchange(t *testing.T, client *net.UDPConn, to netip.AddrPort, kind dhcpv4.MessageType) *dhcpv4.DHCPv4 {
	t.Helper()
	request, err := dhcpv4.New(
		dhcpv4.WithHwAddr(net.HardwareAddr{0, 0, 0x5e, 0, 0x53, 0x43}),
		dhcpv4.WithMessageType(kind),
		dhcpv4.WithOption(dhcpv4.OptClassIdentifier("PXEClient")),
		dhcpv4.WithOption(dhcpv4.OptClientArch(iana.EFI_BC)),
	)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := client.WriteToUDPAddrPort(request.ToBytes(), to); err != nil {
		t.Fatal(err)
	}
	reply := make([]byte, 2048)
	n, err := client.Read(reply)
	if err != nil {
		t.Fatal(err)
	}
	out, err := dhcpv4.FromBytes(reply[:n])
	if err != nil {
		t.Fatal(err)
	}
	return out
}

func readOverTFTP(t *testing.T, client *net.UDPConn, server netip.AddrPort, name string) {
	t.Helper()
	if _, err := client.WriteToUDPAddrPort([]byte("\x00\x01"+name+"\x00octet\x00"), server); err != nil {
		t.Fatal(err)
	}
	packet := make([]byte, 600)
	for n := 516; n == 516; {
		var from netip.AddrPort
		var err error
		if n, from, err = client.ReadFromUDPAddrPort(packet); err != nil || binary.BigEndian.Uint16(packet) != 3 {
			t.Fatalf("tftp: %v %q", err, packet[:n])
		}
		if _, err := client.WriteToUDPAddrPort([]byte{0, 4, packet[2], packet[3]}, from); err != nil {
			t.Fatal(err)
		}
	}
}

func boot(t *testing.T, client *net.UDPConn, server addresses) {
	t.Helper()
	if err := client.SetDeadline(time.Now().Add(5 * time.Second)); err != nil {
		t.Fatal(err)
	}
	exchange(t, client, server.DHCPAddr(), dhcpv4.MessageTypeDiscover)
	loader := exchange(t, client, server.PXEAddr(), dhcpv4.MessageTypeRequest).BootFileName
	readOverTFTP(t, client, server.TFTPAddr(), loader)
	for _, file := range []string{"linux", "initrd.gz"} {
		res, err := http.Get("http://" + server.HTTPAddr().String() + "/debian-installer/amd64/" + file)
		if err != nil {
			t.Fatal(err)
		}
		n, err := io.Copy(io.Discard, res.Body)
		_ = res.Body.Close()
		if err != nil || n == 0 || res.StatusCode != http.StatusOK {
			t.Fatal(file, n, res.Status, err)
		}
	}
}

func TestTheRealAppServesAMachineStopsServesAgainRefreshesAndQuits(t *testing.T) {
	mirror := fakemirror.New(t)
	client, err := net.ListenUDP("udp4", &net.UDPAddr{IP: net.IPv4(127, 0, 0, 1)})
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = client.Close() }()
	dir := t.TempDir()
	loopback := netip.MustParseAddr("127.0.0.1")
	backend := recorded{sessions: make(chan app.Session, 2),
		Cache:    cache.New(dir),
		Sources:  mirror.Catalog,
		Client:   mirror.Client,
		Known:    versions.Store{Path: filepath.Join(dir, "versions.json")},
		Choose:   func(string) (netif.Interface, error) { return netif.Interface{IP: loopback}, nil },
		ListenIP: loopback,
		OfferTo:  client.LocalAddr().(*net.UDPAddr).AddrPort(),
	}
	seen := &screen{}
	ctx, cancel := context.WithTimeout(t.Context(), time.Minute)
	defer cancel()
	program := tea.NewProgram(watchedModel{New(ctx, backend), seen}, tea.WithContext(ctx), tea.WithInput(nil), tea.WithOutput(io.Discard), tea.WithoutRenderer())
	ended := make(chan error, 1)
	go func() {
		_, err := program.Run()
		ended <- err
	}()
	key := func(k tea.KeyType) { program.Send(tea.KeyMsg{Type: k}) }
	typed := func(text string) {
		for _, r := range text {
			program.Send(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{r}})
		}
	}

	program.Send(tea.WindowSizeMsg{Width: 100, Height: 30})
	seen.wait(t, shows("Debian"))
	typed("/debian:13")
	key(tea.KeyEnter)
	key(tea.KeyEnter)
	seen.wait(t, shows("serving debian:13 on 127.0.0.1"))

	first := <-backend.sessions
	boot(t, client, first.(addresses))
	seen.wait(t, shows("installer sent, look at the machine's"))

	key(tea.KeyEnter)
	seen.wait(t, shows("stopped debian:13"))
	key(tea.KeyEnter)
	seen.wait(t, shows("serving debian:13 on 127.0.0.1"))
	boot(t, client, (<-backend.sessions).(addresses))
	seen.wait(t, shows("installer sent, look at the machine's"))

	seen.wait(t, func(v string) bool { return !strings.Contains(v, "checking for new versions") })
	typed("r")
	seen.wait(t, func(v string) bool { return !strings.Contains(v, "checking for new versions") })
	typed("q")
	select {
	case err := <-ended:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(10 * time.Second):
		t.Fatal("did not quit")
	}
}
