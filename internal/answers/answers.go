package answers

import (
	"encoding/json"
	"errors"
	"io"
	"io/fs"
	"os"
	"os/user"
	"path/filepath"
	"runtime"
)

const (
	maxFile  = 1 << 20
	fileName = "answers.json"
)

type Saved struct {
	Hostname   *string `json:"hostname,omitempty"`
	User       *string `json:"user,omitempty"`
	FullName   *string `json:"fullName,omitempty"`
	SSHKeyFile *string `json:"sshKeyFile,omitempty"`
	Locale     *string `json:"locale,omitempty"`
	Keymap     *string `json:"keymap,omitempty"`
	Timezone   *string `json:"timezone,omitempty"`
}

type Store struct {
	Path        string
	owner       *owner
	unavailable error
}

type process struct {
	goos      string
	euid      int
	getenv    func(string) string
	lookup    func(string) (*user.User, error)
	configDir func() (string, error)
	chown     func(f *os.File, uid, gid int) error
}

func Open() Store {
	return open(process{
		goos:      runtime.GOOS,
		euid:      os.Geteuid(),
		getenv:    os.Getenv,
		lookup:    user.Lookup,
		configDir: os.UserConfigDir,
		chown:     (*os.File).Chown,
	})
}

func open(p process) Store {
	if name := p.getenv("SUDO_USER"); p.euid == 0 && name != "" && name != "root" {
		return sudoStore(p, name)
	}
	dir, err := p.configDir()
	if err != nil {
		return Store{unavailable: err}
	}
	return Store{Path: filepath.Join(dir, "pxe", fileName)}
}

var errNoPath = errors.New("there is no configuration folder")

func (s Store) Load() (Saved, error) {
	if s.Path == "" {
		return Saved{}, nil
	}
	f, err := s.openSaved()
	if errors.Is(err, fs.ErrNotExist) {
		return Saved{}, nil
	}
	if err != nil {
		return Saved{}, err
	}
	defer func() { _ = f.Close() }()
	var saved Saved
	if err := json.NewDecoder(io.LimitReader(f, maxFile)).Decode(&saved); err != nil {
		return Saved{}, err
	}
	return saved, nil
}

func (s Store) openSaved() (*os.File, error) {
	if s.owner != nil {
		return s.owner.open()
	}
	return os.Open(s.Path)
}

func (s Store) Save(saved Saved) error {
	if s.unavailable != nil {
		return s.unavailable
	}
	if s.Path == "" {
		return errNoPath
	}
	raw, err := json.MarshalIndent(saved, "", "  ")
	if err != nil {
		return err
	}
	if s.owner != nil {
		return s.owner.write(raw)
	}
	if err := os.MkdirAll(filepath.Dir(s.Path), 0o700); err != nil {
		return err
	}
	f, err := os.CreateTemp(filepath.Dir(s.Path), ".answers-*")
	if err != nil {
		return err
	}
	defer func() { _ = os.Remove(f.Name()) }()
	_, err = f.Write(raw)
	if err := errors.Join(err, f.Chmod(0o600), f.Close()); err != nil {
		return err
	}
	return os.Rename(f.Name(), s.Path)
}
