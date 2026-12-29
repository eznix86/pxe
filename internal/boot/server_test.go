package boot

import (
	"bytes"
	"encoding/binary"
	"fmt"
	"io"
	"math/rand/v2"
	"net"
	"net/http"
	"net/netip"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/insomniacslk/dhcp/dhcpv4"
	"github.com/insomniacslk/dhcp/iana"

	"github.com/eznix86/pxe/internal/event"
	"github.com/eznix86/pxe/internal/preseed"
	"github.com/eznix86/pxe/internal/source"
)

const x64Firmware = iana.Arch(source.ArchUEFI64)

var loopback = netip.MustParseAddr("127.0.0.1")

const grubOriginal = "menuentry 'Install' {\n    linux    /di/linux vga=788 --- quiet\n    initrd   /di/initrd.gz\n}\n"

var testLayout = source.Layout{
	BootFiles:  map[source.Arch]string{source.ArchBIOS: "pxelinux.0", source.ArchUEFI64: "di/bootnetx64.efi"},
	GrubConfig: "di/grub/grub.cfg",
	Loaders:    []string{"bootnetx64.efi", "pxelinux.0"},
	Kernel:     "di/linux",
	Initrd:     "di/initrd.gz",
}

func random(n int) []byte {
	b := make([]byte, n)
	for i := range b {
		b[i] = byte(rand.Uint32())
	}
	return b
}

type fixture struct {
	server *Server
	files  map[string][]byte
	client *net.UDPConn
	outer  string
}

func start(t *testing.T, o preseed.Options, configure ...func(*Config)) *fixture {
	t.Helper()
	outer := t.TempDir()
	dir := filepath.Join(outer, "image")
	files := map[string][]byte{
		"di/bootnetx64.efi": random(3000),
		"pxelinux.0":        random(2048),
		"di/linux":          random(300_000),
		"di/initrd.gz":      random(maxBlock * 700),
		"di/grub/grub.cfg":  []byte(grubOriginal),
		"di/boot/txt.cfg":   []byte("label install\n\tappend vga=788 initrd=di/initrd.gz --- quiet\n"),
	}
	for name, data := range files {
		path := filepath.Join(dir, name)
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, data, 0o644); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.WriteFile(filepath.Join(outer, "secret"), []byte("secret"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink("../secret", filepath.Join(dir, "escape")); err != nil {
		t.Fatal(err)
	}
	client, err := net.ListenUDP("udp4", &net.UDPAddr{IP: loopback.AsSlice()})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = client.Close() })
	prefill, err := preseed.New(o)
	if err != nil {
		t.Fatal(err)
	}
	cfg := Config{
		Dirs: []string{dir}, Layout: testLayout, ServerIP: loopback, ListenIP: loopback,
		OfferTo: client.LocalAddr().(*net.UDPAddr).AddrPort(), Prefill: prefill,
	}
	for _, change := range configure {
		change(&cfg)
	}
	server, err := Start(cfg)
	if err != nil {
		t.Fatal(err)
	}
	return &fixture{server: server, files: files, client: client, outer: outer}
}

func (f *fixture) finish() event.State {
	done := make(chan event.State)
	go func() {
		var state event.State
		for e := range f.server.Events() {
			state = event.Reduce(state, e)
		}
		done <- state
	}()
	time.Sleep(100 * time.Millisecond)
	f.server.Close()
	return <-done
}

var mac = net.HardwareAddr{0x00, 0x00, 0x5e, 0x00, 0x53, 0x09}

func packet(t *testing.T, kind dhcpv4.MessageType, class string, arch iana.Arch) *dhcpv4.DHCPv4 {
	t.Helper()
	p, err := dhcpv4.New(
		dhcpv4.WithHwAddr(mac),
		dhcpv4.WithMessageType(kind),
		dhcpv4.WithOption(dhcpv4.OptClassIdentifier(class)),
		dhcpv4.WithOption(dhcpv4.OptClientArch(arch)),
		dhcpv4.WithOption(dhcpv4.OptGeneric(dhcpv4.OptionClientMachineIdentifier, []byte{0, 1, 2, 3})),
	)
	if err != nil {
		t.Fatal(err)
	}
	return p
}

func (f *fixture) exchange(t *testing.T, to netip.AddrPort, p *dhcpv4.DHCPv4, wait time.Duration) *dhcpv4.DHCPv4 {
	t.Helper()
	if _, err := f.client.WriteToUDPAddrPort(p.ToBytes(), to); err != nil {
		t.Fatal(err)
	}
	_ = f.client.SetReadDeadline(time.Now().Add(wait))
	buf := make([]byte, 2048)
	n, err := f.client.Read(buf)
	if err != nil {
		return nil
	}
	reply, err := dhcpv4.FromBytes(buf[:n])
	if err != nil {
		t.Fatal(err)
	}
	return reply
}

