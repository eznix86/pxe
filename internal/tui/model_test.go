package tui

import (
	"context"
	"net/netip"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"

	"github.com/eznix86/pxe/internal/app"
	"github.com/eznix86/pxe/internal/cache"
	"github.com/eznix86/pxe/internal/event"
	"github.com/eznix86/pxe/internal/netif"
	"github.com/eznix86/pxe/internal/source"
)

type fakeSession struct {
	events chan event.Event
	closed bool
}

func (s *fakeSession) Events() <-chan event.Event { return s.events }
func (s *fakeSession) Address() netip.Addr        { return netip.MustParseAddr("192.0.2.58") }
func (s *fakeSession) Close() {
	if !s.closed {
		s.closed = true
		close(s.events)
	}
}

type fakeBackend struct {
	images   []app.Image
	pulled   []string
	removed  []string
	served   []app.ServeOptions
	warning  string
	problems []string
	added    int
	fails    map[string]error
	refs     []string
	mu       sync.Mutex
	session  *fakeSession
}

func (b *fakeBackend) Images(context.Context) (app.Catalogue, error) {
	return app.Catalogue{Images: b.images}, nil
}

func (b *fakeBackend) Refresh(context.Context, bool) (int, []string, error) {
	return b.added, b.problems, nil
}

func (b *fakeBackend) Interfaces() ([]netif.Interface, error) {
	return []netif.Interface{{Name: "en0", IP: netip.MustParseAddr("192.168.1.5")}}, nil
}

func (b *fakeBackend) Pull(_ context.Context, ref string, progress cache.Progress) (app.PullResult, error) {
	if !b.images[0].Cached {
		progress(50, 100)
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	b.pulled = append(b.pulled, ref)
	return app.PullResult{Warning: b.warning}, nil
}

func (b *fakeBackend) Remove(ref string) error {
	b.removed = append(b.removed, ref)
	return nil
}

func (b *fakeBackend) Serve(_ context.Context, ref string, o app.ServeOptions) (app.Session, error) {
	b.served = append(b.served, o)
	b.refs = append(b.refs, ref)
	if err := b.fails[ref]; err != nil {
		return nil, err
	}
	if b.session.closed {
		b.session = &fakeSession{events: make(chan event.Event, 16)}
	}
	return b.session, nil
}

func setup(cached bool) (Model, *fakeBackend) {
	b := &fakeBackend{
		images:  []app.Image{{Ref: "debian:13", Provider: "Debian", Version: "13", Size: 54_000_000, Cached: cached, Prefill: true, InitrdName: "installer"}},
		session: &fakeSession{events: make(chan event.Event, 16)},
	}
	m, _ := New(context.Background(), b).Update(imagesMsg{catalogue: app.Catalogue{Images: b.images}})
	return m.(Model), b
}

func serveCached(m Model) Model {
	m, cmd := press(m, "enter")
	m, cmd = deliver(m, cmd())
	batch := cmd().(tea.BatchMsg)
	m, _ = deliver(m, batch[len(batch)-1]())
	return m
}

func press(m Model, keys ...string) (Model, tea.Cmd) {
	var cmd tea.Cmd
	for _, k := range keys {
		msg := tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune(k)}
		for _, special := range []tea.KeyType{tea.KeyEnter, tea.KeyEsc, tea.KeyTab, tea.KeyUp, tea.KeyDown, tea.KeyBackspace} {
			if (tea.KeyMsg{Type: special}).String() == k {
				msg = tea.KeyMsg{Type: special}
			}
		}
		var next tea.Model
		next, cmd = m.Update(msg)
		m = next.(Model)
	}
	return m, cmd
}

func deliver(m Model, msg tea.Msg) (Model, tea.Cmd) {
	next, cmd := m.Update(msg)
	return next.(Model), cmd
}

func TestEnterServesACachedImageAndEnterAgainStopsIt(t *testing.T) {
	m, b := setup(true)
	m = serveCached(m)
	if !strings.Contains(m.View(), "serving debian:13 on 192.0.2.58") {
		t.Fatal(m.View())
	}
	m, _ = press(m, "enter")
	if !b.session.closed || strings.Contains(m.View(), "192.0.2.58") {
		t.Fatal("still serving")
	}
}

