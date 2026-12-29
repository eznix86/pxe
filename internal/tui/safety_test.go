package tui

import (
	"context"
	"errors"
	"io"
	"net/netip"
	"strings"
	"testing"
	"time"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"
	"github.com/muesli/termenv"

	"github.com/eznix86/pxe/internal/app"
	"github.com/eznix86/pxe/internal/cache"
	"github.com/eznix86/pxe/internal/event"
	"github.com/eznix86/pxe/internal/source"
)

const (
	trixie   = "debian:13"
	bookworm = "debian:12"
)

func two(t *testing.T) (Model, *fakeBackend) {
	t.Helper()
	m, b := setup(true)
	b.images = append(b.images, app.Image{Ref: bookworm, Provider: "Debian", Version: "12", Cached: true, Prefill: true, InitrdName: "installer"})
	m, _ = deliver(m, imagesMsg{catalogue: app.Catalogue{Images: b.images}})
	return m, b
}

func settle(m Model, cmd tea.Cmd) Model {
	if cmd == nil {
		return m
	}
	switch msg := cmd().(type) {
	case tea.BatchMsg:
		for _, c := range msg {
			m = settle(m, c)
		}
	case servedMsg, imagesMsg, refreshedMsg:
		var next tea.Cmd
		m, next = deliver(m, msg)
		if _, served := msg.(refreshedMsg); served {
			return settle(m, next)
		}
	}
	return m
}

func pulledNow(m Model, ref string) Model {
	m, cmd := deliver(m, pullDoneMsg{ref: ref})
	return settle(m, cmd)
}

func downloading(m Model, machines int) Model {
	for i := range machines {
		ip := netip.AddrFrom4([4]byte{10, 0, 0, byte(i + 1)})
		m, _ = deliver(m, eventMsg{m.server.id, event.BootOffered{MAC: "aa:" + ip.String(), IP: ip, Arch: source.ArchBIOS}})
		m, _ = deliver(m, eventMsg{m.server.id, event.TransferStarted{ID: uint64(i + 1), IP: ip, Role: event.RoleInitrd, Total: 100, Started: time.Unix(1, 0)}})
	}
	return m
}

func servedRef(m Model) string {
	if m.server == nil {
		return ""
	}
	return m.server.ref
}

func TestOnlyTheLastEnterIsServedWhenItsPullEnds(t *testing.T) {
	m, b := two(t)
	m, _ = press(m, "enter", "down", "enter")
	m = pulledNow(m, trixie)
	if len(b.served) != 0 {
		t.Fatalf("served %q for the first enter", b.refs)
	}
	m = pulledNow(m, bookworm)
	if servedRef(m) != bookworm || len(b.served) != 1 {
		t.Fatalf("serving %q after %q", servedRef(m), b.refs)
	}
}

func TestALiveServerIsReplacedOnlyAfterAYes(t *testing.T) {
	m, b := two(t)
	m = serveCached(m)
	live := b.session
	m, cmd := press(m, "down", "enter")
	if cmd != nil || live.closed || !strings.Contains(m.View(), "replace debian:13 with debian:12? y/n") {
		t.Fatalf("closed %v\n%s", live.closed, m.View())
	}
	m, _ = press(m, "n")
	if live.closed || servedRef(m) != trixie || len(m.pulls) != 0 {
		t.Fatal("replaced after n")
	}
	m, _ = press(m, "enter", "y")
	if live.closed {
		t.Fatal("stopped before the new image was ready")
	}
	m = pulledNow(m, bookworm)
	if !live.closed || servedRef(m) != bookworm {
		t.Fatalf("serving %q", servedRef(m))
	}
}

func TestAServerStartedAfterTheEnterIsNotReplacedByThePull(t *testing.T) {
	m, b := two(t)
	m, _ = press(m, "enter")
	m.server = &serving{id: 99, ref: bookworm, image: b.images[1], session: b.session}
	m = pulledNow(m, trixie)
	if servedRef(m) != bookworm || b.session.closed || !strings.Contains(m.View(), "debian:13 is ready: press enter") {
		t.Fatalf("serving %q\n%s", servedRef(m), m.View())
	}
}

