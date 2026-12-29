package tui

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	tea "github.com/charmbracelet/bubbletea"

	"github.com/eznix86/pxe/internal/app"
	"github.com/eznix86/pxe/internal/event"
	"github.com/eznix86/pxe/internal/netif"
)

type imagesMsg struct {
	catalogue app.Catalogue
	err       error
}

type pullProgressMsg struct {
	ref         string
	done, total int64
	at          time.Time
}

const checking = "checking for new versions"

type refreshedMsg struct {
	added    int
	problems []string
	err      error
}

type tickMsg time.Time

const (
	tickEvery  = 500 * time.Millisecond
	reportEach = 200 * time.Millisecond
)

type pullDoneMsg struct {
	ref    string
	result app.PullResult
	err    error
}

type servedMsg struct {
	image    app.Image
	session  app.Session
	options  app.ServeOptions
	err      error
	previous *serving
	restored app.Session
}

type eventMsg struct {
	serving int
	event   event.Event
}

func (m Model) Init() tea.Cmd { return tea.Batch(m.load(), m.refresh(false), tick()) }

func tick() tea.Cmd {
	return tea.Tick(tickEvery, func(at time.Time) tea.Msg { return tickMsg(at) })
}

func (m Model) refresh(force bool) tea.Cmd {
	return func() tea.Msg {
		added, problems, err := m.backend.Refresh(m.ctx, force)
		return refreshedMsg{added, problems, err}
	}
}

func (m Model) load() tea.Cmd {
	return func() tea.Msg {
		catalogue, err := m.backend.Images(m.ctx)
		return imagesMsg{catalogue, err}
	}
}

func (m Model) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	switch msg := msg.(type) {
	case tea.WindowSizeMsg:
		m.width, m.height = msg.Width, msg.Height
	case imagesMsg:
		return m.loaded(msg), nil
	case tickMsg:
		m.now = time.Time(msg)
		return m, tick()
	case refreshedMsg:
		return m.refreshed(msg)
	case pullProgressMsg:
		return m.pullProgressed(msg)
	case pullDoneMsg:
		return m.pulled(msg)
	case servedMsg:
		return m.served(msg)
	case eventMsg:
		return m.observed(msg)
	case tea.KeyMsg:
		return m.key(msg)
	}
	return m, nil
}

func (m Model) loaded(msg imagesMsg) Model {
	if msg.err != nil {
		m.status = msg.err.Error()
		return m
	}
	m.images = app.Grouped(m.keepingBusy(msg.catalogue.Images))
	if len(msg.catalogue.Warnings) > 0 {
		m.status = alongside(m.status, strings.Join(msg.catalogue.Warnings, ". "))
	}
	return m.reselect()
}

func (m Model) refreshed(msg refreshedMsg) (Model, tea.Cmd) {
	m.refreshing = false
	problems := msg.problems
	if msg.err != nil {
		problems = append(problems, "the version list was not saved: "+msg.err.Error())
	}
	switch {
	case len(problems) > 0 && m.status == checking:
		m.status = strings.Join(problems, ". ")
	case len(problems) > 0:
		m.status = alongside(m.status, strings.Join(problems, ". "))
	case m.status == checking || (m.status == "" && msg.added > 0):
		m.status = found(msg.added)
	}
	return m, m.load()
}

func alongside(status, warning string) string {
	if status == "" || strings.Contains(warning, status) {
		return warning
	}
	if strings.Contains(status, warning) {
		return status
	}
	return status + ". " + warning
}

func (m Model) pullProgressed(msg pullProgressMsg) (Model, tea.Cmd) {
	p := m.pulls[msg.ref]
	switch {
	case p.moved.IsZero() || msg.done < p.done:
		p.rate, p.speed, p.moved = event.NewRate(msg.at, msg.done), 0, msg.at
	default:
		if msg.done > p.done {
			p.moved = msg.at
		}
		p.rate = p.rate.Add(msg.at, msg.done)
		p.speed, _ = p.rate.Speed(msg.at, msg.done)
	}
	p.done, p.total = msg.done, msg.total
	m.pulls[msg.ref] = p
	return m, next(p.updates)
}