func TestEnterOnAnImageThatIsNotCachedPullsItThenServes(t *testing.T) {
	m, b := setup(false)
	m, cmd := press(m, "enter")
	progress := cmd()
	m, cmd = deliver(m, progress)
	if !strings.Contains(m.View(), "50%") {
		t.Fatalf("no progress:\n%s", m.View())
	}
	m, cmd = deliver(m, cmd())
	if len(b.pulled) != 1 || m.starting != "debian:13" || cmd == nil {
		t.Fatalf("pulled %v, starting %q", b.pulled, m.starting)
	}
}

func TestPPullsWithoutServing(t *testing.T) {
	m, b := setup(false)
	m, cmd := press(m, "p")
	m, cmd = deliver(m, cmd())
	m, _ = deliver(m, cmd())
	if len(b.pulled) != 1 || m.starting != "" {
		t.Fatalf("pulled %v, starting %q", b.pulled, m.starting)
	}
}

func TestDeleteAsksForConfirmationFirst(t *testing.T) {
	m, b := setup(true)
	m, _ = press(m, "d")
	if !strings.Contains(m.View(), "delete debian:13 from the cache? y/n") || len(b.removed) != 0 {
		t.Fatal(m.View())
	}
	m, _ = press(m, "n")
	if len(b.removed) != 0 {
		t.Fatal("deleted after n")
	}
	_, _ = press(m, "d", "y")
	if len(b.removed) != 1 {
		t.Fatal("not deleted after y")
	}
}

func TestPrefillFormRejectsBadValuesAndPassesGoodOnesToTheServer(t *testing.T) {
	m, b := setup(true)
	m, _ = press(m, "e", "a b", "enter")
	if !strings.Contains(m.View(), "invalid hostname") {
		t.Fatal(m.View())
	}
	m, _ = press(m, "esc", "e", "box", "enter")
	serveCached(m)
	if len(b.served) != 1 || b.served[0].Prefill.Empty() {
		t.Fatalf("served %+v", b.served)
	}
}

func TestTheChosenInterfaceAndAStaleImageWarningFollowTheServe(t *testing.T) {
	m, b := setup(true)
	b.warning = "using the cached copy"
	m, _ = press(m, "i")
	m = serveCached(m)
	if len(b.pulled) != 1 || len(b.served) != 1 || b.served[0].Interface != "en0" || !strings.Contains(m.View(), "warning: using the cached copy") {
		t.Fatalf("pulled %v, served %+v\n%s", b.pulled, b.served, m.View())
	}
}

func TestQuitStopsTheServer(t *testing.T) {
	m, b := setup(true)
	m = serveCached(m)
	_, cmd := press(m, "q")
	if !b.session.closed || cmd() != (tea.QuitMsg{}) {
		t.Fatal("server still running")
	}
}

func TestTreeShowsProgressAndFitsAnEightyByTwentyFourTerminal(t *testing.T) {
	m, _ := setup(true)
	m = serveCached(m)
	ip := netip.MustParseAddr("192.0.2.56")
	start := time.Unix(0, 0)
	send := func(e event.Event) { m, _ = deliver(m, eventMsg{m.server.id, e}) }
	send(event.BootOffered{MAC: "00:00:5e:00:53:09", IP: ip, Arch: source.ArchUEFI64})
	send(event.TransferStarted{ID: 1, IP: ip, Role: event.RoleInitrd, Total: 40_800_000, Started: start})
	send(event.TransferProgress{ID: 1, Done: 29_000_000, At: start.Add(20 * time.Second)})
	view := m.View()
	for _, want := range []string{"00:00:5e:00:53:09  192.0.2.56  UEFI", "████████░░░░  71%", "29.0 of 40.8 MB  1.4 MB/s  8s left", "installer sent", "q quit"} {
		if !strings.Contains(view, want) {
			t.Errorf("missing %q in:\n%s", want, view)
		}
	}
	send(event.TransferFinished{ID: 1, At: start.Add(30 * time.Second)})
	if !strings.Contains(m.View(), "installer sent, look at the machine's") {
		t.Error(m.View())
	}
	for i := range 5 {
		send(event.MachineSeen{MAC: strings.Repeat("a", 16) + string(rune('0'+i)), Arch: source.ArchBIOS})
	}
	for _, size := range [][2]int{{80, 24}, {40, 10}, {200, 60}} {
		m, _ = deliver(m, tea.WindowSizeMsg{Width: size[0], Height: size[1]})
		for _, screen := range []string{m.View(), func() string { f, _ := press(m, "e"); return f.View() }()} {
			if lipgloss.Width(screen) > size[0] || lipgloss.Height(screen) > size[1] {
				t.Errorf("%v: view is %dx%d:\n%s", size, lipgloss.Width(screen), lipgloss.Height(screen), screen)
			}
		}
	}
}