type tftpResult struct {
	data  []byte
	tsize int
	code  uint16
}

type transferPlan struct {
	block, window int
	probe         bool
	silentAtEnd   bool
	drop          int
}

func tftpGet(t *testing.T, server netip.AddrPort, name string, window int, probe bool) tftpResult {
	t.Helper()
	return tftpFetch(t, server, name, transferPlan{block: maxBlock, window: window, probe: probe})
}

type tftpReceiver struct {
	conn             *net.UDPConn
	plan             transferPlan
	out              tftpResult
	received         int
	unacked          int
	dropped, stopped bool
}

func (r *tftpReceiver) ack(block uint16, to netip.AddrPort) {
	_, _ = r.conn.WriteToUDPAddrPort(binary.BigEndian.AppendUint16([]byte{0, opAck}, block), to)
}

func (r *tftpReceiver) options(packet []byte, from netip.AddrPort) {
	fields := strings.Split(string(packet[2:]), "\x00")
	r.out.tsize, _ = strconv.Atoi(fields[slices.Index(fields, "tsize")+1])
	if r.plan.probe {
		_, _ = r.conn.WriteToUDPAddrPort(tftpError(8, "abort"), from)
		r.stopped = true
		return
	}
	r.ack(0, from)
}

func (r *tftpReceiver) block(packet []byte, from netip.AddrPort) {
	number := binary.BigEndian.Uint16(packet[2:])
	if r.plan.drop == r.received+1 && !r.dropped && number == uint16(r.received+1) {
		r.dropped = true
		return
	}
	if number != uint16(r.received+1) {
		if r.plan.window > 1 && r.dropped {
			r.ack(uint16(r.received), from)
			r.unacked = 0
		}
		return
	}
	r.out.data = append(r.out.data, packet[4:]...)
	r.received++
	r.unacked++
	last := len(packet)-4 < r.plan.block
	if (last && !r.plan.silentAtEnd) || (!last && r.unacked == r.plan.window) {
		r.ack(uint16(r.received), from)
		r.unacked = 0
	}
	r.stopped = last
}

func tftpFetch(t *testing.T, server netip.AddrPort, name string, plan transferPlan) tftpResult {
	t.Helper()
	conn, err := net.ListenUDP("udp4", &net.UDPAddr{IP: loopback.AsSlice()})
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = conn.Close() }()
	request := fmt.Sprintf("\x00\x01%s\x00octet\x00blksize\x00%d\x00tsize\x000\x00windowsize\x00%d\x00", name, plan.block, plan.window)
	_, _ = conn.WriteToUDPAddrPort([]byte(request), server)
	r := &tftpReceiver{conn: conn, plan: plan}
	buf := make([]byte, 2048)
	for !r.stopped {
		_ = conn.SetReadDeadline(time.Now().Add(3 * time.Second))
		n, from, err := conn.ReadFromUDPAddrPort(buf)
		if err != nil {
			t.Fatalf("tftp %s after %d blocks: %v", name, r.received, err)
		}
		switch binary.BigEndian.Uint16(buf) {
		case opError:
			r.out.code = binary.BigEndian.Uint16(buf[2:])
			return r.out
		case opOptAck:
			r.options(buf[:n], from)
		case opData:
			r.block(buf[:n], from)
		}
	}
	return r.out
}

func httpGet(t *testing.T, url string, header ...string) (int, []byte) {
	t.Helper()
	req, _ := http.NewRequest(http.MethodGet, url, nil)
	if len(header) == 2 {
		req.Header.Set(header[0], header[1])
	}
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = res.Body.Close() }()
	body, err := io.ReadAll(res.Body)
	if err != nil {
		t.Fatal(err)
	}
	return res.StatusCode, body
}

func negotiateUEFI(t *testing.T, f *fixture) *dhcpv4.DHCPv4 {
	t.Helper()
	s := f.server
	const class = "PXEClient:Arch:00007:UNDI:003016"

	offer := f.exchange(t, s.DHCPAddr(), packet(t, dhcpv4.MessageTypeDiscover, class, x64Firmware), 3*time.Second)
	if offer == nil || offer.MessageType() != dhcpv4.MessageTypeOffer {
		t.Fatalf("offer: %v", offer)
	}
	if !offer.YourIPAddr.IsUnspecified() || !offer.ServerIPAddr.Equal(net.IP{127, 0, 0, 1}) || offer.ClassIdentifier() != "PXEClient" ||
		!offer.ServerIdentifier().Equal(net.IP{127, 0, 0, 1}) || offer.BootFileName != "" ||
		!bytes.Equal(offer.GetOneOption(dhcpv4.OptionClientMachineIdentifier), []byte{0, 1, 2, 3}) {
		t.Fatalf("offer: %s", offer.Summary())
	}

	ack := f.exchange(t, s.PXEAddr(), packet(t, dhcpv4.MessageTypeRequest, class, x64Firmware), 3*time.Second)
	if ack == nil || ack.MessageType() != dhcpv4.MessageTypeAck || ack.BootFileName != "di/bootnetx64.efi" || ack.ServerHostName != "127.0.0.1" {
		t.Fatalf("ack: %v", ack)
	}
	return ack
}

