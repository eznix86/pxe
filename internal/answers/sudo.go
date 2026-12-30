package answers

import (
	"crypto/rand"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strconv"

	"golang.org/x/sys/unix"
)

const folderFlags = unix.O_RDONLY | unix.O_DIRECTORY | unix.O_CLOEXEC

type owner struct {
	home     string
	folders  []string
	uid, gid int
	chown    func(f *os.File, uid, gid int) error
}

func sudoStore(p process, name string) Store {
	account, err := p.lookup(name)
	if err != nil {
		return Store{unavailable: fmt.Errorf("find the account that ran sudo: %w", err)}
	}
	uid, uidErr := strconv.Atoi(p.getenv("SUDO_UID"))
	gid, gidErr := strconv.Atoi(p.getenv("SUDO_GID"))
	if uidErr != nil || gidErr != nil || uid <= 0 || gid < 0 {
		return Store{unavailable: errors.New("SUDO_UID and SUDO_GID do not name a normal user")}
	}
	folders := []string{".config", "pxe"}
	if p.goos == "darwin" {
		folders = []string{"Library", "Application Support", "pxe"}
	}
	o := &owner{home: account.HomeDir, folders: folders, uid: uid, gid: gid, chown: p.chown}
	return Store{Path: filepath.Join(o.home, filepath.Join(folders...), fileName), owner: o}
}

func (o *owner) folder(create bool) (*os.File, error) {
	fd, err := unix.Open(o.home, folderFlags, 0)
	if err != nil {
		return nil, &fs.PathError{Op: "open", Path: o.home, Err: err}
	}
	current := os.NewFile(uintptr(fd), o.home)
	for _, name := range o.folders {
		next, err := o.enter(current, name, create)
		_ = current.Close()
		if err != nil {
			return nil, err
		}
		current = next
	}
	return current, nil
}

func (o *owner) enter(parent *os.File, name string, create bool) (*os.File, error) {
	path := filepath.Join(parent.Name(), name)
	created := false
	if create {
		err := unix.Mkdirat(int(parent.Fd()), name, 0o700)
		if err != nil && !errors.Is(err, unix.EEXIST) {
			return nil, &fs.PathError{Op: "mkdir", Path: path, Err: err}
		}
		created = err == nil
	}
	fd, err := unix.Openat(int(parent.Fd()), name, folderFlags|unix.O_NOFOLLOW, 0)
	if err != nil {
		return nil, &fs.PathError{Op: "open", Path: path, Err: err}
	}
	folder := os.NewFile(uintptr(fd), path)
	if created {
		if err := o.give(folder); err != nil {
			_ = folder.Close()
			return nil, err
		}
	}
	return folder, nil
}

func (o *owner) give(f *os.File) error { return o.chown(f, o.uid, o.gid) }

func (o *owner) open() (*os.File, error) {
	folder, err := o.folder(false)
	if err != nil {
		return nil, err
	}
	defer func() { _ = folder.Close() }()
	path := filepath.Join(folder.Name(), fileName)
	fd, err := unix.Openat(int(folder.Fd()), fileName, unix.O_RDONLY|unix.O_NOFOLLOW|unix.O_NONBLOCK|unix.O_CLOEXEC, 0)
	if err != nil {
		return nil, &fs.PathError{Op: "open", Path: path, Err: err}
	}
	f := os.NewFile(uintptr(fd), path)
	if info, err := f.Stat(); err != nil || !info.Mode().IsRegular() {
		_ = f.Close()
		return nil, fmt.Errorf("%s is not a regular file", path)
	}
	return f, nil
}

func (o *owner) write(raw []byte) error {
	folder, err := o.folder(true)
	if err != nil {
		return err
	}
	defer func() { _ = folder.Close() }()
	in := int(folder.Fd())
	temporary := ".answers-" + rand.Text()
	fd, err := unix.Openat(in, temporary, unix.O_WRONLY|unix.O_CREAT|unix.O_EXCL|unix.O_NOFOLLOW|unix.O_CLOEXEC, 0o600)
	if err != nil {
		return &fs.PathError{Op: "create", Path: filepath.Join(folder.Name(), temporary), Err: err}
	}
	f := os.NewFile(uintptr(fd), filepath.Join(folder.Name(), temporary))
	defer func() { _ = unix.Unlinkat(in, temporary, 0) }()
	_, err = f.Write(raw)
	if err := errors.Join(err, o.give(f), f.Close()); err != nil {
		return err
	}
	return unix.Renameat(in, temporary, in, fileName)
}