type unverifiedBackend struct{ *fakeBackend }

func (b unverifiedBackend) Pull(context.Context, string, cache.Progress) (app.PullResult, error) {
	return app.PullResult{Notices: []string{"a long sentence about a checksum"}}, nil
}

func TestTheUnverifiedNoticeFitsEightyColumnsAfterPullAndStaysWhileServing(t *testing.T) {
	m, b := setup(false)
	b.images[0].Ref, b.images[0].Provider, b.images[0].Version = "opensuse:tumbleweed", "openSUSE", "tumbleweed"
	m, _ = deliver(m, imagesMsg{catalogue: app.Catalogue{Images: b.images}})
	m.backend = unverifiedBackend{b}
	want := "opensuse:tumbleweed: " + app.Unverified
	pulled, cmd := press(m, "p")
	pulled, _ = deliver(pulled, cmd())
	if !strings.Contains(pulled.View(), want) || lipgloss.Height(pulled.View()) > 24 {
		t.Fatalf("after p:\n%s", pulled.View())
	}
	served, cmd := press(m, "enter")
	served, cmd = deliver(served, cmd())
	for _, next := range cmd().(tea.BatchMsg) {
		served, _ = deliver(served, next())
	}
	if view := served.View(); !strings.Contains(view, "serving opensuse:tumbleweed on") || !strings.Contains(view, want) {
		t.Fatalf("while serving:\n%s", view)
	}
}

