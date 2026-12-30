package answers

import (
	"os"
	"os/user"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

type sudoRun struct {
	home    string
	env     map[string]string
	chowned []string
}

func underSudo(t *testing.T) *sudoRun {
	t.Helper()
	return &sudoRun{home: t.TempDir(), env: map[string]string{"SUDO_USER": "ann", "SUDO_UID": "501", "SUDO_GID": "20"}}
}

func (r *sudoRun) store(goos string) Store {
	return open(process{
		goos:      goos,
		euid:      0,
		getenv:    func(k string) string { return r.env[k] },
		lookup:    func(string) (*user.User, error) { return &user.User{HomeDir: r.home}, nil },
		configDir: func() (string, error) { return "/root/.config", nil },
		chown: func(f *os.File, uid, gid int) error {
			if uid != 501 || gid != 20 {
				panic("wrong owner")
			}
			name, _ := filepath.Rel(r.home, f.Name())
			if strings.Contains(name, ".answers-") {
				name = filepath.Join(filepath.Dir(name), "new file")
			}
			r.chowned = append(r.chowned, name)
			return nil
		},
	})
}

func TestUnderSudoTheAnswersGoToTheFolderOfTheUserAndBelongToThem(t *testing.T) {
	for goos, c := range map[string]struct {
		path    string
		chowned []string
	}{
		"linux":  {".config/pxe/answers.json", []string{".config", ".config/pxe", ".config/pxe/new file"}},
		"darwin": {"Library/Application Support/pxe/answers.json", []string{"Library", "Library/Application Support", "Library/Application Support/pxe", "Library/Application Support/pxe/new file"}},
	} {
		t.Run(goos, func(t *testing.T) {
			r, host := underSudo(t), "box"
			store := r.store(goos)
			if store.Path != filepath.Join(r.home, c.path) {
				t.Fatal(store.Path)
			}
			if err := store.Save(Saved{Hostname: &host}); err != nil {
				t.Fatal(err)
			}
			saved, err := store.Load()
			if err != nil || saved.Hostname == nil || *saved.Hostname != "box" || !slices.Equal(r.chowned, c.chowned) {
				t.Fatalf("%+v, %v, chowned %q", saved, err, r.chowned)
			}
			info, err := os.Stat(store.Path)
			if err != nil || info.Mode().Perm() != 0o600 {
				t.Fatal(info, err)
			}
		})
	}
}

func TestUnderSudoFoldersThatExistedKeepTheirOwner(t *testing.T) {
	r := underSudo(t)
	if err := os.Mkdir(filepath.Join(r.home, ".config"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := r.store("linux").Save(Saved{}); err != nil {
		t.Fatal(err)
	}
	if want := []string{".config/pxe", ".config/pxe/new file"}; !slices.Equal(r.chowned, want) {
		t.Fatalf("chowned %q", r.chowned)
	}
}

func TestUnderSudoASymlinkedFolderIsNeverWrittenThrough(t *testing.T) {
	for _, link := range []string{".config", ".config/pxe"} {
		r, elsewhere := underSudo(t), t.TempDir()
		if err := os.MkdirAll(filepath.Dir(filepath.Join(r.home, link)), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.Symlink(elsewhere, filepath.Join(r.home, link)); err != nil {
			t.Fatal(err)
		}
		err := r.store("linux").Save(Saved{})
		found, readErr := os.ReadDir(elsewhere)
		if err == nil || readErr != nil || len(found) != 0 {
			t.Errorf("%s: %v, wrote %v", link, err, found)
		}
	}
}

func TestUnderSudoASymlinkedFileIsNeitherReadNorWrittenThrough(t *testing.T) {
	r := underSudo(t)
	store := r.store("linux")
	target := filepath.Join(t.TempDir(), "secret")
	if err := os.WriteFile(target, []byte(`{"hostname":"stolen"}`), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Dir(store.Path), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(target, store.Path); err != nil {
		t.Fatal(err)
	}
	if saved, err := store.Load(); err == nil || saved.Hostname != nil {
		t.Fatalf("read through the link: %v", err)
	}
	if err := store.Save(Saved{}); err != nil {
		t.Fatal(err)
	}
	kept, err := os.ReadFile(target)
	info, statErr := os.Lstat(store.Path)
	if err != nil || statErr != nil || string(kept) != `{"hostname":"stolen"}` || !info.Mode().IsRegular() {
		t.Fatalf("%q, %v, %v", kept, err, statErr)
	}
}

func TestUnderSudoWithoutAUsableUserIDNothingIsSaved(t *testing.T) {
	r := underSudo(t)
	r.env["SUDO_UID"] = ""
	store := r.store("linux")
	if _, err := store.Load(); err != nil {
		t.Fatal(err)
	}
	if err := store.Save(Saved{}); err == nil {
		t.Fatal("saved")
	}
}
