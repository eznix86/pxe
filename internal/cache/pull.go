package cache

import (
	"cmp"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net/http"
	"os"
	"path"
	"path/filepath"
	"slices"
	"time"

	"github.com/eznix86/pxe/internal/source"
)

type Progress func(done, total int64)

var checkTimeout = 10 * time.Second

type Pulled struct {
	Image
	Warning    string
	Unverified []string
}

type plan struct {
	ref, dir string
	release  source.Release
	cached   *Image
	warning  string
}

func (p plan) stale() bool { return p.cached == nil }

func (c Cache) Pull(ctx context.Context, client *http.Client, entry source.Entry, progress Progress) (Pulled, error) {
	final, err := c.dir(entry.Ref)
	if err != nil {
		return Pulled{}, err
	}
	defer c.prune()
	cached, readErr := readMeta(final)
	have := readErr == nil && cached.Ref == entry.Ref

	var loader borrowed
	if entry.Loader != nil {
		loader, err = c.borrow(ctx, client, *entry.Loader, cached.Loader, progress)
		if err != nil {
			return Pulled{}, fmt.Errorf("boot loader borrowed from Debian: %w", err)
		}
		defer loader.lock.close()
	}

	layout := entry.Layout
	if cached.Layout != nil {
		layout = *cached.Layout
	}
	dirs := []string{filepath.Join(final, filesDir)}
	if loader.sha != "" {
		dirs = append(dirs, filepath.Join(c.loaderDir(loader.sha), filesDir))
	}
	have = have && complete(cached, dirs[0]) && missing(layout, dirs) == ""

	p := plan{ref: entry.Ref, dir: final}
	if have {
		p.cached = &cached
	}
	p, err = c.plan(ctx, client, p, entry)
	if err != nil {
		return Pulled{}, err
	}
	switch {
	case p.stale():
		l, err := c.lockImage(entry.Ref, final)
		if err != nil {
			return Pulled{}, err
		}
		defer l.close()
		img, err := c.fetch(ctx, client, p, loader.sha, newCounter(ctx, client, p, progress))
		if err != nil {
			return Pulled{}, err
		}
		p.cached = &img
	case p.cached.Loader != loader.sha:
		if err := c.relink(p.cached, final, loader.sha); err != nil {
			return Pulled{}, err
		}
	}

	out := Pulled{Image: *p.cached, Warning: cmp.Or(p.warning, loader.warning)}
	for _, f := range p.cached.Files {
		if !f.Published {
			out.Unverified = append(out.Unverified, path.Base(f.URL))
		}
	}
	return out, nil
}

func (c Cache) relink(img *Image, dir, sha string) error {
	l, err := c.lock(filepath.Base(dir), exclusive)
	if errors.Is(err, errBusy) {
		return nil
	}
	if err != nil {
		return err
	}
	defer l.close()
	img.Loader = sha
	return writeMeta(dir, *img)
}

type borrowed struct {
	sha, warning string
	lock         *lock
}

func (c Cache) borrow(ctx context.Context, client *http.Client, entry source.Entry, previous string, progress Progress) (borrowed, error) {
	check, cancel := context.WithTimeout(ctx, checkTimeout)
	defer cancel()
	if _, ok := c.anyLoader(previous); !ok {
		check = ctx
	}
	release, err := entry.Resolve(check, client)
	if ctx.Err() != nil {
		return borrowed{}, ctx.Err()
	}
	if err != nil {
		sha, ok := c.anyLoader(previous)
		if !ok {
			return borrowed{}, err
		}
		l, lockErr := c.lock(loaderLock(sha), shared)
		if lockErr != nil {
			return borrowed{}, errors.Join(err, lockErr)
		}
		return borrowed{sha: sha, lock: l, warning: fmt.Sprintf("could not check that the boot loader is up to date, using the cached copy: %v", err)}, nil
	}
	if len(release.Files) != 1 || !hexSHA.MatchString(release.Files[0].SHA256) {
		return borrowed{}, errors.New("the boot loader has no published checksum")
	}
	sha := release.Files[0].SHA256
	p := plan{ref: entry.Ref, dir: c.loaderDir(sha), release: release}
	l, err := c.ensureLoader(ctx, sha, func() error {
		_, err := c.fetch(ctx, client, p, "", newCounter(ctx, client, p, progress))
		return err
	})
	return borrowed{sha: sha, lock: l}, err
}