func (m Model) observed(msg eventMsg) (Model, tea.Cmd) {
	if m.server == nil || m.server.id != msg.serving {
		return m, nil
	}
	server := *m.server
	server.state = event.Reduce(server.state, msg.event)
	m.server = &server
	if failed, ok := msg.event.(event.ClientFailed); ok {
		m.status = "one client failed: " + failed.Reason
	}
	if server.state.Failure != "" {
		m = m.stop()
		m.failure = "server error: " + server.state.Failure
		return m, nil
	}
	return m, listen(server.id, server.session)
}

func (m Model) key(msg tea.KeyMsg) (tea.Model, tea.Cmd) {
	if msg.String() == "ctrl+c" {
		if _, asked := m.mode.(confirmingQuit); asked {
			return m.quit()
		}
		return m.askQuit()
	}
	if msg.Type == tea.KeyRunes && len(msg.Runes) > 1 && !msg.Paste {
		return m.typed(msg.Runes)
	}
	yes := msg.String() == "y"
	switch mode := m.mode.(type) {
	case form:
		return m.formKey(mode, msg)
	case confirmingDelete:
		m.mode = browsing{}
		if !yes {
			m.status = "not deleted"
			return m, nil
		}
		if err := m.backend.Remove(mode.ref); err != nil {
			m.status = err.Error()
			return m, nil
		}
		delete(m.notices, mode.ref)
		m.status = "deleted " + mode.ref
		return m, m.load()
	case confirmingReplace:
		m.mode = browsing{}
		if !yes {
			m.status = "not replaced"
			return m, nil
		}
		return m.serveWhenReady(mode.ref)
	case confirmingStop:
		m.mode = browsing{}
		if yes && m.server != nil && m.server.ref == mode.ref {
			return m.stopByUser(), nil
		}
		return m, nil
	case confirmingQuit:
		if yes {
			return m.quit()
		}
		m.mode = mode.back
		return m, nil
	case browsing:
		return m.browseKey(msg.String())
	case filtering:
		return m.filterKey(msg), nil
	}
	return m, nil
}

func (m Model) busy() int {
	if m.server == nil {
		return 0
	}
	return m.server.state.Busy()
}

func (m Model) askQuit() (Model, tea.Cmd) {
	if m.busy() == 0 {
		return m.quit()
	}
	m.mode = confirmingQuit{m.mode}
	return m, nil
}

func (m Model) typed(runes []rune) (tea.Model, tea.Cmd) {
	var cmds []tea.Cmd
	for _, r := range runes {
		next, cmd := m.key(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{r}})
		m, cmds = next.(Model), append(cmds, cmd)
	}
	return m, tea.Batch(cmds...)
}

func (m Model) browseKey(key string) (tea.Model, tea.Cmd) {
	switch key {
	case "q":
		return m.askQuit()
	case "up", "k":
		return m.move(-1), nil
	case "down", "j":
		return m.move(1), nil
	case "/":
		m.mode = filtering{}
		return m, nil
	case "esc":
		m.filter = ""
		return m.reselect(), nil
	case "r":
		if m.refreshing {
			return m, nil
		}
		m.refreshing, m.status = true, checking
		return m, m.refresh(true)
	case "e":
		m.mode = newForm(m.answers)
	case "i":
		return m.nextInterface(), nil
	}
	image, ok := m.current()
	if !ok {
		return m, nil
	}
	p, busy := m.pulls[image.Ref]
	switch key {
	case "x":
		if busy {
			p.cancel()
		}
	case "enter":
		switch {
		case m.starting != "":
		case !m.prefill.Empty() && !image.Prefill && (m.server == nil || m.server.ref != image.Ref):
			m.status = "prefill is Debian only: press e and clear it to serve " + image.Ref
		case m.server != nil && m.server.ref == image.Ref && m.busy() > 0:
			m.mode = confirmingStop{image.Ref}
		case m.server != nil && m.server.ref == image.Ref:
			return m.stopByUser(), nil
		case m.server != nil:
			m.mode = confirmingReplace{image.Ref}
		default:
			return m.serveWhenReady(image.Ref)
		}
	case "p":
		if !busy && !image.Cached {
			return m.pull(image.Ref)
		}
	case "d":
		switch {
		case busy:
			m.status = "wait until " + image.Ref + " is ready"
		case !image.Cached:
			m.status = image.Ref + " is not cached"
		case m.server != nil && m.server.ref == image.Ref, m.starting == image.Ref:
			m.status = "stop serving " + image.Ref + " before you delete it"
		default:
			m.mode = confirmingDelete{image.Ref}
		}
	}
	return m, nil
}

