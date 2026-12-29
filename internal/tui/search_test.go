package tui

import (
	"context"
	"net/netip"
	"slices"
	"strings"
	"testing"
	"time"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"

	"github.com/eznix86/pxe/internal/app"
	"github.com/eznix86/pxe/internal/event"
	"github.com/eznix86/pxe/internal/source"
)

func image(provider, version string, cached bool, notes ...string) app.Image {
	ref := strings.ToLower(strings.Fields(provider)[0]) + ":" + version
	return app.Image{Ref: ref, Provider: provider, Version: version, Cached: cached, Notes: notes, InitrdName: "installer"}
}

func some() []app.Image {
	return []app.Image{
		image("Fedora", "44", false), image("Fedora", "45", false),
		image("Ubuntu Server", "24.04", false, "whole ISO goes into RAM"), image("Ubuntu Server", "26.04", false),
		image("Debian", "13", false), image("Rocky Linux", "9", true),
	}
}

func listed(t *testing.T, images []app.Image) Model {
	t.Helper()
	_, b := setup(false)
	m, _ := deliver(New(context.Background(), b), imagesMsg{catalogue: app.Catalogue{Images: images}})
	return m
}

func shown(m Model) []string {
	var out []string
	for _, i := range m.visible() {
		out = append(out, i.Ref)
	}
	return out
}

func TestProvidersWithCachedImagesComeFirstThenByNameAndNewestVersionFirst(t *testing.T) {
	got := shown(listed(t, some()))
	want := []string{"rocky:9", "debian:13", "fedora:45", "fedora:44", "ubuntu:26.04", "ubuntu:24.04"}
	if !slices.Equal(got, want) {
		t.Fatal(got)
	}
}

func TestTheFilterMatchesEveryWordAndForgivesSmallTyposOnlyWhenNothingIsExact(t *testing.T) {
	for query, want := range map[string][]string{
		"ubu":       {"ubuntu:26.04", "ubuntu:24.04"},
		"ubu 24":    {"ubuntu:24.04"},
		"ram":       {"ubuntu:24.04"},
		"cached":    {"rocky:9"},
		"fedroa":    {"fedora:45", "fedora:44"},
		"debain":    {"debian:13"},
		"rocky:9":   {"rocky:9"},
		"ubuntu 25": nil,
		"zzzz":      nil,
	} {
		m, _ := press(listed(t, some()), "/")
		m, _ = press(m, query)
		if got := shown(m); !slices.Equal(got, want) {
			t.Errorf("%q: %q", query, got)
		}
	}
}

func TestWhileTheFilterHasFocusLettersAreTextAndArrowsStillMove(t *testing.T) {
	m := listed(t, some())
	m, _ = press(m, "/", "d", "e")
	if m.filter != "de" {
		t.Fatalf("filter %q, mode %T", m.filter, m.mode)
	}
	m, _ = press(m, "backspace", "backspace", "ub", "down")
	if m.selected != "ubuntu:24.04" {
		t.Fatal(m.selected)
	}
	m, cmd := press(m, "p", "q")
	if m.filter != "ubpq" || cmd != nil || !strings.Contains(m.View(), "no match") {
		t.Fatalf("%q\n%s", m.filter, m.View())
	}
}

func TestEnterKeepsTheFilterAndEscClearsIt(t *testing.T) {
	m, _ := press(listed(t, some()), "/", "ubu")
	m, cmd := press(m, "enter")
	if m.filter != "ubu" || cmd != nil || len(shown(m)) != 2 {
		t.Fatal(m.filter, shown(m))
	}
	m, _ = press(m, "j")
	if m.filter != "ubu" || m.selected != "ubuntu:24.04" {
		t.Fatal(m.filter, m.selected)
	}
	m, _ = press(m, "/", "esc")
	if m.filter != "" || len(shown(m)) != 6 || m.selected != "ubuntu:24.04" {
		t.Fatal(m.filter, m.selected)
	}
}

func TestLettersThatArriveTogetherAreStillSeparateCommands(t *testing.T) {
	m, _ := press(listed(t, some()), "jj")
	if m.selected != "fedora:45" {
		t.Fatal(m.selected)
	}
}

func TestTheSelectionStaysOnItsImageWhenTheListIsRefreshed(t *testing.T) {
	m, _ := press(listed(t, some()), "j", "j")
	images := append(some(), image("AlmaLinux", "10", true), image("Fedora", "46", false))
	m, _ = deliver(m, imagesMsg{catalogue: app.Catalogue{Images: images}})
	if m.selected != "fedora:45" || !strings.Contains(m.View(), "› 45") {
		t.Fatalf("%s\n%s", m.selected, m.View())
	}
}

func TestRAsksForNewVersionsAndShowsWhichProviderFailed(t *testing.T) {
	m, b := setup(true)
	m, _ = deliver(m, refreshedMsg{})
	b.problems = []string{"Fedora: could not check for new versions, showing the last known list"}
	m, cmd := press(m, "r")
	m, _ = deliver(m, cmd())
	if !strings.Contains(m.View(), "could not check") {
		t.Fatal(m.View())
	}
}

