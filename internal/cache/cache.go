package cache

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/eznix86/pxe/internal/source"
)

const (
	metaFile      = "image.json"
	filesDir      = "files"
	loaderDirName = ".loader"
	locksDirName  = ".locks"
)

var (
	hexSHA     = regexp.MustCompile(`^[0-9a-f]{64}$`)
	refPattern = regexp.MustCompile(`^[a-z][a-z0-9-]{0,31}:[a-z0-9]{1,32}(\.[a-z0-9]{1,8})?$`)

	ErrNotCached = errors.New("image is not in the cache")
	ErrDamaged   = errors.New("image is damaged")
)

type Stored struct {
	URL       string `json:"url"`
	SHA256    string `json:"sha256"`
	Published bool   `json:"published"`
	ETag      string `json:"etag,omitempty"`
	Modified  string `json:"modified,omitempty"`
}

type Image struct {
	Ref      string         `json:"ref"`
	Version  string         `json:"version,omitempty"`
	Size     int64          `json:"size"`
	SHA256   string         `json:"sha256"`
	PulledAt time.Time      `json:"pulledAt"`
	Files    []Stored       `json:"files,omitempty"`
	Layout   *source.Layout `json:"layout,omitempty"`
	Loader   string         `json:"loader,omitempty"`
	Paths    []string       `json:"paths,omitempty"`
}

type Cache struct {
	root string
}

func Open() (Cache, error) {
	if dir := os.Getenv("PXE_CACHE_DIR"); dir != "" {
		return New(dir), nil
	}
	base, err := os.UserCacheDir()
	if err != nil {
		return Cache{}, fmt.Errorf("find the cache directory: %w", err)
	}
	return New(filepath.Join(base, "pxe")), nil
}

func New(root string) Cache { return Cache{root: root} }

func (c Cache) VersionsFile() string { return filepath.Join(c.root, "versions.json") }

func ValidateRef(ref string) error {
	if !refPattern.MatchString(ref) {
		return fmt.Errorf("invalid image reference %q: expected name:version, for example debian:13", ref)
	}
	return nil
}

func (c Cache) dir(ref string) (string, error) {
	if err := ValidateRef(ref); err != nil {
		return "", err
	}
	return filepath.Join(c.root, strings.Replace(ref, ":", "-", 1)), nil
}

func (c Cache) loaderDir(sha string) string { return filepath.Join(c.root, loaderDirName, sha) }

func (c Cache) Get(ref string) (Image, []string, error) {
	dir, err := c.dir(ref)
	if err != nil {
		return Image{}, nil, err
	}
	img, err := readMeta(dir)
	if errors.Is(err, fs.ErrNotExist) {
		return Image{}, nil, fmt.Errorf("%s: %w", ref, ErrNotCached)
	}
	if err != nil {
		return Image{}, nil, err
	}
	dirs, ok := c.intact(img, dir)
	if !ok {
		return Image{}, nil, fmt.Errorf("%s: %w: run `pxe pull %s`", ref, ErrDamaged, ref)
	}
	return img, dirs, nil
}

func (c Cache) Use(ref string) (_ Image, _ []string, release func(), err error) {
	if _, _, err := c.Get(ref); err != nil {
		return Image{}, nil, nil, err
	}
	dir, err := c.dir(ref)
	if err != nil {
		return Image{}, nil, nil, err
	}
	image, err := c.lock(filepath.Base(dir), shared)
	if err != nil {
		return Image{}, nil, nil, fmt.Errorf("%s is being pulled or deleted by another pxe process: %w", ref, err)
	}
	held := []*lock{image}
	release = func() {
		for _, l := range held {
			l.close()
		}
	}
	defer func() {
		if err != nil {
			release()
		}
	}()
	img, _, err := c.Get(ref)
	if err != nil {
		return Image{}, nil, nil, err
	}
	if img.Loader != "" {
		loader, err := c.lock(loaderLock(img.Loader), shared)
		if err != nil {
			return Image{}, nil, nil, fmt.Errorf("the boot loader of %s is being fetched or deleted by another pxe process: %w", ref, err)
		}
		held = append(held, loader)
	}
	img, dirs, err := c.Get(ref)
	if err != nil {
		return Image{}, nil, nil, err
	}
	return img, dirs, release, nil
}

func (c Cache) intact(img Image, dir string) ([]string, bool) {
	files := filepath.Join(dir, filesDir)
	dirs := []string{files}
	if !complete(img, files) {
		return nil, false
	}
	if img.Loader != "" {
		if !c.loaderIntact(img.Loader) {
			return nil, false
		}
		dirs = append(dirs, filepath.Join(c.loaderDir(img.Loader), filesDir))
	}
	return dirs, img.Layout == nil || missing(*img.Layout, dirs) == ""
}