func (c Cache) anyLoader(preferred string) (string, bool) {
	if c.loaderIntact(preferred) {
		return preferred, true
	}
	entries, _ := os.ReadDir(filepath.Join(c.root, loaderDirName))
	for _, e := range entries {
		if c.loaderIntact(e.Name()) {
			return e.Name(), true
		}
	}
	return "", false
}

func (c Cache) ensureLoader(ctx context.Context, sha string, fetch func() error) (*lock, error) {
	name := loaderLock(sha)
	for served := 0; ; {
		l, err := c.lock(name, exclusive)
		switch {
		case err == nil:
			filled, err := c.fillLoader(l, sha, fetch)
			if filled != nil || err != nil {
				return filled, err
			}
			continue
		case !errors.Is(err, errBusy):
			return nil, err
		}
		l, damaged := c.sharedLoader(sha)
		if l != nil {
			return l, nil
		}
		if damaged {
			if served++; served > 20 {
				return nil, errors.New("the cached boot loader is damaged and another pxe process serves it: stop it, then pull again")
			}
		}
		select {
		case <-ctx.Done():
			return nil, ctx.Err()
		case <-time.After(100 * time.Millisecond):
		}
	}
}

func (c Cache) fillLoader(l *lock, sha string, fetch func() error) (*lock, error) {
	if !c.loaderIntact(sha) {
		if err := fetch(); err != nil {
			l.close()
			return nil, err
		}
	}
	if err := l.share(); err != nil {
		l.close()
		return nil, err
	}
	if c.loaderIntact(sha) {
		return l, nil
	}
	l.close()
	return nil, nil
}

func (c Cache) sharedLoader(sha string) (intact *lock, damaged bool) {
	l, err := c.lock(loaderLock(sha), shared)
	if err != nil {
		return nil, false
	}
	if c.loaderIntact(sha) {
		return l, false
	}
	l.close()
	return nil, true
}

func (c Cache) plan(ctx context.Context, client *http.Client, p plan, entry source.Entry) (plan, error) {
	have := p.cached
	check, cancel := ctx, context.CancelFunc(func() {})
	if have != nil {
		check, cancel = context.WithTimeout(ctx, checkTimeout)
	}
	defer cancel()
	release, err := entry.Resolve(check, client)
	fresh := false
	if err == nil && have != nil {
		fresh, err = current(check, client, *have, release)
	}
	switch {
	case ctx.Err() != nil:
		return plan{}, ctx.Err()
	case err != nil && have != nil:
		p.warning = fmt.Sprintf("could not check that %s is up to date, using the cached copy: %v", entry.Ref, err)
	case err != nil:
		return plan{}, err
	case !fresh:
		p.cached = nil
	}
	p.release = release
	return p, nil
}

func current(ctx context.Context, client *http.Client, img Image, release source.Release) (bool, error) {
	if len(img.Files) == 0 {
		return len(release.Files) == 1 && img.SHA256 != "" && img.SHA256 == release.Files[0].SHA256, nil
	}
	if len(img.Files) != len(release.Files) {
		return false, nil
	}
	for _, f := range release.Files {
		i := slices.IndexFunc(img.Files, func(s Stored) bool { return s.URL == f.URL })
		if i < 0 {
			return false, nil
		}
		stored := img.Files[i]
		if f.SHA256 != "" {
			if stored.SHA256 != f.SHA256 {
				return false, nil
			}
			continue
		}
		res, err := source.Do(ctx, client, http.MethodHead, f.URL, true)
		if err != nil {
			return false, err
		}
		_ = res.Body.Close()
		if !stored.unchanged(res.Header) {
			return false, nil
		}
	}
	return true, nil
}

func (s Stored) unchanged(h http.Header) bool {
	switch {
	case s.ETag != "":
		return h.Get("ETag") == s.ETag
	case s.Modified != "":
		return h.Get("Last-Modified") == s.Modified
	default:
		return false
	}
}

func newCounter(ctx context.Context, client *http.Client, p plan, progress Progress) *counter {
	count := &counter{progress: progress}
	if progress != nil {
		count.total = totalSize(ctx, client, p.release.Files)
	}
	return count
}

func totalSize(ctx context.Context, client *http.Client, files []source.File) int64 {
	ctx, cancel := context.WithTimeout(ctx, checkTimeout)
	defer cancel()
	var total int64
	for _, f := range files {
		res, err := source.Do(ctx, client, http.MethodHead, f.URL, f.SHA256 == "")
		if err != nil {
			return -1
		}
		_ = res.Body.Close()
		if res.ContentLength < 0 {
			return -1
		}
		total += res.ContentLength
	}
	return total
}

