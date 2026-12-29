package cache

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/eznix86/pxe/internal/source"
)

type entry struct {
	name, body, link string
}

func tarball(t *testing.T, entries ...entry) []byte {
	t.Helper()
	var buf bytes.Buffer
	zw := gzip.NewWriter(&buf)
	tw := tar.NewWriter(zw)
	for _, e := range entries {
		h := &tar.Header{Name: e.name, Mode: 0o644, Size: int64(len(e.body)), Typeflag: tar.TypeReg}
		if e.link != "" {
			h.Typeflag, h.Linkname, h.Size = tar.TypeSymlink, e.link, 0
		}
		if err := tw.WriteHeader(h); err != nil {
			t.Fatal(err)
		}
		if _, err := tw.Write([]byte(e.body)); err != nil {
			t.Fatal(err)
		}
	}
	if err := errors.Join(tw.Close(), zw.Close()); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

func mirror(t *testing.T, archive []byte, sum string) source.Entry {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { _, _ = w.Write(archive) }))
	t.Cleanup(srv.Close)
	return entry13(srv.URL+"/netboot.tar.gz", func(context.Context) (string, error) { return sum, nil })
}

func entry13(url string, sum func(context.Context) (string, error)) source.Entry {
	return source.Entry{Ref: "debian:13", Resolve: func(ctx context.Context, _ *http.Client) (source.Release, error) {
		want, err := sum(ctx)
		return source.Release{Files: []source.File{{URL: url, SHA256: want, Unpack: &source.Unpack{}}}}, err
	}}
}

func sumOf(b []byte) string { return fmt.Sprintf("%x", sha256.Sum256(b)) }

func assertNothingCached(t *testing.T, c Cache) {
	t.Helper()
	listing, err := c.List()
	if err != nil || len(listing.Images) != 0 {
		t.Fatalf("cache lists %v, error %v", listing, err)
	}
	if left := leftovers(t, c); len(left) != 0 {
		t.Fatalf("cache directory holds %v", left)
	}
}

func TestAnImageCachedByTheFirstVersionIsStillCurrent(t *testing.T) {
	c := New(t.TempDir())
	dir := filepath.Join(c.root, "debian-13")
	if err := os.MkdirAll(filepath.Join(dir, filesDir), 0o755); err != nil {
		t.Fatal(err)
	}
	old := `{"ref":"debian:13","size":5,"sha256":"abc","pulledAt":"2026-12-01T00:00:00Z"}`
	if err := os.WriteFile(filepath.Join(dir, metaFile), []byte(old), 0o644); err != nil {
		t.Fatal(err)
	}
	got, err := c.Pull(t.Context(), http.DefaultClient, entry13("http://127.0.0.1:1", func(context.Context) (string, error) { return "abc", nil }), nil)
	if err != nil || got.Warning != "" || got.Size != 5 {
		t.Fatalf("got %+v, error %v", got, err)
	}
}

func TestPulledImageIsListedWithItsFilesAndCanBeRemoved(t *testing.T) {
	archive := tarball(t, entry{name: "./a/kernel", body: "12345"}, entry{name: "./kernel", link: "a//kernel"})
	c := New(t.TempDir())
	if _, err := c.Pull(t.Context(), http.DefaultClient, mirror(t, archive, sumOf(archive)), nil); err != nil {
		t.Fatal(err)
	}
	listing, err := c.List()
	images := listing.Images
	if err != nil || len(images) != 1 || images[0].Ref != "debian:13" || images[0].Size != 5 {
		t.Fatalf("listed %+v, error %v", images, err)
	}
	_, dirs, err := c.Get("debian:13")
	if err != nil {
		t.Fatal(err)
	}
	dir := dirs[0]
	if got, err := os.ReadFile(filepath.Join(dir, "kernel")); err != nil || string(got) != "12345" {
		t.Fatalf("read %q through the symlink, error %v", got, err)
	}
	if err := c.Remove("debian:13"); err != nil {
		t.Fatal(err)
	}
	assertNothingCached(t, c)
}

func TestChecksumMismatchLeavesNoCachedImage(t *testing.T) {
	archive := tarball(t, entry{name: "kernel", body: "x"})
	c := New(t.TempDir())
	if _, err := c.Pull(t.Context(), http.DefaultClient, mirror(t, archive, sumOf([]byte("other"))), nil); err == nil {
		t.Fatal("pull succeeded with a wrong checksum")
	}
	assertNothingCached(t, c)
}

func TestCancelledPullLeavesNoCachedImage(t *testing.T) {
	archive := tarball(t, entry{name: "kernel", body: "x"})
	c := New(t.TempDir())
	ctx, cancel := context.WithCancel(t.Context())
	_, err := c.Pull(ctx, http.DefaultClient, mirror(t, archive, sumOf(archive)), func(int64, int64) { cancel() })
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("got %v", err)
	}
	assertNothingCached(t, c)
}