func (m Model) filterKey(msg tea.KeyMsg) Model {
	switch msg.Type {
	case tea.KeyEsc:
		m.filter, m.mode = "", browsing{}
	case tea.KeyEnter:
		m.mode = browsing{}
	case tea.KeyUp:
		return m.move(-1)
	case tea.KeyDown:
		return m.move(1)
	case tea.KeyBackspace:
		if r := []rune(m.filter); len(r) > 0 {
			m.filter = string(r[:len(r)-1])
		}
	case tea.KeyCtrlU:
		m.filter = ""
	case tea.KeyRunes, tea.KeySpace:
		m.filter += string(typeable(msg.Runes))
	}
	return m.reselect()
}

func (m Model) image(ref string) app.Image {
	i := slices.IndexFunc(m.images, func(i app.Image) bool { return i.Ref == ref })
	if i < 0 {
		return app.Image{Ref: ref}
	}
	return m.images[i]
}

func (m Model) nextInterface() Model {
	usable, err := m.backend.Interfaces()
	if err != nil {
		m.status = err.Error()
		return m
	}
	at := slices.IndexFunc(usable, func(i netif.Interface) bool { return i.Name == m.iface })
	m.iface, m.status = "", "interface: automatic"
	if at+1 < len(usable) {
		m.iface, m.status = usable[at+1].Name, "interface: "+usable[at+1].String()
	}
	if m.server != nil {
		m.status += ", press enter twice to serve on it"
	}
	return m
}

func (m Model) stop() Model {
	if m.server != nil {
		m.server.session.Close()
		m.server = nil
	}
	return m
}

func (m Model) quit() (Model, tea.Cmd) {
	return m.stop(), tea.Quit
}

func (m Model) forgetThenServe() {
	for ref, p := range m.pulls {
		p.thenServe = false
		m.pulls[ref] = p
	}
}

func (m Model) stopByUser() Model {
	m.forgetThenServe()
	m.status = "stopped " + m.server.ref
	m.failure = ""
	return m.stop()
}

func (m Model) serveWhenReady(ref string) (Model, tea.Cmd) {
	m.forgetThenServe()
	m.failure = ""
	var cmd tea.Cmd
	if _, busy := m.pulls[ref]; !busy {
		m, cmd = m.pull(ref)
	}
	p := m.pulls[ref]
	p.thenServe, p.replaces = true, 0
	if m.server != nil {
		p.replaces = m.server.id
	}
	m.pulls[ref] = p
	return m, cmd
}

func (m Model) pulled(msg pullDoneMsg) (Model, tea.Cmd) {
	p := m.pulls[msg.ref]
	delete(m.pulls, msg.ref)
	p.cancel()
	switch {
	case errors.Is(msg.err, context.Canceled):
		m.status = "cancelled the pull of " + msg.ref
		return m, m.load()
	case msg.err != nil:
		m.status = msg.err.Error()
		return m, m.load()
	}
	m.status = msg.ref + " is cached"
	delete(m.notices, msg.ref)
	if len(msg.result.Notices) > 0 {
		m.notices[msg.ref] = app.Unverified
	}
	warning := ""
	if msg.result.Warning != "" {
		warning = "warning: " + msg.result.Warning
		m.status = warning
	}
	if !p.thenServe {
		return m, m.load()
	}
	if m.starting != "" || (m.server != nil && m.server.id != p.replaces) {
		m.status = msg.ref + " is ready: press enter to serve it"
		return m, m.load()
	}
	m, cmd := m.serve(msg.ref)
	if warning != "" {
		m.status = warning
	}
	return m, tea.Batch(m.load(), cmd)
}