func TestTheOldServerRunsAgainWhenTheNewImageCannotBeServed(t *testing.T) {
	m, b := two(t)
	m = serveCached(m)
	b.fails = map[string]error{bookworm: errors.New("port taken")}
	m, _ = press(m, "down", "enter", "y")
	m = pulledNow(m, bookworm)
	if servedRef(m) != trixie || b.session.closed || !strings.Contains(m.View(), "could not serve debian:12: port taken") {
		t.Fatalf("serving %q\n%s", servedRef(m), m.View())
	}
}

func TestWhileAMachineDownloadsStoppingAsksFirstAndASecondCtrlCQuits(t *testing.T) {
	for key, question := range map[string]string{
		"enter":  "stop serving debian:13? 2 machines are downloading from it. y/n",
		"q":      "quit and stop serving debian:13? 2 machines are downloading from it. y/n",
		"ctrl+c": "quit and stop serving debian:13? 2 machines are downloading from it. y/n",
	} {
		m, b := setup(true)
		m = downloading(serveCached(m), 2)
		msg := tea.KeyMsg{Type: tea.KeyCtrlC}
		var cmd tea.Cmd
		if key == "ctrl+c" {
			m, cmd = deliver(m, msg)
		} else {
			m, cmd = press(m, key)
		}
		flat := strings.Join(strings.Fields(m.View()), " ")
		if cmd != nil || b.session.closed || !strings.Contains(flat, question) {
			t.Fatalf("%s: closed %v\n%s", key, b.session.closed, m.View())
		}
		no, _ := press(m, "n")
		if b.session.closed || no.server == nil {
			t.Fatalf("%s: n stopped it", key)
		}
		if key == "ctrl+c" {
			_, cmd = deliver(m, msg)
			if cmd == nil || cmd() != (tea.QuitMsg{}) {
				t.Fatal("the second ctrl+c did not quit")
			}
		} else {
			press(m, "y")
		}
		if !b.session.closed {
			t.Fatalf("%s: still serving after yes", key)
		}
	}
}

func TestARefreshKeepsTheRowsThatArePulledOrServed(t *testing.T) {
	m, b := two(t)
	m = serveCached(m)
	m, _ = press(m, "down", "p")
	b.images[1].Cached = false
	m, _ = press(m, "p")
	m.pulls[bookworm] = pulling{cancel: func() {}}
	m, _ = deliver(m, imagesMsg{catalogue: app.Catalogue{Images: []app.Image{{Ref: "fedora:45", Provider: "Fedora", Version: "45"}}}})
	got := shown(m)
	if len(got) != 3 || servedRef(m) != trixie || m.selected != bookworm {
		t.Fatalf("%q, selected %s", got, m.selected)
	}
}

func TestAfterAServerFailureTheTitleStopsSayingServingAndTheErrorStays(t *testing.T) {
	m, b := setup(true)
	m = serveCached(m)
	m, _ = deliver(m, eventMsg{m.server.id, event.ServerFailed{Reason: "network is down"}})
	m, _ = press(m, "i", "r")
	m, _ = deliver(m, refreshedMsg{})
	view := m.View()
	if strings.Contains(view, "serving debian:13") || !strings.Contains(view, "server error: network is down") || !b.session.closed {
		t.Fatal(view)
	}
	m, _ = press(m, "enter")
	if strings.Contains(m.View(), "network is down") {
		t.Fatal(m.View())
	}
}

func TestARefreshEndsTheCheckingNoticeAndSaysWhatWasFound(t *testing.T) {
	for added, want := range map[int]string{0: "no new versions", 1: "1 new version", 2: "2 new versions"} {
		m, b := setup(true)
		m, _ = deliver(m, refreshedMsg{})
		b.added = added
		m, cmd := press(m, "r")
		m = settle(m, cmd)
		if view := m.View(); strings.Contains(view, "checking for new versions") || !strings.Contains(view, want) {
			t.Errorf("%d:\n%s", added, view)
		}
	}
}

