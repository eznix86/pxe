package cache

import (
	"bufio"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/eznix86/pxe/internal/fakemirror"
	"github.com/eznix86/pxe/internal/source"
)

func mustPull(t *testing.T, c Cache, m *fakemirror.Mirror, ref string) Pulled {
	t.Helper()
	got, err := pullRef(t, c, m, ref)
	if err != nil {
		t.Fatal(err)
	}
	return got
}

func changeLoaderUpstream(m *fakemirror.Mirror) {
	m.Replace(fakemirror.DebianNetboot, append(m.Content(fakemirror.DebianNetboot), make([]byte, 512)...))
}

func loaders(t *testing.T, c Cache) int {
	t.Helper()
	entries, err := os.ReadDir(filepath.Join(c.root, loaderDirName))
	if err != nil {
		t.Fatal(err)
	}
	return len(entries)
}

func TestARefreshedBorrowedLoaderLeavesTheOneAServerUses(t *testing.T) {
	m, c := fakemirror.New(t), New(t.TempDir())
	mustPull(t, c, m, "alpine:latest")
	img, dirs, release, err := c.Use("alpine:latest")
	if err != nil {
		t.Fatal(err)
	}
	served := filepath.Join(dirs[1], img.Layout.BootFiles[source.ArchUEFI64])
	before, err := os.Stat(served)
	if err != nil {
		t.Fatal(err)
	}
	changeLoaderUpstream(m)
	if newer := mustPull(t, c, m, "arch:latest"); newer.Loader == img.Loader {
		t.Fatal("the loader did not change")
	}
	mustPull(t, c, m, "alpine:latest")
	if after, err := os.Stat(served); err != nil || !os.SameFile(before, after) {
		t.Fatalf("the served loader was replaced: %v", err)
	}
	release()
	if got := mustPull(t, c, m, "alpine:latest"); got.Loader == img.Loader || loaders(t, c) != 1 {
		t.Fatalf("loader %s, %d kept", got.Loader, loaders(t, c))
	}
}

func TestAnImageOrALoaderWithMissingFilesIsDamagedAndFetchedAgain(t *testing.T) {
	m, c := fakemirror.New(t), New(t.TempDir())
	first := mustPull(t, c, m, "alpine:latest")
	for name, victim := range map[string]string{
		"image":  filepath.Join(c.root, "alpine-latest", filesDir, "boot/vmlinuz-lts"),
		"loader": filepath.Join(c.loaderDir(first.Loader), filesDir, "ldlinux.c32"),
	} {
		if err := os.Remove(victim); err != nil {
			t.Fatal(err)
		}
		listing, err := c.List()
		if err != nil || len(listing.Images) != 0 || len(listing.Warnings) != 1 {
			t.Errorf("%s: listed %+v, %v", name, listing, err)
		}
		if _, _, err := c.Get("alpine:latest"); err == nil {
			t.Errorf("%s: the damaged image can be served", name)
		}
		mustPull(t, c, m, "alpine:latest")
		if _, err := os.Stat(victim); err != nil {
			t.Errorf("%s was not fetched again: %v", name, err)
		}
	}
}

func TestAPullThatLacksAFileOfTheBootPathListsNothing(t *testing.T) {
	for ref, lacking := range map[string][2]string{
		"debian:13":    {fakemirror.DebianNetboot, "./debian-installer/amd64/initrd.gz"},
		"ubuntu:24.04": {fakemirror.UbuntuNetboot, "./amd64/grub/grub.cfg"},
	} {
		m, c := fakemirror.New(t), New(t.TempDir())
		m.Remove(lacking[0], lacking[1])
		if _, err := pullRef(t, c, m, ref); err == nil || !strings.Contains(err.Error(), "after the download") {
			t.Errorf("%s: error %v", ref, err)
			continue
		}
		assertNotListed(t, c)
	}
}

func TestAnImageCannotBeDeletedWhileItIsPulled(t *testing.T) {
	m, c := fakemirror.New(t), New(t.TempDir())
	mustPull(t, c, m, "debian:13")
	changeLoaderUpstream(m)
	entry, err := m.Catalog.Find("debian:13")
	if err != nil {
		t.Fatal(err)
	}
	var removal error
	if _, err := c.Pull(t.Context(), m.Client, entry, func(int64, int64) { removal = c.Remove("debian:13") }); err != nil {
		t.Fatal(err)
	}
	if removal == nil || !strings.Contains(removal.Error(), "in use") {
		t.Fatalf("remove during a pull: %v", removal)
	}
}

const holdEnv = "PXE_TEST_HOLD"

func TestHelperProcessThatServes(t *testing.T) {
	root := os.Getenv(holdEnv)
	if root == "" {
		return
	}
	_, _, release, err := New(root).Use("alpine:latest")
	if err != nil {
		t.Fatal(err)
	}
	defer release()
	_, _ = os.Stdout.WriteString("serving\n")
	_, _ = bufio.NewReader(os.Stdin).ReadString('\n')
}

func TestAnImageServedByAnotherProcessIsNeitherReplacedNorDeletedUntilItDies(t *testing.T) {
	m, c := fakemirror.New(t), New(t.TempDir())
	first := mustPull(t, c, m, "alpine:latest")
	other := exec.Command(os.Args[0], "-test.run=^TestHelperProcessThatServes$")
	other.Env = append(os.Environ(), holdEnv+"="+c.root)
	if _, err := other.StdinPipe(); err != nil {
		t.Fatal(err)
	}
	out, err := other.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	if err := other.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = other.Process.Kill(); _ = other.Wait() })
	if line, err := bufio.NewReader(out).ReadString('\n'); line != "serving\n" {
		t.Fatalf("helper said %q, %v", line, err)
	}

	if got := mustPull(t, c, m, "alpine:latest"); !got.PulledAt.Equal(first.PulledAt) {
		t.Fatal("an unchanged image was pulled again")
	}
	m.Replace(fakemirror.AlpineNetboot, append(m.Content(fakemirror.AlpineNetboot), make([]byte, 512)...))
	if _, err := pullRef(t, c, m, "alpine:latest"); err == nil || !strings.Contains(err.Error(), "in use") {
		t.Fatalf("pull while served: %v", err)
	}
	if err := c.Remove("alpine:latest"); err == nil || !strings.Contains(err.Error(), "in use") {
		t.Fatalf("remove while served: %v", err)
	}

	if err := other.Process.Kill(); err != nil {
		t.Fatal(err)
	}
	_ = other.Wait()
	if err := c.Remove("alpine:latest"); err != nil {
		t.Fatalf("remove after the other process died: %v", err)
	}
	assertNotListed(t, c)
}
