package cache

import (
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"

	"github.com/eznix86/pxe/internal/fakemirror"
	"github.com/eznix86/pxe/internal/source"
)

type family struct {
	ref        string
	file       string
	published  string
	unverified []string
	version    string
}

var families = []family{
	{ref: "debian:13", file: fakemirror.DebianNetboot, published: "./netboot/netboot.tar.gz"},
	{ref: "debian:12", file: "/debian/dists/bookworm/main/installer-amd64/current/images/netboot/netboot.tar.gz", published: "./netboot/netboot.tar.gz"},
	{ref: "ubuntu:24.04", file: fakemirror.UbuntuNetboot, unverified: []string{"ubuntu-24.04.5-netboot-amd64.tar.gz"}, version: "24.04.5"},
	{ref: "ubuntu:26.04", file: "/ubuntu/26.04/ubuntu-26.04.1-netboot-amd64.tar.gz", unverified: []string{"ubuntu-26.04.1-netboot-amd64.tar.gz"}, version: "26.04.1"},
	{ref: "alpine:latest", file: fakemirror.AlpineNetboot, published: "alpine-netboot-3.25.1-x86_64.tar.gz", version: "3.25.1"},
	{ref: "fedora:45", file: "/fedora/45/images/pxeboot/vmlinuz", published: "images/pxeboot/vmlinuz", unverified: []string{"BOOTX64.EFI", "grubx64.efi"}, version: "45"},
	{ref: "rocky:10", file: "/rocky/10/images/pxeboot/initrd.img", published: "images/pxeboot/initrd.img", version: "9.9"},
	{ref: "alma:10", file: "/alma/10/images/pxeboot/vmlinuz", published: "images/pxeboot/vmlinuz", unverified: []string{"BOOTX64.EFI", "grubx64.efi"}, version: "10"},
	{ref: "arch:latest", file: "/arch/2026.12.01/arch/boot/x86_64/vmlinuz-linux", unverified: []string{"vmlinuz-linux", "initramfs-linux.img"}, version: "2026.12.01"},
	{ref: "opensuse:tumbleweed", file: "/opensuse/boot/x86_64/loader/linux", published: "boot/x86_64/loader/linux"},
}

func pullRef(t *testing.T, c Cache, m *fakemirror.Mirror, ref string) (Pulled, error) {
	t.Helper()
	entry, err := m.Catalog.Find(ref)
	if err != nil {
		t.Fatal(err)
	}
	return c.Pull(t.Context(), m.Client, entry, nil)
}

func assertNotListed(t *testing.T, c Cache) {
	t.Helper()
	listing, err := c.List()
	if err != nil || len(listing.Images) != 0 || len(listing.Warnings) != 0 {
		t.Fatalf("cache lists %+v, error %v", listing, err)
	}
	if left := leftovers(t, c); len(left) != 0 {
		t.Fatalf("cache directory holds %v", left)
	}
}

func leftovers(t *testing.T, c Cache) []string {
	t.Helper()
	var left []string
	entries, err := os.ReadDir(c.root)
	if err != nil {
		t.Fatal(err)
	}
	for _, e := range entries {
		inner, _ := os.ReadDir(filepath.Join(c.root, e.Name()))
		if e.Name() != locksDirName && (e.Name() != loaderDirName || len(inner) != 0) {
			left = append(left, e.Name())
		}
	}
	return left
}

func TestEveryImageOfTheCatalogPullsWithTheFilesItsBootPathNames(t *testing.T) {
	m := fakemirror.New(t)
	for _, ref := range fakemirror.Entries() {
		c := New(t.TempDir())
		if _, err := pullRef(t, c, m, ref); err != nil {
			t.Errorf("%s: %v", ref, err)
			continue
		}
		img, dirs, err := c.Get(ref)
		if err != nil {
			t.Fatal(err)
		}
		l := img.Layout
		for _, name := range []string{l.BootFiles[source.ArchBIOS], l.BootFiles[source.ArchUEFI64], l.Kernel, l.Initrd, l.Modloop} {
			found := name == "" || slices.ContainsFunc(dirs, func(dir string) bool {
				_, err := os.Stat(filepath.Join(dir, name))
				return err == nil
			})
			if !found {
				t.Errorf("%s: %s is missing", ref, name)
			}
		}
	}
}

func TestOnlyFilesWithoutAPublishedChecksumAreReportedAsUnverified(t *testing.T) {
	m := fakemirror.New(t)
	for _, f := range families {
		got, err := pullRef(t, New(t.TempDir()), m, f.ref)
		if err != nil || got.Version != f.version || !slices.Equal(got.Unverified, f.unverified) {
			t.Errorf("%s: version %q, unverified %v, error %v", f.ref, got.Version, got.Unverified, err)
		}
	}
}

