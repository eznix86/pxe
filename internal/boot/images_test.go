package boot

import (
	"bytes"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/insomniacslk/dhcp/dhcpv4"
	"github.com/insomniacslk/dhcp/iana"

	"github.com/eznix86/pxe/internal/cache"
	"github.com/eznix86/pxe/internal/event"
	"github.com/eznix86/pxe/internal/fakemirror"
	"github.com/eznix86/pxe/internal/preseed"
)

type booted struct {
	server *Server
	dirs   []string
	client *fixture
}

func serveImage(t *testing.T, m *fakemirror.Mirror, c cache.Cache, ref string) booted {
	t.Helper()
	entry, err := m.Catalog.Find(ref)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := c.Pull(t.Context(), m.Client, entry, nil); err != nil {
		t.Fatal(err)
	}
	img, dirs, err := c.Get(ref)
	if err != nil {
		t.Fatal(err)
	}
	f := start(t, preseed.Options{}, func(cfg *Config) { cfg.Dirs, cfg.Layout = dirs, *img.Layout })
	return booted{server: f.server, dirs: dirs, client: f}
}

func onDisk(t *testing.T, dirs []string, name string) []byte {
	t.Helper()
	for _, dir := range dirs {
		if raw, err := os.ReadFile(filepath.Join(dir, name)); err == nil {
			return raw
		}
	}
	t.Fatalf("no %s in %v", name, dirs)
	return nil
}

func TestAFakeClientBootsAnArchiveImageAFileListImageAndABorrowedLoader(t *testing.T) {
	m := fakemirror.New(t)
	for ref, wantLoader := range map[string]string{
		"ubuntu:26.04":  "bootx64.efi",
		"fedora:45":     "EFI/BOOT/BOOTX64.EFI",
		"alpine:latest": "debian-installer/amd64/bootnetx64.efi",
	} {
		t.Run(ref, func(t *testing.T) {
			b := serveImage(t, m, cache.New(t.TempDir()), ref)
			bootLoader(t, b, wantLoader)
			fetchMenuFiles(t, b)
			checkImageStages(t, b)
		})
	}
}

func bootLoader(t *testing.T, b booted, wantLoader string) {
	t.Helper()
	s := b.server
	const class = "PXEClient:Arch:00007:UNDI:003016"
	if offer := b.client.exchange(t, s.DHCPAddr(), packet(t, dhcpv4.MessageTypeDiscover, class, x64Firmware), 3*time.Second); offer == nil {
		t.Fatal("no offer")
	}
	ack := b.client.exchange(t, s.PXEAddr(), packet(t, dhcpv4.MessageTypeRequest, class, x64Firmware), 3*time.Second)
	if ack == nil || ack.BootFileName != wantLoader {
		t.Fatalf("ack: %v", ack)
	}
	if got := tftpGet(t, s.TFTPAddr(), ack.BootFileName, 8, false); !bytes.Equal(got.data, onDisk(t, b.dirs, wantLoader)) {
		t.Fatal("boot loader differs")
	}
}

func fetchMenuFiles(t *testing.T, b booted) {
	t.Helper()
	s, l := b.server, b.server.cfg.Layout
	grub := tftpGet(t, s.TFTPAddr(), l.GrubConfig, 1, false)
	remote := regexp.MustCompile(`(?m)^\s*(?:if )?(?:linux|initrd) \(http,[^)]+\)(/[^ ;]+)`).FindAllStringSubmatch(string(grub.data), -1)
	if len(remote) != 2 {
		t.Fatalf("menu:\n%s", grub.data)
	}
	wanted := []string{remote[0][1][1:], remote[1][1][1:]}
	if l.Modloop != "" {
		if !strings.Contains(string(grub.data), fmt.Sprintf("modloop=http://%s/mac-${net_default_mac}/%s", s.HTTPAddr(), l.Modloop)) {
			t.Fatalf("menu lacks the modloop address:\n%s", grub.data)
		}
		wanted = append(wanted, "mac-"+mac.String()+"/"+l.Modloop)
	}
	for _, name := range wanted {
		file := strings.TrimPrefix(name, "mac-"+mac.String()+"/")
		if status, got := httpGet(t, "http://"+s.HTTPAddr().String()+"/"+name); status != 200 || !bytes.Equal(got, onDisk(t, b.dirs, file)) {
			t.Fatalf("%s over HTTP: %d", name, status)
		}
	}
}

func checkImageStages(t *testing.T, b booted) {
	t.Helper()
	l := b.server.cfg.Layout
	state := b.client.finish()
	if len(state.Machines) != 1 {
		t.Fatalf("machines: %+v", state.Machines)
	}
	got := state.Machines[0]
	stages := map[string]event.Stage{"loader": got.Loader, "kernel": got.Kernel, "initrd": got.Initrd}
	if l.Modloop != "" {
		stages["modloop"] = got.Modloop
	}
	for name, stage := range stages {
		if stage.Status != event.Done {
			t.Errorf("%s: %+v", name, stage)
		}
	}
	if got.Started {
		t.Error("installer counted as started without evidence")
	}
}