func (m Model) serve(ref string) (Model, tea.Cmd) {
	image, previous := m.image(ref), m.server
	m.server = nil
	m.starting, m.status = ref, "starting "+ref
	ctx, backend, options := m.ctx, m.backend, app.ServeOptions{Interface: m.iface, Prefill: m.prefill}
	return m, func() tea.Msg {
		if previous != nil {
			previous.session.Close()
		}
		msg := servedMsg{image: image, options: options, previous: previous}
		msg.session, msg.err = backend.Serve(ctx, ref, options)
		if msg.err != nil && previous != nil {
			again, err := backend.Serve(ctx, previous.ref, previous.options)
			if err != nil {
				msg.err = fmt.Errorf("%w. %s could not be served again: %w", msg.err, previous.ref, err)
				return msg
			}
			msg.restored = again
		}
		return msg
	}
}

func (m Model) served(msg servedMsg) (Model, tea.Cmd) {
	m.starting = ""
	switch {
	case msg.err == nil:
		if !strings.HasPrefix(m.status, "warning: ") {
			m.status = strings.Join(msg.image.Notes, ", ")
		}
		return m.listening(msg.image, msg.session, msg.options)
	case msg.restored != nil:
		m.failure = fmt.Sprintf("could not serve %s: %v", msg.image.Ref, msg.err)
		m.status = msg.previous.ref + " is served again"
		return m.listening(msg.previous.image, msg.restored, msg.previous.options)
	default:
		m.failure, m.status = fmt.Sprintf("could not serve %s: %v", msg.image.Ref, msg.err), ""
		return m, nil
	}
}

func (m Model) listening(image app.Image, session app.Session, options app.ServeOptions) (Model, tea.Cmd) {
	m.serves++
	m.server = &serving{id: m.serves, image: image, ref: image.Ref, session: session, options: options}
	return m, listen(m.serves, session)
}

func (m Model) keepingBusy(images []app.Image) []app.Image {
	for _, old := range m.images {
		_, pulling := m.pulls[old.Ref]
		served := m.server != nil && m.server.ref == old.Ref
		if (pulling || served || m.starting == old.Ref) && !slices.ContainsFunc(images, func(i app.Image) bool { return i.Ref == old.Ref }) {
			images = append(images, old)
		}
	}
	return images
}

func found(added int) string {
	switch added {
	case 0:
		return "no new versions"
	case 1:
		return "1 new version"
	default:
		return fmt.Sprintf("%d new versions", added)
	}
}

func (m Model) pull(ref string) (Model, tea.Cmd) {
	updates := make(chan tea.Msg, 1)
	ctx, cancel := context.WithCancel(m.ctx)
	m.pulls[ref] = pulling{updates: updates, cancel: cancel}
	backend, work, run := m.backend, m.work, m.ctx
	work.Go(func() {
		var reported time.Time
		result, err := backend.Pull(ctx, ref, func(done, total int64) {
			now := time.Now()
			if total <= 0 || (done < total && now.Sub(reported) < reportEach) {
				return
			}
			reported = now
			select {
			case updates <- pullProgressMsg{ref, done, total, now}:
			default:
			}
		})
		select {
		case updates <- pullDoneMsg{ref, result, err}:
		case <-run.Done():
		}
	})
	return m, next(updates)
}

func next(updates chan tea.Msg) tea.Cmd {
	return func() tea.Msg { return <-updates }
}

func listen(serving int, session app.Session) tea.Cmd {
	return func() tea.Msg {
		e, ok := <-session.Events()
		if !ok {
			return nil
		}
		return eventMsg{serving, e}
	}
}