func (c Cache) fetch(ctx context.Context, client *http.Client, p plan, loader string, count *counter) (Image, error) {
	tmp, err := c.staging(ctx)
	if err != nil {
		return Image{}, err
	}
	defer func() { _ = os.RemoveAll(tmp) }()
	files := filepath.Join(tmp, filesDir)
	if err := os.Mkdir(files, 0o755); err != nil {
		return Image{}, err
	}
	img := Image{Ref: p.ref, Version: p.release.Version, PulledAt: time.Now().UTC(), Layout: &p.release.Layout, Loader: loader}
	if err := fetchFiles(ctx, client, p, tmp, count, &img); err != nil {
		return Image{}, err
	}
	if img.Paths, err = listFiles(files); err != nil {
		return Image{}, err
	}
	dirs := []string{files}
	if loader != "" {
		dirs = append(dirs, filepath.Join(c.loaderDir(loader), filesDir))
	}
	if name := missing(p.release.Layout, dirs); name != "" {
		return Image{}, fmt.Errorf("%s has no %s after the download", p.ref, name)
	}
	if err := publish(tmp, p.dir, img); err != nil {
		return Image{}, err
	}
	return img, nil
}

func fetchFiles(ctx context.Context, client *http.Client, p plan, tmp string, count *counter, img *Image) error {
	root, err := os.OpenRoot(filepath.Join(tmp, filesDir))
	if err != nil {
		return err
	}
	defer func() { _ = root.Close() }()
	for _, f := range p.release.Files {
		dst, err := destination(root, tmp, f)
		if err != nil {
			return err
		}
		before := count.done
		stored, err := download(ctx, client, f, dst, count)
		if err != nil {
			return err
		}
		if stored.Published && stored.SHA256 != f.SHA256 {
			return fmt.Errorf("checksum mismatch for %s: %s has %s, want %s", p.ref, f.URL, stored.SHA256, f.SHA256)
		}
		img.Files = append(img.Files, stored)
		if f.Unpack == nil {
			img.Size += count.done - before
			continue
		}
		size, err := extract(ctx, dst.Name(), filepath.Join(tmp, filesDir), *f.Unpack)
		if err != nil {
			return fmt.Errorf("extract %s: %w", p.ref, err)
		}
		img.Size += size
		img.SHA256 = stored.SHA256
		if err := os.Remove(dst.Name()); err != nil {
			return err
		}
	}
	return nil
}

func destination(root *os.Root, tmp string, f source.File) (*os.File, error) {
	if f.Unpack != nil {
		return os.Create(filepath.Join(tmp, "archive"))
	}
	if !inside(f.Path) {
		return nil, fmt.Errorf("unsafe path %q", f.Path)
	}
	if err := root.MkdirAll(path.Dir(f.Path), 0o755); err != nil {
		return nil, err
	}
	return root.OpenFile(f.Path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o644)
}

func publish(tmp, dir string, img Image) error {
	if err := writeMeta(tmp, img); err != nil {
		return err
	}
	if err := os.Chmod(tmp, 0o755); err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(dir), 0o755); err != nil {
		return err
	}
	if err := os.RemoveAll(dir); err != nil {
		return err
	}
	return os.Rename(tmp, dir)
}

func listFiles(dir string) ([]string, error) {
	var names []string
	err := fs.WalkDir(os.DirFS(dir), ".", func(name string, e fs.DirEntry, err error) error {
		if err == nil && !e.IsDir() {
			names = append(names, name)
		}
		return err
	})
	return names, err
}

type counter struct {
	done, total int64
	progress    Progress
}

func (c *counter) Write(p []byte) (int, error) {
	c.done += int64(len(p))
	if c.progress != nil {
		c.progress(c.done, c.total)
	}
	return len(p), nil
}

func download(ctx context.Context, client *http.Client, f source.File, dst *os.File, count *counter) (Stored, error) {
	defer func() { _ = dst.Close() }()
	res, err := source.Do(ctx, client, http.MethodGet, f.URL, f.SHA256 == "")
	if err != nil {
		return Stored{}, err
	}
	defer func() { _ = res.Body.Close() }()
	hash := sha256.New()
	if _, err := io.Copy(io.MultiWriter(dst, hash, count), res.Body); err != nil {
		return Stored{}, fmt.Errorf("download %s: %w", f.URL, err)
	}
	return Stored{
		URL:       f.URL,
		SHA256:    hex.EncodeToString(hash.Sum(nil)),
		Published: f.SHA256 != "",
		ETag:      res.Header.Get("ETag"),
		Modified:  res.Header.Get("Last-Modified"),
	}, dst.Close()
}