func (c Cache) loaderIntact(sha string) bool {
	if !hexSHA.MatchString(sha) {
		return false
	}
	img, err := readMeta(c.loaderDir(sha))
	return err == nil && complete(img, filepath.Join(c.loaderDir(sha), filesDir))
}

func present(name string, dirs ...string) bool {
	return slices.ContainsFunc(dirs, func(dir string) bool {
		_, err := os.Stat(filepath.Join(dir, name))
		return err == nil
	})
}

func complete(img Image, files string) bool {
	if _, err := os.Stat(files); err != nil {
		return false
	}
	return !slices.ContainsFunc(img.Paths, func(name string) bool { return !present(name, files) })
}

func missing(l source.Layout, dirs []string) string {
	names := []string{l.Kernel, l.Initrd, l.Modloop}
	for _, name := range l.BootFiles {
		names = append(names, name)
	}
	if l.Menu == nil {
		names = append(names, l.GrubConfig)
	}
	slices.Sort(names)
	for _, name := range names {
		if name != "" && !present(name, dirs...) {
			return name
		}
	}
	return ""
}

type Listing struct {
	Images   []Image
	Warnings []string
}

func (c Cache) imageDirs() ([]string, error) {
	entries, err := os.ReadDir(c.root)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	var names []string
	for _, e := range entries {
		if e.IsDir() && !strings.HasPrefix(e.Name(), ".") {
			names = append(names, e.Name())
		}
	}
	return names, err
}

func (c Cache) List() (Listing, error) {
	var out Listing
	names, err := c.imageDirs()
	if err != nil {
		return out, err
	}
	for _, name := range names {
		dir := filepath.Join(c.root, name)
		img, err := readMeta(dir)
		if errors.Is(err, fs.ErrNotExist) {
			continue
		}
		ref := strings.Replace(name, "-", ":", 1)
		intact := err == nil && img.Ref == ref
		if intact {
			_, intact = c.intact(img, dir)
		}
		if !intact {
			out.Warnings = append(out.Warnings, fmt.Sprintf("%s is damaged and skipped: delete it with `pxe rm %s` or pull it again", ref, ref))
			continue
		}
		out.Images = append(out.Images, img)
	}
	slices.SortFunc(out.Images, func(a, b Image) int { return strings.Compare(a.Ref, b.Ref) })
	return out, nil
}

func (c Cache) Remove(ref string) error {
	dir, err := c.dir(ref)
	if err != nil {
		return err
	}
	if _, err := os.Lstat(dir); errors.Is(err, fs.ErrNotExist) {
		return fmt.Errorf("%s: %w", ref, ErrNotCached)
	}
	l, err := c.lockImage(ref, dir)
	if err != nil {
		return err
	}
	defer c.prune()
	defer l.close()
	return os.RemoveAll(dir)
}

func (c Cache) used() map[string]bool {
	used := map[string]bool{}
	names, _ := c.imageDirs()
	for _, name := range names {
		if img, err := readMeta(filepath.Join(c.root, name)); err == nil {
			used[img.Loader] = true
		}
	}
	return used
}

func (c Cache) prune() {
	entries, err := os.ReadDir(filepath.Join(c.root, loaderDirName))
	if err != nil {
		return
	}
	for _, e := range entries {
		if c.used()[e.Name()] {
			continue
		}
		l, err := c.lock(loaderLock(e.Name()), exclusive)
		if err != nil {
			continue
		}
		if !c.used()[e.Name()] {
			_ = os.RemoveAll(c.loaderDir(e.Name()))
		}
		l.close()
	}
}

func writeMeta(dir string, img Image) error {
	raw, err := json.Marshal(img)
	if err != nil {
		return err
	}
	f, err := os.CreateTemp(dir, ".meta-*")
	if err != nil {
		return err
	}
	defer func() { _ = os.Remove(f.Name()) }()
	_, err = f.Write(raw)
	if err := errors.Join(err, f.Chmod(0o644), f.Close()); err != nil {
		return err
	}
	return os.Rename(f.Name(), filepath.Join(dir, metaFile))
}

func readMeta(dir string) (Image, error) {
	raw, err := os.ReadFile(filepath.Join(dir, metaFile))
	if err != nil {
		return Image{}, err
	}
	var img Image
	if err := json.Unmarshal(raw, &img); err != nil {
		return Image{}, fmt.Errorf("read %s: %w", filepath.Join(dir, metaFile), err)
	}
	return img, nil
}

func (c Cache) staging(ctx context.Context) (string, error) {
	if err := ctx.Err(); err != nil {
		return "", err
	}
	if err := os.MkdirAll(c.root, 0o755); err != nil {
		return "", err
	}
	return os.MkdirTemp(c.root, ".pull-*")
}