func checkTransfers(t *testing.T, f *fixture) {
	t.Helper()
	s := f.server
	base := "http://" + s.HTTPAddr().String()
	for _, name := range []string{"di/linux", "di/initrd.gz"} {
		if got := tftpGet(t, s.TFTPAddr(), name, 8, false); !bytes.Equal(got.data, f.files[name]) {
			t.Fatalf("%s differs over TFTP", name)
		}
		if status, got := httpGet(t, base+"/"+name); status != 200 || !bytes.Equal(got, f.files[name]) {
			t.Fatalf("%s differs over HTTP", name)
		}
	}
	if status, got := httpGet(t, base+"/di/linux", "Range", "bytes=1000-"); status != 206 || !bytes.Equal(got, f.files["di/linux"][1000:]) {
		t.Fatalf("range request: %d", status)
	}
	if status, _ := httpGet(t, base+"/preseed.cfg/not-a-mac"); status != 404 {
		t.Fatalf("preseed with a bad MAC: %d", status)
	}
	if status, got := httpGet(t, base+"/preseed.cfg/"+mac.String()); status != 200 || !strings.Contains(string(got), "netcfg/hostname string box") {
		t.Fatalf("preseed: %d %s", status, got)
	}
}

func checkStagesDone(t *testing.T, stages map[string]event.Stage) {
	t.Helper()
	for name, stage := range stages {
		if stage.Status != event.Done || stage.Done != stage.Total || stage.Total == 0 {
			t.Errorf("%s: %+v", name, stage)
		}
	}
}

func TestUEFIClientBootsFromDiscoverToInstallerAndTheStateShowsIt(t *testing.T) {
	f := start(t, preseed.Options{Hostname: "box"})
	s := f.server

	ack := negotiateUEFI(t, f)

	if probe := tftpGet(t, s.TFTPAddr(), ack.BootFileName, 1, true); probe.tsize != 3000 {
		t.Fatalf("tsize %d", probe.tsize)
	}
	if got := tftpGet(t, s.TFTPAddr(), "/"+ack.BootFileName, 1, false); !bytes.Equal(got.data, f.files[ack.BootFileName]) {
		t.Fatal("boot loader differs")
	}
	grub := tftpGet(t, s.TFTPAddr(), "/di//grub/grub.cfg", 1, false)
	remote := fmt.Sprintf("(http,%s)", s.HTTPAddr())
	preseedURL := fmt.Sprintf("preseed/url=http://%s/preseed.cfg", s.HTTPAddr())
	for _, want := range []string{"insmod http", "linux " + remote + "/di/linux vga=788 auto=true priority=high " + preseedURL + "/${net_default_mac}", "  linux /di/linux vga=788", "  initrd /di/initrd.gz"} {
		if !strings.Contains(string(grub.data), want) {
			t.Fatalf("grub.cfg lacks %q:\n%s", want, grub.data)
		}
	}

	checkTransfers(t, f)

	state := f.finish()
	if len(state.Machines) != 1 {
		t.Fatalf("machines: %+v", state.Machines)
	}
	m := state.Machines[0]
	if m.MAC != mac.String() || m.IP != loopback || m.Firmware() != "UEFI" || !m.Started {
		t.Fatalf("machine: %+v", m)
	}
	checkStagesDone(t, map[string]event.Stage{"loader": m.Loader, "kernel": m.Kernel, "initrd": m.Initrd})
}

func TestBIOSClientGetsTheBootFileInTheOfferAndKernelArgumentsInTheMenu(t *testing.T) {
	f := start(t, preseed.Options{Locale: "fr_FR.UTF-8"})
	offer := f.exchange(t, f.server.DHCPAddr(), packet(t, dhcpv4.MessageTypeDiscover, "PXEClient:Arch:00000", iana.INTEL_X86PC), 3*time.Second)
	if offer == nil || offer.BootFileName != "pxelinux.0" || !bytes.Equal(offer.GetOneOption(dhcpv4.OptionVendorSpecificInformation)[:3], []byte{6, 1, 8}) {
		t.Fatalf("offer: %v", offer)
	}
	menu := tftpGet(t, f.server.TFTPAddr(), "di/boot/txt.cfg", 1, false)
	if !strings.Contains(string(menu.data), "locale=fr_FR.UTF-8 --- quiet") {
		t.Fatalf("menu: %s", menu.data)
	}
	f.finish()
}