func TestAWrongOrMissingPublishedChecksumLeavesNothingListed(t *testing.T) {
	for _, f := range families {
		if f.published == "" {
			continue
		}
		for name, spoil := range map[string]func(*fakemirror.Mirror){
			"mismatch": func(m *fakemirror.Mirror) { m.Corrupt(f.file) },
			"missing":  func(m *fakemirror.Mirror) { m.Unpublish(f.published) },
		} {
			m, c := fakemirror.New(t), New(t.TempDir())
			spoil(m)
			if _, err := pullRef(t, c, m, f.ref); err == nil || !strings.Contains(err.Error(), "checksum") {
				t.Errorf("%s %s: error %v", f.ref, name, err)
				continue
			}
			assertNotListed(t, c)
		}
	}
}

func TestAChecksumThatUbuntuStartsToPublishIsEnforced(t *testing.T) {
	m, c := fakemirror.New(t), New(t.TempDir())
	m.PublishUbuntu("ubuntu-24.04.5-netboot-amd64.tar.gz")
	m.Corrupt(fakemirror.UbuntuNetboot)
	if _, err := pullRef(t, c, m, "ubuntu:24.04"); err == nil || !strings.Contains(err.Error(), "checksum mismatch") {
		t.Fatalf("error %v", err)
	}
	assertNotListed(t, c)
}

func TestAnUnverifiedFileIsNeverFetchedThroughPlainHTTP(t *testing.T) {
	plain := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { _, _ = w.Write([]byte("evil")) }))
	t.Cleanup(plain.Close)
	for _, f := range families {
		if f.published != "" && f.unverified == nil {
			continue
		}
		file := f.file
		if f.published != "" {
			file = strings.Replace(file, "images/pxeboot/vmlinuz", "EFI/BOOT/grubx64.efi", 1)
		}
		m, c := fakemirror.New(t), New(t.TempDir())
		m.Redirect(file, plain.URL)
		if _, err := pullRef(t, c, m, f.ref); err == nil || !strings.Contains(err.Error(), "plain HTTP") {
			t.Errorf("%s: error %v", f.ref, err)
			continue
		}
		assertNotListed(t, c)
	}
}

func TestAChecksumListIsNeverReadThroughPlainHTTP(t *testing.T) {
	plain := httptest.NewServer(http.NotFoundHandler())
	t.Cleanup(plain.Close)
	m, c := fakemirror.New(t), New(t.TempDir())
	m.Redirect("/opensuse/CHECKSUMS", plain.URL)
	if _, err := pullRef(t, c, m, "opensuse:tumbleweed"); err == nil || !strings.Contains(err.Error(), "plain HTTP") {
		t.Fatalf("error %v", err)
	}
	assertNotListed(t, c)
}

func TestACachedImageIsKeptUntilItsUpstreamFileChanges(t *testing.T) {
	for _, f := range families {
		m, c := fakemirror.New(t), New(t.TempDir())
		first, err := pullRef(t, c, m, f.ref)
		if err != nil {
			t.Fatal(err)
		}
		again, err := pullRef(t, c, m, f.ref)
		if err != nil || again.Warning != "" || !again.PulledAt.Equal(first.PulledAt) {
			t.Errorf("%s: pulled again without a change (%v %q)", f.ref, err, again.Warning)
		}
		if strings.HasSuffix(f.file, ".gz") {
			m.Replace(f.file, append(m.Content(f.file), make([]byte, 512)...))
		} else {
			m.Replace(f.file, []byte("newer"))
		}
		changed, err := pullRef(t, c, m, f.ref)
		if err != nil || changed.Warning != "" || changed.PulledAt.Equal(first.PulledAt) {
			t.Errorf("%s: kept the old files (%v %q)", f.ref, err, changed.Warning)
		}
	}
}

func TestTheBorrowedLoaderStaysWhileAnImageNeedsItAndIsNeverListed(t *testing.T) {
	m, c := fakemirror.New(t), New(t.TempDir())
	for _, ref := range []string{"alpine:latest", "arch:latest", "debian:13"} {
		if _, err := pullRef(t, c, m, ref); err != nil {
			t.Fatal(err)
		}
	}
	listing, err := c.List()
	if err != nil || len(listing.Images) != 3 {
		t.Fatalf("listed %+v, %v", listing, err)
	}
	for _, ref := range []string{"debian:13", "alpine:latest"} {
		if err := c.Remove(ref); err != nil {
			t.Fatal(err)
		}
		if _, _, err := c.Get("arch:latest"); err != nil {
			t.Fatalf("after removing %s: %v", ref, err)
		}
	}
	if err := c.Remove("arch:latest"); err != nil {
		t.Fatal(err)
	}
	assertNotListed(t, c)
}

func TestImagesThatShareTheBorrowedLoaderCanBePulledAtTheSameTime(t *testing.T) {
	m, c := fakemirror.New(t), New(t.TempDir())
	refs := []string{"alpine:latest", "arch:latest", "fedora:45", "rocky:10"}
	var wg sync.WaitGroup
	for _, ref := range refs {
		entry, err := m.Catalog.Find(ref)
		if err != nil {
			t.Fatal(err)
		}
		wg.Go(func() {
			if _, err := c.Pull(t.Context(), m.Client, entry, nil); err != nil {
				t.Errorf("%s: %v", entry.Ref, err)
			}
		})
	}
	wg.Wait()
	for _, ref := range refs {
		if _, _, err := c.Get(ref); err != nil {
			t.Error(err)
		}
	}
}
