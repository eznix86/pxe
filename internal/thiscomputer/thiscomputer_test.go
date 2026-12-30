package thiscomputer

import (
	"context"
	"errors"
	"io/fs"
	"os/user"
	"path"
	"strings"
	"testing"
)

const usLayout = `(
        {
        InputSourceKind = "Keyboard Layout";
        "KeyboardLayout ID" = 0;
        "KeyboardLayout Name" = "U.S.";
    },
        {
        "Bundle ID" = "com.apple.PressAndHold";
        InputSourceKind = "Non Keyboard Input Method";
    }
)
`

const keyboardFile = `# KEYBOARD CONFIGURATION FILE

XKBMODEL="pc105"
XKBLAYOUT="fr,us"
XKBVARIANT=""
BACKSPACE="guess"
`

type machine struct {
	env, files, links, commands map[string]string
	keys                        []string
	account                     user.User
	others                      map[string]user.User
}

func (m machine) system(goos string) system {
	read := func(from map[string]string, key string) (string, error) {
		if v, ok := from[key]; ok {
			return v, nil
		}
		return "", fs.ErrNotExist
	}
	return system{
		goos:    goos,
		getenv:  func(k string) string { return m.env[k] },
		home:    func() (string, error) { return m.account.HomeDir, nil },
		current: func() (*user.User, error) { return &m.account, nil },
		lookup: func(name string) (*user.User, error) {
			if u, ok := m.others[name]; ok {
				return &u, nil
			}
			return nil, errors.New("unknown user")
		},
		readFile: func(p string) ([]byte, error) {
			v, err := read(m.files, p)
			return []byte(v), err
		},
		readlink: func(p string) (string, error) { return read(m.links, p) },
		glob: func(pattern string) ([]string, error) {
			var found []string
			for _, k := range m.keys {
				if ok, _ := path.Match(pattern, k); ok {
					found = append(found, k)
				}
			}
			return found, nil
		},
		output: func(_ context.Context, _ string, args ...string) ([]byte, error) {
			v, err := read(m.commands, strings.Join(args[1:], " "))
			return []byte(v), err
		},
	}
}

func TestAMacGivesItsAccountKeyLocaleKeyboardAndTimeZone(t *testing.T) {
	mac := machine{
		env:      map[string]string{"LANG": "C.UTF-8"},
		commands: map[string]string{"-g AppleLocale": "en_US\n", "com.apple.HIToolbox AppleSelectedInputSources": usLayout},
		links:    map[string]string{"/etc/localtime": "/var/db/timezone/zoneinfo/Indian/Mauritius"},
		keys:     []string{"/Users/ann/.ssh/id_rsa.pub", "/Users/ann/.ssh/id_ed25519.pub"},
		account:  user.User{Username: "ann", Name: "Ann Lee", HomeDir: "/Users/ann"},
	}
	want := Facts{Home: "/Users/ann", User: "ann", FullName: "Ann Lee", SSHKeyFile: "/Users/ann/.ssh/id_ed25519.pub", Locale: "en_US.UTF-8", Keymap: "us", Timezone: "Indian/Mauritius"}
	if got := mac.system("darwin").facts(t.Context()); got != want {
		t.Fatalf("got %+v", got)
	}
}

func TestLinuxReadsTheEnvironmentAndTheFilesInEtc(t *testing.T) {
	linux := machine{
		env:     map[string]string{"LC_ALL": "POSIX", "LC_MESSAGES": "de_DE.UTF-8", "LANG": "fr_FR.UTF-8"},
		files:   map[string]string{"/etc/default/keyboard": keyboardFile, "/etc/timezone": "Europe/Paris\n"},
		keys:    []string{"/home/ann/.ssh/work.pub"},
		account: user.User{Username: "ann", Name: "Ann Lee,Room 1,,", HomeDir: "/home/ann"},
	}
	want := Facts{Home: "/home/ann", User: "ann", FullName: "Ann Lee", SSHKeyFile: "/home/ann/.ssh/work.pub", Locale: "de_DE.UTF-8", Keymap: "fr", Timezone: "Europe/Paris"}
	if got := linux.system("linux").facts(t.Context()); got != want {
		t.Fatalf("got %+v", got)
	}
}

func TestLinuxFallsBackToTheConsoleKeymap(t *testing.T) {
	linux := machine{files: map[string]string{"/etc/vconsole.conf": "KEYMAP=de-latin1\nFONT=eurlatgr\n"}}
	if got := linux.system("linux").facts(t.Context()).Keymap; got != "de-latin1" {
		t.Fatalf("keymap %q", got)
	}
}

func TestSudoUsesTheAccountThatRanIt(t *testing.T) {
	linux := machine{
		env:     map[string]string{"SUDO_USER": "ann"},
		account: user.User{Username: "root", Name: "root", HomeDir: "/root"},
		others:  map[string]user.User{"ann": {Username: "ann", Name: "Ann Lee", HomeDir: "/home/ann"}},
		keys:    []string{"/root/.ssh/id_ed25519.pub", "/home/ann/.ssh/id_ecdsa.pub"},
	}
	got := linux.system("linux").facts(t.Context())
	if got.User != "ann" || got.FullName != "Ann Lee" || got.SSHKeyFile != "/home/ann/.ssh/id_ecdsa.pub" {
		t.Fatalf("got %+v", got)
	}
}

func TestRootIsNeverOffered(t *testing.T) {
	linux := machine{account: user.User{Username: "root", Name: "root", HomeDir: "/root"}}
	if got := linux.system("linux").facts(t.Context()); got.User != "" || got.FullName != "" {
		t.Fatalf("got %+v", got)
	}
}

func TestNothingIsGuessedFromAnUnknownLayoutOrSeveralUnusualKeys(t *testing.T) {
	mac := machine{
		commands: map[string]string{"com.apple.HIToolbox AppleSelectedInputSources": `({ "KeyboardLayout Name" = Dvorak; })`},
		keys:     []string{"/Users/ann/.ssh/a.pub", "/Users/ann/.ssh/b.pub"},
		account:  user.User{Username: "ann", HomeDir: "/Users/ann"},
	}
	if got := mac.system("darwin").facts(t.Context()); got.Keymap != "" || got.SSHKeyFile != "" || got.Locale != "" || got.Timezone != "" {
		t.Fatalf("got %+v", got)
	}
}

func TestSudoOnAMacReadsThePreferencesOfTheAccountThatRanIt(t *testing.T) {
	mac := machine{
		env:    map[string]string{"SUDO_USER": "ann"},
		others: map[string]user.User{"ann": {Username: "ann", HomeDir: "/Users/ann"}},
		commands: map[string]string{
			"-g AppleLocale": "de_DE\n",
			"com.apple.HIToolbox AppleSelectedInputSources":                                `({ "KeyboardLayout Name" = German; })`,
			"/Users/ann/Library/Preferences/.GlobalPreferences AppleLocale":                "fr_FR\n",
			"/Users/ann/Library/Preferences/com.apple.HIToolbox AppleSelectedInputSources": `({ "KeyboardLayout Name" = French; })`,
		},
	}
	if got := mac.system("darwin").facts(t.Context()); got.Locale != "fr_FR.UTF-8" || got.Keymap != "fr" {
		t.Fatalf("got %+v", got)
	}
}
