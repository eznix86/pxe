package cache

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"

	"golang.org/x/sys/unix"
)

var errBusy = errors.New("locked by another pxe process")

const (
	shared    = unix.LOCK_SH
	exclusive = unix.LOCK_EX
)

type lock struct{ file *os.File }

func (c Cache) lock(name string, how int) (*lock, error) {
	dir := filepath.Join(c.root, locksDirName)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return nil, err
	}
	f, err := os.OpenFile(filepath.Join(dir, name), os.O_RDWR|os.O_CREATE, 0o644)
	if err != nil {
		return nil, err
	}
	l := &lock{f}
	if err := l.set(how); err != nil {
		l.close()
		return nil, err
	}
	return l, nil
}

func (c Cache) lockImage(ref, dir string) (*lock, error) {
	l, err := c.lock(filepath.Base(dir), exclusive)
	if errors.Is(err, errBusy) {
		return nil, fmt.Errorf("%s is in use: another pxe process serves or pulls it, stop it first", ref)
	}
	return l, err
}

func loaderLock(sha string) string { return "loader-" + sha }

func (l *lock) set(how int) error {
	err := unix.Flock(int(l.file.Fd()), how|unix.LOCK_NB)
	if errors.Is(err, unix.EWOULDBLOCK) {
		return errBusy
	}
	return err
}

func (l *lock) share() error { return l.set(shared) }

func (l *lock) close() {
	if l != nil {
		_ = l.file.Close()
	}
}
