package cache

import (
	"archive/tar"
	"compress/gzip"
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path"
	"strings"

	"github.com/eznix86/pxe/internal/source"
)

const maxExtracted = 4 << 30

func extract(ctx context.Context, archive, dst string, unpack source.Unpack) (int64, error) {
	f, err := os.Open(archive)
	if err != nil {
		return 0, err
	}
	defer func() { _ = f.Close() }()
	zr, err := gzip.NewReader(f)
	if err != nil {
		return 0, err
	}
	if err := os.MkdirAll(dst, 0o755); err != nil {
		return 0, err
	}
	root, err := os.OpenRoot(dst)
	if err != nil {
		return 0, err
	}
	defer func() { _ = root.Close() }()

	x := &extraction{root: root, unpack: unpack, found: map[string]bool{}}
	if err := x.entries(ctx, tar.NewReader(zr)); err != nil {
		return 0, err
	}
	if err := x.verify(); err != nil {
		return 0, err
	}
	return x.size, nil
}

type extraction struct {
	root   *os.Root
	unpack source.Unpack
	size   int64
	links  []string
	found  map[string]bool
}

func (x *extraction) entries(ctx context.Context, tr *tar.Reader) error {
	for {
		if err := ctx.Err(); err != nil {
			return err
		}
		h, err := tr.Next()
		if errors.Is(err, io.EOF) {
			return nil
		}
		if err != nil {
			return err
		}
		if err := x.entry(h, tr); err != nil {
			return err
		}
	}
}

func (x *extraction) entry(h *tar.Header, content io.Reader) error {
	if !inside(h.Name) {
		return fmt.Errorf("unsafe path %q", h.Name)
	}
	name, wanted := placed(path.Clean(h.Name), x.unpack)
	if !wanted {
		return nil
	}
	x.found[path.Clean(h.Name)] = true
	if err := x.root.MkdirAll(path.Dir(name), 0o755); err != nil {
		return err
	}
	switch h.Typeflag {
	case tar.TypeDir:
		return x.root.MkdirAll(name, 0o755)
	case tar.TypeReg:
		return x.file(name, h.Size, content)
	case tar.TypeSymlink:
		return x.symlink(name, h.Linkname)
	default:
		return fmt.Errorf("unsupported entry %q of type %q", name, h.Typeflag)
	}
}

func (x *extraction) file(name string, want int64, content io.Reader) error {
	n, err := writeFile(x.root, name, io.LimitReader(content, maxExtracted-x.size))
	x.size += n
	if err == nil && n != want {
		err = fmt.Errorf("%q: archive is larger than %d bytes", name, int64(maxExtracted))
	}
	return err
}

func (x *extraction) symlink(name, target string) error {
	if path.IsAbs(target) || !inside(path.Join(path.Dir(name), target)) {
		return fmt.Errorf("unsafe symlink %q -> %q", name, target)
	}
	x.links = append(x.links, name)
	return x.root.Symlink(target, name)
}

func (x *extraction) verify() error {
	for name := range x.unpack.Keep {
		if !x.found[name] {
			return fmt.Errorf("the archive has no %s", name)
		}
	}
	for _, name := range x.links {
		if _, err := x.root.Stat(name); err != nil && !errors.Is(err, fs.ErrNotExist) {
			return fmt.Errorf("unsafe symlink %q: %w", name, err)
		}
	}
	return nil
}

func placed(name string, unpack source.Unpack) (string, bool) {
	if len(unpack.Keep) > 0 {
		to, ok := unpack.Keep[name]
		return to, ok
	}
	if unpack.Strip != "" {
		return strings.CutPrefix(name, unpack.Strip)
	}
	return name, name != "."
}

func inside(name string) bool {
	clean := path.Clean(name)
	return !path.IsAbs(name) && clean != ".." && !strings.HasPrefix(clean, "../")
}

func writeFile(root *os.Root, name string, r io.Reader) (int64, error) {
	f, err := root.OpenFile(name, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o644)
	if err != nil {
		return 0, err
	}
	n, err := io.Copy(f, r)
	return n, errors.Join(err, f.Close())
}
