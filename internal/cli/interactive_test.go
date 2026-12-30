package cli

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/netip"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	tea "github.com/charmbracelet/bubbletea"

	"github.com/eznix86/pxe/internal/answers"
	"github.com/eznix86/pxe/internal/app"
	"github.com/eznix86/pxe/internal/boot"
	"github.com/eznix86/pxe/internal/cache"
	"github.com/eznix86/pxe/internal/fakemirror"
	"github.com/eznix86/pxe/internal/netif"
	"github.com/eznix86/pxe/internal/thiscomputer"
)

const enter, ctrlC = "\r", "\x03"

type output struct {
	mu   sync.Mutex
	text strings.Builder
}

func (o *output) Write(p []byte) (int, error) {
	o.mu.Lock()
	defer o.mu.Unlock()
	return o.text.Write(p)
}

func (o *output) String() string {
	o.mu.Lock()
	defer o.mu.Unlock()
	return o.text.String()
}

type bench struct {
	app    app.App
	saved  answers.Store
	facts  thiscomputer.Facts
	typed  []string
	screen string
	asked  int
	out    output
	port   int
}

func newBench(t *testing.T) *bench {
	t.Helper()
	m := fakemirror.New(t)
	listener, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	port := listener.Addr().(*net.TCPAddr).Port
	_ = listener.Close()
	key := filepath.Join(t.TempDir(), "id_ed25519.pub")
	if err := os.WriteFile(key, []byte("ssh-ed25519 AAAAC3NzaC1lZDI1NTE5AAAAIGx5 ann@mac\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	loopback := netip.MustParseAddr("127.0.0.1")
	return &bench{
		port: port,
		app: app.App{
			Cache: cache.New(t.TempDir()), Sources: m.Catalog, Client: m.Client,
			Ports: boot.Ports{HTTP: port}, ListenIP: loopback, OfferTo: netip.AddrPortFrom(loopback, 9),
			Choose: func(string) (netif.Interface, error) { return netif.Interface{IP: loopback}, nil },
		},
		saved: answers.Store{Path: filepath.Join(t.TempDir(), "pxe", "answers.json")},
		facts: thiscomputer.Facts{User: "ann", FullName: "Ann Lee", SSHKeyFile: key, Locale: "en_US.UTF-8", Keymap: "us", Timezone: "Indian/Mauritius"},
	}
}

func (b *bench) console(terminal bool) console {
	return console{
		terminal: func() bool { return terminal },
		computer: func(context.Context) thiscomputer.Facts { return b.facts },
		saved:    b.saved,
		run: func(_ context.Context, m tea.Model) (tea.Model, error) {
			b.asked++
			for _, typed := range b.typed {
				msg := tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune(typed)}
				switch typed {
				case enter:
					msg = tea.KeyMsg{Type: tea.KeyEnter}
				case ctrlC:
					msg = tea.KeyMsg{Type: tea.KeyCtrlC}
				}
				m, _ = m.Update(msg)
				b.screen = m.View()
				if m.(prompter).outcome != asking {
					break
				}
			}
			return m, nil
		},
	}
}

func lines(answers ...string) []string {
	var typed []string
	for _, a := range answers {
		if a != "" {
			typed = append(typed, a)
		}
		typed = append(typed, enter)
	}
	return typed
}

func (b *bench) command(ctx context.Context, terminal bool, args ...string) error {
	root := newRoot(b.app, "", b.console(terminal))
	root.SetOut(&b.out)
	root.SetErr(&b.out)
	root.SetArgs(append([]string{"serve"}, args...))
	return root.ExecuteContext(ctx)
}

func (b *bench) preseed(t *testing.T, args ...string) string {
	t.Helper()
	ctx, stop := context.WithCancel(t.Context())
	done := make(chan error, 1)
	go func() { done <- b.command(ctx, true, args...) }()
	defer func() {
		stop()
		if err := <-done; err != nil {
			t.Error(err)
		}
	}()
	for start := time.Now(); time.Since(start) < 20*time.Second; time.Sleep(20 * time.Millisecond) {
		select {
		case err := <-done:
			done <- err
			t.Fatalf("stopped: %v\n%s", err, b.screen)
		default:
		}
		if !strings.Contains(b.out.String(), "press Ctrl-C to stop") {
			continue
		}
		response, err := http.Get("http://127.0.0.1:" + strconv.Itoa(b.port) + "/preseed.cfg")
		if err != nil {
			t.Fatal(err)
		}
		defer func() { _ = response.Body.Close() }()
		body, err := io.ReadAll(response.Body)
		if err != nil {
			t.Fatal(err)
		}
		return string(body)
	}
	t.Fatalf("never served:\n%s\n%s", b.screen, b.out.String())
	return ""
}

func TestTheServedPreseedHoldsThePasswordHashAndNeverThePassword(t *testing.T) {
	b := newBench(t)
	b.typed = lines("s3cret-pass", "s3cret-pass", "", "", "", "", "", "", "")
	got := b.preseed(t, "debian:13", "-i")
	for _, want := range []string{
		"passwd/user-password-crypted password $6$rounds=500000$",
		"netcfg/hostname string linux-machine\n", "passwd/username string ann\n", "passwd/user-fullname string Ann Lee\n",
		"ssh-ed25519 AAAAC3", "debian-installer/locale string en_US.UTF-8\n", "xkb-keymap select us\n", "time/zone string Indian/Mauritius\n",
	} {
		if !strings.Contains(got, want) {
			t.Errorf("missing %q in:\n%s", want, got)
		}
	}
	saved, err := os.ReadFile(b.saved.Path)
	if err != nil {
		t.Fatal(err)
	}
	for name, text := range map[string]string{"preseed": got, "output": b.out.String(), "screen": b.screen, "saved file": string(saved)} {
		if strings.Contains(text, "s3cret-pass") {
			t.Errorf("the password is in the %s:\n%s", name, text)
		}
	}
	if strings.Contains(string(saved), "$6$") || strings.Contains(string(saved), `"password`) {
		t.Errorf("saved file:\n%s", saved)
	}
	if !strings.Contains(b.out.String(), "warning: "+app.PasswordWarning) {
		t.Errorf("no warning:\n%s", b.out.String())
	}
}

func TestAPasswordMismatchSaysSoAndAsksAgain(t *testing.T) {
	b := newBench(t)
	b.typed = lines("first", "second", "third", "third")
	got := b.preseed(t, "debian:13", "--password", "--user", "ann")
	if !strings.Contains(b.screen, "Password: \nConfirm password: \nthe passwords do not match\nPassword: \nConfirm password: \n") {
		t.Fatalf("screen:\n%q", b.screen)
	}
	if !strings.Contains(got, "passwd/user-password-crypted") {
		t.Fatal(got)
	}
}

func TestPasswordAloneRefusesAnEmptyOne(t *testing.T) {
	b := newBench(t)
	b.typed = lines("", "s3cret", "s3cret")
	b.preseed(t, "debian:13", "--password", "--user", "ann")
	if !strings.Contains(b.screen, "the password is empty\nPassword: \n") {
		t.Fatalf("screen:\n%s", b.screen)
	}
}

func TestPasswordWithoutAUserIsRefusedBeforeAnyQuestion(t *testing.T) {
	b := newBench(t)
	err := b.command(t.Context(), true, "debian:13", "--password")
	if err == nil || !strings.Contains(err.Error(), "--user") || b.asked != 0 {
		t.Fatalf("asked %d, %v", b.asked, err)
	}
}

func TestCtrlCServesNothingPullsNothingAndSavesNothing(t *testing.T) {
	for name, typed := range map[string][]string{"at the password": {ctrlC}, "at the last question": append(lines("", "", "", "", "", "", ""), ctrlC)} {
		t.Run(name, func(t *testing.T) {
			b := newBench(t)
			b.typed = typed
			err := b.command(t.Context(), true, "debian:13", "-i")
			if !errors.Is(err, errCancelled) || b.out.String() != "" {
				t.Fatalf("error %v, output %q", err, b.out.String())
			}
			if cached, err := b.app.Cache.List(); err != nil || len(cached.Images) != 0 {
				t.Fatalf("cached %+v, %v", cached, err)
			}
			if _, err := os.Stat(b.saved.Path); !os.IsNotExist(err) {
				t.Fatalf("saved: %v", err)
			}
		})
	}
}

func TestFlagsSkipTheirQuestionsAndAreRememberedWithTheAnswers(t *testing.T) {
	b := newBench(t)
	b.typed = lines("", "", "", "", "")
	got := b.preseed(t, "debian:13", "-i", "--hostname", "box", "--user", "bob", "--timezone", "UTC")
	for _, skipped := range []string{"Host name", "User", "Time zone"} {
		if strings.Contains(b.screen, skipped) {
			t.Errorf("asked %s:\n%s", skipped, b.screen)
		}
	}
	saved, err := b.saved.Load()
	if err != nil || !strings.Contains(got, "username string bob") || *saved.Hostname != "box" || *saved.User != "bob" || *saved.Timezone != "UTC" {
		t.Fatalf("%+v, %v\n%s", saved, err, got)
	}
}

func TestWithoutAUserTheFullNameAndKeyAreNotAsked(t *testing.T) {
	b := newBench(t)
	b.typed = lines("", "", "-", "", "", "")
	got := b.preseed(t, "debian:13", "-i")
	if strings.Contains(b.screen, "Full name") || strings.Contains(b.screen, "SSH public key") || strings.Contains(got, "passwd/") {
		t.Fatalf("screen:\n%s\n%s", b.screen, got)
	}
}

func TestAPasswordMakesTheUserRequired(t *testing.T) {
	b := newBench(t)
	b.typed = lines("pw", "pw", "", "-", "bob", "", "", "", "", "")
	got := b.preseed(t, "debian:13", "-i")
	if !strings.Contains(b.screen, "a password needs a user name\nUser [ann]: bob\n") || !strings.Contains(got, "username string bob") {
		t.Fatalf("screen:\n%s", b.screen)
	}
}

func TestAnInvalidAnswerShowsWhyAndAsksThatQuestionAgain(t *testing.T) {
	b := newBench(t)
	b.typed = lines("", "a b", "box", "", "", "", "", "", "")
	got := b.preseed(t, "debian:13", "-i")
	if !strings.Contains(b.screen, "invalid hostname \"a b\"\nHost name [linux-machine]: box\n") || !strings.Contains(got, "hostname string box") {
		t.Fatalf("screen:\n%s", b.screen)
	}
}

func TestATypedKeyPathUnderHomeIsExpanded(t *testing.T) {
	b := newBench(t)
	b.facts.Home = filepath.Dir(b.facts.SSHKeyFile)
	b.facts.SSHKeyFile = ""
	b.typed = lines("", "", "", "", "~/id_ed25519.pub", "", "", "")
	if got := b.preseed(t, "debian:13", "-i"); !strings.Contains(got, "ssh-ed25519 AAAAC3") {
		t.Fatal(got)
	}
}

func TestTheNextRunOffersTheLastAnswersAndKeepsARefusalRefused(t *testing.T) {
	b := newBench(t)
	b.typed = lines("", "box", "bob", "-", "", "fr_FR.UTF-8", "fr", "-")
	b.preseed(t, "debian:13", "-i")
	b.out = output{}
	b.typed = lines("", "", "", "", "", "", "", "")
	got := b.preseed(t, "debian:13", "-i")
	for _, want := range []string{"Host name [box]: box", "User [bob]: bob", "\nFull name: \n", "Locale [fr_FR.UTF-8]", "Keyboard [fr]", "\nTime zone: \n"} {
		if !strings.Contains(b.screen, want) {
			t.Errorf("missing %q in:\n%s", want, b.screen)
		}
	}
	if strings.Contains(got, "fullname") || strings.Contains(got, "time/zone") {
		t.Errorf("a refused default came back:\n%s", got)
	}
}

func TestASavedKeyThatIsGoneGivesWayToThisComputers(t *testing.T) {
	b := newBench(t)
	gone, host := filepath.Join(t.TempDir(), "gone.pub"), "not valid"
	if err := b.saved.Save(answers.Saved{SSHKeyFile: &gone, Hostname: &host}); err != nil {
		t.Fatal(err)
	}
	b.typed = lines("", "", "", "", "", "", "", "")
	b.preseed(t, "debian:13", "-i")
	for _, want := range []string{"Host name [linux-machine]", "SSH public key [" + b.facts.SSHKeyFile + "]"} {
		if !strings.Contains(b.screen, want) {
			t.Errorf("missing %q in:\n%s", want, b.screen)
		}
	}
}

func TestABrokenSavedFileWarnsAndTheCommandStillServes(t *testing.T) {
	b := newBench(t)
	if err := os.MkdirAll(filepath.Dir(b.saved.Path), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(b.saved.Path, []byte("{"), 0o600); err != nil {
		t.Fatal(err)
	}
	b.typed = lines("", "", "", "", "", "", "", "")
	got := b.preseed(t, "debian:13", "-i")
	if strings.Count(b.out.String(), "warning: the saved answers could not be read") != 1 || !strings.Contains(got, "hostname string linux-machine") {
		t.Fatalf("%s\n%s", b.out.String(), got)
	}
}

func TestWithoutInteractiveTheSavedAnswersAreNeitherReadNorWritten(t *testing.T) {
	b := newBench(t)
	if err := os.MkdirAll(filepath.Dir(b.saved.Path), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(b.saved.Path, []byte("{"), 0o600); err != nil {
		t.Fatal(err)
	}
	got := b.preseed(t, "debian:13", "--hostname", "box")
	kept, err := os.ReadFile(b.saved.Path)
	if err != nil || string(kept) != "{" || strings.Contains(b.out.String(), "saved answers") || !strings.Contains(got, "hostname string box") {
		t.Fatalf("%q, %v\n%s", kept, err, b.out.String())
	}
}

func TestAnImageThatCannotBePrefilledAsksNothing(t *testing.T) {
	for _, flags := range [][]string{{"-i"}, {"--password", "--user", "ann"}} {
		b := newBench(t)
		err := b.command(t.Context(), true, append([]string{"alpine:latest"}, flags...)...)
		if err == nil || !strings.Contains(err.Error(), "prefill works only with Debian") || b.asked != 0 {
			t.Errorf("%v: asked %d, %v", flags, b.asked, err)
		}
	}
}

func TestAskingWithoutATerminalIsAnError(t *testing.T) {
	for _, flags := range [][]string{{"-i"}, {"--password", "--user", "ann"}} {
		b := newBench(t)
		err := b.command(t.Context(), false, append([]string{"debian:13"}, flags...)...)
		if err == nil || !strings.Contains(err.Error(), "need a terminal") || b.asked != 0 {
			t.Errorf("%v: asked %d, %v", flags, b.asked, err)
		}
	}
}

func TestAControlCharacterInThePasswordIsRefused(t *testing.T) {
	b := newBench(t)
	b.typed = append([]string{"ab\x1bc"}, lines("s3cret", "s3cret")...)
	b.preseed(t, "debian:13", "--password", "--user", "ann")
	if !strings.Contains(b.screen, "must not contain control characters") {
		t.Fatal(b.screen)
	}
}

func pipedKey(t *testing.T, content string) string {
	t.Helper()
	read, write, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = read.Close() })
	if _, err := write.WriteString(content); err != nil {
		t.Fatal(err)
	}
	if err := write.Close(); err != nil {
		t.Fatal(err)
	}
	return fmt.Sprintf("/dev/fd/%d", read.Fd())
}

func TestAKeyThatCanBeReadOnlyOnceIsServed(t *testing.T) {
	const key = "ssh-ed25519 AAAAC3NzaC1lZDI1NTE5AAAAIGx5 ann@agent\n"
	for name, c := range map[string]struct{ flags, typed []string }{
		"flags only":  {flags: []string{"--user", "ann"}},
		"password":    {flags: []string{"--user", "ann", "--password"}, typed: lines("pw", "pw")},
		"interactive": {flags: []string{"-i"}, typed: lines("", "", "", "", "", "", "")},
	} {
		t.Run(name, func(t *testing.T) {
			b := newBench(t)
			b.typed = c.typed
			got := b.preseed(t, append([]string{"debian:13", "--ssh-key", pipedKey(t, key)}, c.flags...)...)
			if !strings.Contains(got, "echo 'ssh-ed25519 AAAAC3NzaC1lZDI1NTE5AAAAIGx5'") {
				t.Fatal(got)
			}
			if saved, err := b.saved.Load(); err != nil || saved.SSHKeyFile != nil {
				t.Fatalf("a pipe was remembered: %v", err)
			}
		})
	}
}

func TestAnEmptyKeyFileIsRefused(t *testing.T) {
	b := newBench(t)
	ctx, stop := context.WithTimeout(t.Context(), 10*time.Second)
	defer stop()
	err := b.command(ctx, true, "debian:13", "--user", "ann", "--ssh-key", pipedKey(t, ""))
	if err == nil || !strings.Contains(err.Error(), "is empty") || b.out.String() != "" {
		t.Fatalf("error %v, output %q", err, b.out.String())
	}
}