func TestExtractionRefusesEntriesThatEscapeTheImage(t *testing.T) {
	outside := t.TempDir()
	cases := map[string][]entry{
		"parent path":        {{name: "../evil", body: "x"}},
		"nested parent path": {{name: "a/../../evil", body: "x"}},
		"absolute path":      {{name: "/tmp/evil", body: "x"}},
		"absolute symlink":   {{name: "l", link: outside}},
		"relative symlink":   {{name: "l", link: "../../x"}},
		"chain of symlinks":  {{name: "d/up", link: ".."}, {name: "out", link: "d/up/.."}},
	}
	for name, entries := range cases {
		t.Run(name, func(t *testing.T) {
			archive := tarball(t, entries...)
			c := New(t.TempDir())
			_, err := c.Pull(t.Context(), http.DefaultClient, mirror(t, archive, sumOf(archive)), nil)
			if err == nil {
				t.Fatal("extraction accepted the entry")
			}
			assertNothingCached(t, c)
			if _, err := os.Lstat(filepath.Join(c.root, "evil")); err == nil {
				t.Fatal("a file was written outside the image")
			}
		})
	}
}

func TestAFileIsNotWrittenThroughASymlinkThatLeadsOutside(t *testing.T) {
	parent := t.TempDir()
	archive := filepath.Join(parent, "archive")
	chain := tarball(t, entry{name: "a", link: "."}, entry{name: "b", link: "a/.."}, entry{name: "b/evil", body: "x"})
	if err := os.WriteFile(archive, chain, 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := extract(t.Context(), archive, filepath.Join(parent, "files"), source.Unpack{}); err == nil {
		t.Error("extraction accepted the entry")
	}
	if _, err := os.Lstat(filepath.Join(parent, "evil")); err == nil {
		t.Fatal("a file was written outside the image")
	}
}

func TestACachedImageIsPulledAgainWhenTheSourceChanges(t *testing.T) {
	c := New(t.TempDir())
	for _, body := range []string{"old", "newer"} {
		archive := tarball(t, entry{name: "kernel", body: body})
		got, err := c.Pull(t.Context(), http.DefaultClient, mirror(t, archive, sumOf(archive)), nil)
		if err != nil || got.Warning != "" || got.Size != int64(len(body)) {
			t.Fatalf("pulled %+v, error %v", got, err)
		}
	}
}

func TestTheCachedImageIsUsedWithAWarningWhenTheSourceDoesNotAnswer(t *testing.T) {
	previous := checkTimeout
	checkTimeout = 100 * time.Millisecond
	t.Cleanup(func() { checkTimeout = previous })
	archive := tarball(t, entry{name: "kernel", body: "x"})
	c := New(t.TempDir())
	rel := mirror(t, archive, sumOf(archive))
	if _, err := c.Pull(t.Context(), http.DefaultClient, rel, nil); err != nil {
		t.Fatal(err)
	}
	rel.Resolve = func(ctx context.Context, _ *http.Client) (source.Release, error) {
		<-ctx.Done()
		return source.Release{}, ctx.Err()
	}
	got, err := c.Pull(t.Context(), http.DefaultClient, rel, nil)
	if err != nil || got.Ref != "debian:13" || !strings.Contains(got.Warning, "using the cached copy") {
		t.Fatalf("pulled %+v, error %v", got, err)
	}
}

func TestADamagedImageIsSkippedWithAWarningAndCanStillBeRemoved(t *testing.T) {
	archive := tarball(t, entry{name: "kernel", body: "x"})
	c := New(t.TempDir())
	if _, err := c.Pull(t.Context(), http.DefaultClient, mirror(t, archive, sumOf(archive)), nil); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(c.root, "debian-13", metaFile), []byte("{"), 0o644); err != nil {
		t.Fatal(err)
	}
	listing, err := c.List()
	if err != nil || len(listing.Images) != 0 || len(listing.Warnings) != 1 || !strings.Contains(listing.Warnings[0], "debian:13") {
		t.Fatalf("listed %+v, error %v", listing, err)
	}
	if err := c.Remove("debian:13"); err != nil {
		t.Fatal(err)
	}
	assertNothingCached(t, c)
}

func TestRemoveOnlyAcceptsImageReferences(t *testing.T) {
	parent := t.TempDir()
	c := New(filepath.Join(parent, "cache"))
	keep := filepath.Join(parent, "keep")
	if err := os.MkdirAll(keep, 0o755); err != nil {
		t.Fatal(err)
	}
	for _, ref := range []string{"../keep", "..:1", "debian:../../keep", "debian", "", "/etc:1", "debian:13/.."} {
		if err := c.Remove(ref); err == nil || errors.Is(err, ErrNotCached) {
			t.Errorf("Remove(%q) = %v, want an invalid reference error", ref, err)
		}
	}
	if _, err := os.Stat(keep); err != nil {
		t.Fatal(err)
	}
}