func TestAStatusFromOutsideCannotMoveTheCursor(t *testing.T) {
	m, _ := setup(true)
	m, _ = deliver(m, refreshedMsg{problems: []string{"bad \x1b[2J\x07 name"}})
	if view := m.View(); strings.Contains(view, "\x1b[2J") || strings.Contains(view, "\x07") || !strings.Contains(view, "bad [2J name") {
		t.Fatalf("%q", view)
	}
}

func TestTheFilterAndTheFormTakeOnlyPrintableText(t *testing.T) {
	paste := tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune("a\x1b\x00b\n"), Paste: true}
	m, _ := setup(true)
	filtered, _ := press(m, "/")
	filtered, _ = deliver(filtered, paste)
	if filtered.filter != "ab" {
		t.Fatalf("filter %q", filtered.filter)
	}
	filled, _ := press(m, "e")
	filled, _ = deliver(filled, paste)
	if got := filled.mode.(form).inputs[0].Value(); got != "ab" {
		t.Fatalf("field %q", got)
	}
}

type endlessBackend struct{ *fakeBackend }

func (b endlessBackend) Pull(ctx context.Context, _ string, _ cache.Progress) (app.PullResult, error) {
	<-ctx.Done()
	return app.PullResult{}, ctx.Err()
}

func TestXCancelsTheSelectedPullAndIsListedOnlyThen(t *testing.T) {
	m, b := setup(false)
	m.backend = endlessBackend{b}
	if strings.Contains(m.View(), "cancel pull") {
		t.Fatal(m.View())
	}
	m, cmd := press(m, "enter")
	if !strings.Contains(m.View(), "x cancel pull") {
		t.Fatal(m.View())
	}
	m, _ = press(m, "x")
	m, _ = deliver(m, cmd())
	if len(m.pulls) != 0 || len(b.served) != 0 || !strings.Contains(m.View(), "cancelled the pull of debian:13") {
		t.Fatal(m.View())
	}
}

func TestALargePullShowsItsWholeSizeAndSpeed(t *testing.T) {
	m, _ := setup(false)
	m, _ = press(m, "p")
	start := time.Unix(100, 0)
	m, _ = deliver(m, pullProgressMsg{"debian:13", 998_900_000, 999_900_000, start})
	m, _ = deliver(m, pullProgressMsg{"debian:13", 999_800_000, 999_900_000, start.Add(time.Second)})
	view := m.View()
	for _, want := range []string{"999.8 of 999.9 MB", "900 kB/s"} {
		if !strings.Contains(view, want) {
			t.Errorf("missing %q:\n%s", want, view)
		}
	}
	m, _ = deliver(m, pullProgressMsg{"debian:13", 999_900_000, 999_900_000, start.Add(2 * time.Second)})
	if !strings.Contains(m.View(), "999.9 of 999.9 MB") {
		t.Fatal(m.View())
	}
}

func TestNoColorLeavesNoEscapeAndKeepsTheMarks(t *testing.T) {
	renderer := lipgloss.DefaultRenderer()
	output, profile := renderer.Output(), renderer.ColorProfile()
	t.Cleanup(func() { renderer.SetOutput(output); renderer.SetColorProfile(profile) })
	view := func(env map[string]string) string {
		terminal := termenv.NewOutput(io.Discard, termenv.WithTTY(true), termenv.WithEnvironment(environment(env)))
		renderer.SetOutput(terminal)
		renderer.SetColorProfile(terminal.EnvColorProfile())
		m, _ := setup(true)
		return serveCached(m).View()
	}
	if coloured := view(map[string]string{"TERM": "xterm-256color"}); !strings.Contains(coloured, "\x1b[") {
		t.Fatalf("%q", coloured)
	}
	plain := view(map[string]string{"TERM": "xterm-256color", "NO_COLOR": "1"})
	if strings.Contains(plain, "\x1b") || !strings.Contains(plain, "› 13") || !strings.Contains(plain, "cached") {
		t.Fatalf("%q", plain)
	}
}

type environment map[string]string

func (e environment) Getenv(key string) string { return e[key] }

func (e environment) Environ() []string {
	var out []string
	for k, v := range e {
		out = append(out, k+"="+v)
	}
	return out
}
