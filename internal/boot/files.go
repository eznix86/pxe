package boot

import (
	"bytes"
	"errors"
	"io"
	"io/fs"
	"os"
	"path"
	"slices"
	"strings"

	"github.com/eznix86/pxe/internal/event"
	"github.com/eznix86/pxe/internal/source"
)

var errRefused = errors.New("path is not allowed")

type content interface {
	io.ReadSeeker
	io.ReaderAt
	io.Closer
}

type memory struct{ *bytes.Reader }

func (memory) Close() error { return nil }

type tree struct {
	roots   []*os.Root
	virtual map[string][]byte
	rewrite func(name string) (func([]byte) []byte, bool)
}

func cleanPath(requested string) (string, error) {
	if strings.ContainsAny(requested, "\x00\\") || slices.Contains(strings.Split(requested, "/"), "..") {
		return "", errRefused
	}
	name := strings.TrimPrefix(path.Clean("/"+requested), "/")
	if name == "" {
		return "", errRefused
	}
	return name, nil
}

func (t tree) open(name string) (content, int64, error) {
	if b, ok := t.virtual[name]; ok {
		return memory{bytes.NewReader(b)}, int64(len(b)), nil
	}
	f, err := t.find(name)
	if err != nil {
		return nil, 0, err
	}
	info, err := f.Stat()
	if err != nil || !info.Mode().IsRegular() {
		_ = f.Close()
		return nil, 0, errors.Join(err, fs.ErrNotExist)
	}
	edit, ok := t.rewrite(name)
	if !ok {
		return f, info.Size(), nil
	}
	defer func() { _ = f.Close() }()
	raw, err := io.ReadAll(f)
	if err != nil {
		return nil, 0, err
	}
	out := edit(raw)
	return memory{bytes.NewReader(out)}, int64(len(out)), nil
}

func (t tree) find(name string) (f *os.File, err error) {
	for _, root := range t.roots {
		if f, err = root.Open(name); err == nil {
			return f, nil
		}
	}
	return nil, errors.Join(err, fs.ErrNotExist)
}

func role(l source.Layout, name string) event.Role {
	switch {
	case name == l.Kernel:
		return event.RoleKernel
	case name == l.Initrd:
		return event.RoleInitrd
	case l.Modloop != "" && name == l.Modloop:
		return event.RoleModloop
	case slices.Contains(l.Loaders, path.Base(name)):
		return event.RoleLoader
	default:
		return event.RoleOther
	}
}