func TestABIOSClientThatSendsNoDHCPRequestIsStillOneMachine(t *testing.T) {
	f := start(t, preseed.Options{})
	f.exchange(t, f.server.DHCPAddr(), packet(t, dhcpv4.MessageTypeDiscover, "PXEClient:Arch:00000", iana.INTEL_X86PC), 3*time.Second)
	tftpGet(t, f.server.TFTPAddr(), "pxelinux.0", 1, false)
	tftpGet(t, f.server.TFTPAddr(), "pxelinux.cfg/01-00-00-5e-00-53-09", 1, false)
	tftpGet(t, f.server.TFTPAddr(), "di/linux", 8, false)
	machines := f.finish().Machines
	if len(machines) != 1 || machines[0].MAC != mac.String() || machines[0].Loader.Status != event.Done || machines[0].Kernel.Status != event.Done {
		t.Fatalf("machines %+v", machines)
	}
}

func TestWithoutPrefillThereIsNoPreseedAndTheMenuIsUntouched(t *testing.T) {
	f := start(t, preseed.Options{})
	if status, _ := httpGet(t, "http://"+f.server.HTTPAddr().String()+"/preseed.cfg"); status != 404 {
		t.Fatalf("preseed status %d", status)
	}
	if menu := tftpGet(t, f.server.TFTPAddr(), "di/boot/txt.cfg", 1, false); !bytes.Equal(menu.data, f.files["di/boot/txt.cfg"]) {
		t.Fatalf("menu: %s", menu.data)
	}
	f.finish()
}

func TestOnlyPXEDiscoversOfASupportedArchitectureAreAnswered(t *testing.T) {
	f := start(t, preseed.Options{})
	const wait = 200 * time.Millisecond
	ignored, asking, unsupported := mac, net.HardwareAddr{2, 0, 0, 0, 0, 2}, net.HardwareAddr{2, 0, 0, 0, 0, 3}
	cases := map[string]*dhcpv4.DHCPv4{
		"ordinary client":  packet(t, dhcpv4.MessageTypeDiscover, "MSFT 5.0", x64Firmware),
		"PXE request":      packet(t, dhcpv4.MessageTypeRequest, "PXEClient:Arch:00007", x64Firmware),
		"unsupported arch": packet(t, dhcpv4.MessageTypeDiscover, "PXEClient:Arch:00011", iana.EFI_ARM64),
	}
	cases["ordinary client"].ClientHWAddr = ignored
	cases["PXE request"].ClientHWAddr = asking
	cases["unsupported arch"].ClientHWAddr = unsupported
	for name, p := range cases {
		if reply := f.exchange(t, f.server.DHCPAddr(), p, wait); reply != nil {
			t.Errorf("%s got a reply: %s", name, reply.Summary())
		}
	}
	var seen []string
	for _, m := range f.finish().Machines {
		seen = append(seen, m.MAC)
	}
	slices.Sort(seen)
	if want := []string{asking.String(), unsupported.String()}; !slices.Equal(seen, want) {
		t.Errorf("machines %v, want %v", seen, want)
	}
}

func TestClosingDuringADownloadStopsCleanly(t *testing.T) {
	f := start(t, preseed.Options{})
	res, err := http.Get("http://" + f.server.HTTPAddr().String() + "/di/initrd.gz")
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = res.Body.Close() }()
	f.finish()
	time.Sleep(50 * time.Millisecond)
}

func TestTFTPAndHTTPRefuseToLeaveTheImage(t *testing.T) {
	f := start(t, preseed.Options{})
	for _, name := range []string{"../secret", "/../secret", "di/../../secret", "escape", `..\secret`} {
		if got := tftpGet(t, f.server.TFTPAddr(), name, 1, false); got.code == 0 || got.data != nil {
			t.Errorf("tftp served %q: %q", name, got.data)
		}
	}
	for _, path := range []string{"/%2e%2e/secret", "/di/%2e%2e/%2e%2e/secret", "/escape"} {
		status, body := httpGet(t, "http://"+f.server.HTTPAddr().String()+path)
		if status == 200 || string(body) == "secret" {
			t.Errorf("http served %q: %d %q", path, status, body)
		}
	}
	f.finish()
}