func catalogue(t *testing.T) []app.Image {
	t.Helper()
	got, err := app.App{Cache: cache.New(t.TempDir()), Sources: source.Official()}.Images(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	return got.Images
}

func TestEveryImageIsReachableWithItsNoteAtEightyByTwentyFourAndSmaller(t *testing.T) {
	images := catalogue(t)
	for _, size := range [][2]int{{80, 24}, {80, 12}, {60, 20}} {
		m, _ := setup(false)
		m, _ = deliver(m, tea.WindowSizeMsg{Width: size[0], Height: size[1]})
		m, _ = deliver(m, imagesMsg{catalogue: app.Catalogue{Images: images}})
		for range images {
			m, _ = press(m, "up")
		}
		for _, image := range app.Grouped(images) {
			view := m.View()
			if !strings.Contains(view, "› "+image.Label()) || !strings.Contains(view, image.Ref) || lipgloss.Width(view) > size[0] || lipgloss.Height(view) > size[1] {
				t.Errorf("%v: %s is not on screen:\n%s", size, image.Ref, view)
			}
			for _, note := range image.Notes {
				if !strings.Contains(view, note) {
					t.Errorf("%v: %s lacks %q:\n%s", size, image.Ref, note, view)
				}
			}
			m, _ = press(m, "j")
		}
	}
}

func TestEnterWithPrefillOnAnImageThatCannotTakeItNeitherPullsNorServes(t *testing.T) {
	m, b := setup(true)
	m, _ = deliver(m, imagesMsg{catalogue: app.Catalogue{Images: []app.Image{{Ref: "fedora:45", Cached: true}}}})
	m, _ = press(m, "e", "box", "enter")
	m, cmd := press(m, "enter")
	if cmd != nil || len(b.pulled)+len(b.served) != 0 || !strings.Contains(m.View(), "prefill is Debian only") {
		t.Fatalf("pulled %v, served %v\n%s", b.pulled, b.served, m.View())
	}
}

func TestAnAlpineMachineIsSentToItsScreenOnlyAfterTheModloop(t *testing.T) {
	m, b := setup(true)
	images := catalogue(t)
	alpine := images[slices.IndexFunc(images, func(i app.Image) bool { return i.Ref == "alpine:latest" })]
	alpine.Cached = true
	b.images = []app.Image{alpine}
	m, _ = deliver(m, imagesMsg{catalogue: app.Catalogue{Images: b.images}})
	m = serveCached(m)
	ip := netip.MustParseAddr("192.0.2.56")
	send := func(e event.Event) { m, _ = deliver(m, eventMsg{m.server.id, e}) }
	send(event.BootOffered{MAC: "aa", IP: ip, Arch: source.ArchUEFI64})
	finish := func(id uint64, role event.Role) {
		send(event.TransferStarted{ID: id, IP: ip, Path: "f", Role: role, Total: 10, Started: time.Unix(0, 0)})
		send(event.TransferFinished{ID: id, At: time.Unix(1, 0)})
	}
	finish(1, event.RoleInitrd)
	if view := m.View(); strings.Contains(view, "look at the machine") || strings.Contains(view, "installer") || !strings.Contains(view, "initramfs") {
		t.Fatal(view)
	}
	finish(2, event.RoleModloop)
	if !strings.Contains(m.View(), "modloop sent, look at") {
		t.Fatal(m.View())
	}
}

func TestPrefillFormHidesThePasswordAndWarnsOnceItIsSaved(t *testing.T) {
	m, b := setup(true)
	m, _ = press(m, "e", "tab", "ann", "tab", "s3cret", "tab", "typo", "enter")
	if !strings.Contains(m.View(), "the passwords do not match") || strings.Contains(m.View(), "s3cret") {
		t.Fatal(m.View())
	}
	m, _ = press(m, "esc", "e", "tab", "ann", "tab", "s3cret", "tab", "s3cret", "enter")
	view := strings.Join(strings.Fields(m.View()), " ")
	if !strings.Contains(view, "copy the password hash") || strings.Contains(view, "s3cret") {
		t.Fatal(m.View())
	}
	serveCached(m)
	if len(b.served) != 1 || !b.served[0].Prefill.HasPassword() {
		t.Fatalf("served %+v", b.served)
	}
}

func TestPrefillFormRefusesAControlCharacterInThePasswordInsteadOfDroppingIt(t *testing.T) {
	m, _ := setup(true)
	m, _ = press(m, "e", "tab", "ann", "tab", "ab\x1bc")
	if !strings.Contains(strings.Join(strings.Fields(m.View()), " "), "must not contain control characters") {
		t.Fatal(m.View())
	}
}

func TestNothingOfThePasswordShowsWhileItIsTypedInThePrefillForm(t *testing.T) {
	m, _ := setup(true)
	m, _ = press(m, "e", "tab", "ann", "tab")
	for _, field := range []string{"password", "confirm"} {
		for _, r := range "s3c" {
			m, _ = press(m, string(r))
			if strings.Contains(m.View(), "s3") {
				t.Fatalf("%s shows:\n%s", field, m.View())
			}
		}
		m, _ = press(m, "tab")
	}
}

func TestCtrlVInAHiddenFieldPastesNothing(t *testing.T) {
	m, _ := setup(true)
	m, _ = press(m, "e", "tab", "ann", "tab", "abc")
	for _, field := range []string{"password", "confirm"} {
		before := m.mode.(form).inputs[m.mode.(form).focus].Value()
		next, cmd := m.Update(tea.KeyMsg{Type: tea.KeyCtrlV})
		m = next.(Model)
		if f := m.mode.(form); cmd != nil || f.inputs[f.focus].Value() != before {
			t.Fatalf("%s: command %v", field, cmd != nil)
		}
		m, _ = press(m, "tab")
	}
}
