package thiscomputer

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"os/user"
	"path/filepath"
	"runtime"
	"strings"
	"time"
)

type Facts struct {
	Home, User, FullName, SSHKeyFile, Locale, Keymap, Timezone string
}

type system struct {
	goos     string
	getenv   func(string) string
	home     func() (string, error)
	current  func() (*user.User, error)
	lookup   func(string) (*user.User, error)
	readFile func(string) ([]byte, error)
	readlink func(string) (string, error)
	glob     func(string) ([]string, error)
	output   func(context.Context, string, ...string) ([]byte, error)
}

func Read(ctx context.Context) Facts {
	return system{
		goos:     runtime.GOOS,
		getenv:   os.Getenv,
		home:     os.UserHomeDir,
		current:  user.Current,
		lookup:   user.Lookup,
		readFile: os.ReadFile,
		readlink: os.Readlink,
		glob:     filepath.Glob,
		output: func(ctx context.Context, name string, args ...string) ([]byte, error) {
			ctx, cancel := context.WithTimeout(ctx, 3*time.Second)
			defer cancel()
			return exec.CommandContext(ctx, name, args...).Output()
		},
	}.facts(ctx)
}

func (s system) facts(ctx context.Context) Facts {
	account, home := s.account()
	f := Facts{Home: home, SSHKeyFile: s.sshKey(home), Locale: s.locale(ctx, home), Keymap: s.keymap(ctx, home), Timezone: s.timezone()}
	if account != nil && account.Username != "root" {
		f.User, f.FullName = account.Username, fullName(account.Name)
	}
	return f
}

func (s system) account() (*user.User, string) {
	if name := s.getenv("SUDO_USER"); name != "" {
		account, err := s.lookup(name)
		if err != nil {
			return nil, ""
		}
		return account, account.HomeDir
	}
	home, err := s.home()
	if err != nil {
		home = ""
	}
	account, err := s.current()
	if err != nil {
		return nil, home
	}
	return account, home
}

func (s system) sshKey(home string) string {
	if home == "" {
		return ""
	}
	found, err := s.glob(filepath.Join(home, ".ssh", "*.pub"))
	if err != nil {
		return ""
	}
	return chooseKey(found)
}

func (s system) preferences(ctx context.Context, home, domain, key string) (string, error) {
	if s.getenv("SUDO_USER") != "" {
		if home == "" {
			return "", errors.New("the account that ran sudo is unknown")
		}
		domain = filepath.Join(home, "Library", "Preferences", strings.Replace(domain, "-g", ".GlobalPreferences", 1))
	}
	raw, err := s.output(ctx, "defaults", "read", domain, key)
	return string(raw), err
}

func (s system) locale(ctx context.Context, home string) string {
	if locale := envLocale(s.getenv); locale != "" {
		return locale
	}
	if s.goos != "darwin" {
		return ""
	}
	out, err := s.preferences(ctx, home, "-g", "AppleLocale")
	if err != nil {
		return ""
	}
	return appleLocale(out)
}

func (s system) keymap(ctx context.Context, home string) string {
	if s.goos == "darwin" {
		out, err := s.preferences(ctx, home, "com.apple.HIToolbox", "AppleSelectedInputSources")
		if err != nil {
			return ""
		}
		return appleKeymap(out)
	}
	if raw, err := s.readFile("/etc/default/keyboard"); err == nil {
		if layout := xkbLayout(string(raw)); layout != "" {
			return layout
		}
	}
	raw, err := s.readFile("/etc/vconsole.conf")
	if err != nil {
		return ""
	}
	return assigned(string(raw), "KEYMAP")
}

func (s system) timezone() string {
	if target, err := s.readlink("/etc/localtime"); err == nil {
		if zone := zoneFromLink(target); zone != "" {
			return zone
		}
	}
	raw, err := s.readFile("/etc/timezone")
	if err != nil {
		return ""
	}
	return firstLine(string(raw))
}