var (
	answers       = regexp.MustCompile(`(?i)preseed|(^|\s)(file|url|ks)=|inst\.ks|kickstart|autoinstall|autoyast|autoupgrade|partman|clearpart|ignoredisk|answerfile|apkovl|(^|\s)script=`)
	menuCommands  = regexp.MustCompile(`(?m)^\s*(?:if )?(?:linux|initrd|kernel|append|LINUX|INITRD|APPEND|KERNEL)\s+(.*?)(?:; then.*)?$`)
	serverAddress = regexp.MustCompile(`\(http,[^)]+\)|http://127\.0\.0\.1:\d+`)
)

func commands(menu []byte) []string {
	var out []string
	for _, m := range menuCommands.FindAllSubmatch(menu, -1) {
		out = append(out, strings.Join(strings.Fields(serverAddress.ReplaceAllString(string(m[1]), "")), " "))
	}
	slices.Sort(out)
	return slices.Compact(out)
}

func TestNoMenuGetsAnAnswerFromUsAndOurOwnMenusHaveNone(t *testing.T) {
	m := fakemirror.New(t)
	debian, err := os.ReadFile("testdata/debian13-grub.cfg")
	if err != nil {
		t.Fatal(err)
	}
	for _, ref := range fakemirror.Entries() {
		b := pulledWithMenu(t, m, ref, debian)
		for _, name := range []string{b.server.cfg.Layout.GrubConfig, "pxelinux.cfg/default"} {
			checkMenu(t, ref, name, b)
		}
		b.client.finish()
	}
}

func pulledWithMenu(t *testing.T, m *fakemirror.Mirror, ref string, debian []byte) booted {
	t.Helper()
	c := cache.New(t.TempDir())
	entry, err := m.Catalog.Find(ref)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := c.Pull(t.Context(), m.Client, entry, nil); err != nil {
		t.Fatal(err)
	}
	if entry.Prefill {
		_, dirs, err := c.Get(ref)
		if err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dirs[0], entry.Layout.GrubConfig), debian, 0o644); err != nil {
			t.Fatal(err)
		}
	}
	return serveImage(t, m, c, ref)
}

func checkMenu(t *testing.T, ref, name string, b booted) {
	t.Helper()
	l := b.server.cfg.Layout
	status, menu := httpGet(t, "http://"+b.server.HTTPAddr().String()+"/"+name)
	got := commands(menu)
	if status != 200 || len(got) == 0 {
		t.Errorf("%s: %s boots nothing: %d", ref, name, status)
		return
	}
	if l.Menu != nil {
		if found := answers.FindString(strings.Join(got, "\n")); found != "" {
			t.Errorf("%s: our %s has %q", ref, name, found)
		}
		return
	}
	original := commands(onDisk(t, b.dirs, name))
	if name == l.GrubConfig {
		original = slices.Compact(slices.Sorted(slices.Values(unrooted(original))))
		got = slices.Compact(slices.Sorted(slices.Values(unrooted(got))))
	}
	if !slices.Equal(got, original) {
		t.Errorf("%s: %s changed the kernel arguments:\n%q\n%q", ref, name, got, original)
	}
}

func unrooted(commands []string) []string {
	var out []string
	for _, c := range commands {
		out = append(out, strings.TrimPrefix(c, "/"))
	}
	return out
}

func TestEveryMenuOfABIOSClientNamesFilesThatExist(t *testing.T) {
	m := fakemirror.New(t)
	for _, ref := range []string{"alpine:latest", "fedora:45", "opensuse:tumbleweed", "arch:latest"} {
		b := serveImage(t, m, cache.New(t.TempDir()), ref)
		offer := b.client.exchange(t, b.server.DHCPAddr(), packet(t, dhcpv4.MessageTypeDiscover, "PXEClient:Arch:00000", iana.INTEL_X86PC), 3*time.Second)
		if offer == nil || offer.BootFileName != "pxelinux.0" {
			t.Fatalf("%s offer: %v", ref, offer)
		}
		menu := tftpGet(t, b.server.TFTPAddr(), "pxelinux.cfg/default", 1, false)
		files := regexp.MustCompile(`(?m)^\s*(?:LINUX|INITRD) (\S+)$`).FindAllStringSubmatch(string(menu.data), -1)
		if len(files) != 2 {
			t.Fatalf("%s menu:\n%s", ref, menu.data)
		}
		for _, name := range []string{"pxelinux.0", "ldlinux.c32", files[0][1], files[1][1]} {
			if got := tftpGet(t, b.server.TFTPAddr(), name, 8, false); !bytes.Equal(got.data, onDisk(t, b.dirs, name)) {
				t.Errorf("%s: %s differs or is missing", ref, name)
			}
		}
		b.client.finish()
	}
}