func TestALateVersionWarningIsShownNextToTheStoppedMessage(t *testing.T) {
	m, _ := setup(true)
	m, _ = press(serveCached(m), "enter")
	m, cmd := deliver(m, refreshedMsg{problems: []string{"Fedora: could not check for new versions"}})
	m = settle(m, cmd)
	view := strings.Join(strings.Fields(m.View()), " ")
	for _, want := range []string{"stopped debian:13", "Fedora: could not check for new versions"} {
		if !strings.Contains(view, want) {
			t.Errorf("%q is missing:\n%s", want, view)
		}
	}
}

func TestNoLineIsWiderThanTheWindowAndTheSelectionKeysAndActiveRowStayVisible(t *testing.T) {
	m, b := setup(true)
	b.warning = "no checksum is published for this image and the cached copy is used because the server did not answer in time"
	m = serveCached(m)
	start := time.Unix(100, 0)
	for i, mac := range []string{"aa:aa:aa:aa:aa:01", "aa:aa:aa:aa:aa:02", "aa:aa:aa:aa:aa:03"} {
		ip := netip.AddrFrom4([4]byte{192, 168, 100, byte(101 + i)})
		m, _ = deliver(m, eventMsg{m.server.id, event.BootOffered{MAC: mac, IP: ip, Arch: source.ArchBIOS}})
	}
	m, _ = deliver(m, eventMsg{m.server.id, event.TransferStarted{ID: 7, IP: netip.MustParseAddr("192.168.100.101"), Role: event.RoleInitrd, Total: 40_800_000, Started: start}})
	m, _ = deliver(m, eventMsg{m.server.id, event.TransferProgress{ID: 7, Done: 6_936_000, At: start.Add(20 * time.Second)}})
	for _, size := range [][2]int{{80, 24}, {120, 35}, {60, 20}, {40, 24}} {
		m, _ = deliver(m, tea.WindowSizeMsg{Width: size[0], Height: size[1]})
		view := m.View()
		if lipgloss.Width(view) > size[0] || lipgloss.Height(view) > size[1] {
			t.Errorf("%v: view is %dx%d:\n%s", size, lipgloss.Width(view), lipgloss.Height(view), view)
		}
		flat := strings.Join(strings.Fields(view), " ")
		for _, want := range []string{"› 13", "17%", "q quit", "did not answer in time"} {
			if size[0] < 60 && want == "did not answer in time" {
				continue
			}
			if !strings.Contains(flat, want) {
				t.Errorf("%v: missing %q in:\n%s", size, want, view)
			}
		}
	}
}

func TestARowWithoutNewBytesSaysSoInsteadOfKeepingItsSpeed(t *testing.T) {
	m, _ := setup(true)
	m = serveCached(m)
	start := time.Unix(100, 0)
	ip := netip.MustParseAddr("192.0.2.49")
	send := func(e event.Event) { m, _ = deliver(m, eventMsg{m.server.id, e}) }
	send(event.TransferStarted{ID: 1, IP: ip, Role: event.RoleInitrd, Total: 40_800_000, Started: start})
	for i := 1; i <= 20; i++ {
		send(event.TransferProgress{ID: 1, Done: int64(i) * 340_000, At: start.Add(time.Duration(i) * time.Second)})
	}
	send(event.TransferProgress{ID: 1, Done: 6_800_000, At: start.Add(24 * time.Second)})
	m, _ = deliver(m, tickMsg(start.Add(24*time.Second)))
	if view := m.View(); strings.Contains(view, "no data") {
		t.Fatal(view)
	}
	m, _ = deliver(m, tickMsg(start.Add(32*time.Second)))
	if view := m.View(); !strings.Contains(view, "no data for 12s") || strings.Contains(view, "kB/s") {
		t.Fatal(view)
	}
}

func TestAPullWithoutNewBytesSaysSo(t *testing.T) {
	m, _ := setup(false)
	m, _ = press(m, "p")
	start := time.Unix(100, 0)
	m, _ = deliver(m, pullProgressMsg{"debian:13", 1_000_000, 4_000_000, start})
	m, _ = deliver(m, pullProgressMsg{"debian:13", 2_000_000, 4_000_000, start.Add(time.Second)})
	if view := m.View(); !strings.Contains(view, "█") || !strings.Contains(view, "1.0 MB/s") {
		t.Fatal(view)
	}
	m, _ = deliver(m, tickMsg(start.Add(8*time.Second)))
	if view := m.View(); !strings.Contains(view, "no data for 7s") || strings.Contains(view, "MB/s") {
		t.Fatal(view)
	}
}

type valueSession struct {
	*fakeSession
	release func()
}

type valueBackend struct{ *fakeBackend }

func (b valueBackend) Serve(context.Context, string, app.ServeOptions) (app.Session, error) {
	return valueSession{fakeSession: b.session, release: func() {}}, nil
}

func TestAnEventFromASessionThatCannotBeComparedDoesNotCrash(t *testing.T) {
	m, b := setup(true)
	m.backend = valueBackend{b}
	m = serveCached(m)
	m, _ = deliver(m, eventMsg{m.server.id, event.BootOffered{MAC: "aa", Arch: source.ArchBIOS}})
	if !strings.Contains(m.View(), "aa") {
		t.Fatal(m.View())
	}
}
