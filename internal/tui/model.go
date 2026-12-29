package tui

import (
	"context"
	"sync"
	"time"

	tea "github.com/charmbracelet/bubbletea"

	"github.com/eznix86/pxe/internal/app"
	"github.com/eznix86/pxe/internal/cache"
	"github.com/eznix86/pxe/internal/event"
	"github.com/eznix86/pxe/internal/netif"
	"github.com/eznix86/pxe/internal/preseed"
)

type Backend interface {
	Images(ctx context.Context) (app.Catalogue, error)
	Refresh(ctx context.Context, force bool) (int, []string, error)
	Pull(ctx context.Context, ref string, progress cache.Progress) (app.PullResult, error)
	Interfaces() ([]netif.Interface, error)
	Remove(ref string) error
	Serve(ctx context.Context, ref string, options app.ServeOptions) (app.Session, error)
}

type mode interface{ sealed() }

type browsing struct{}

type filtering struct{}

type confirmingDelete struct{ ref string }

type confirmingReplace struct{ ref string }

type confirmingStop struct{ ref string }

type confirmingQuit struct{ back mode }

func (browsing) sealed()          {}
func (filtering) sealed()         {}
func (confirmingDelete) sealed()  {}
func (confirmingReplace) sealed() {}
func (confirmingStop) sealed()    {}
func (confirmingQuit) sealed()    {}
func (form) sealed()              {}

type serving struct {
	id      int
	image   app.Image
	ref     string
	session app.Session
	options app.ServeOptions
	state   event.State
}

type pulling struct {
	done, total int64
	thenServe   bool
	replaces    int
	cancel      context.CancelFunc
	updates     chan tea.Msg
	rate        event.Rate
	speed       float64
	moved       time.Time
}

type Model struct {
	ctx     context.Context
	backend Backend
	work    *sync.WaitGroup

	width, height int
	images        []app.Image
	selected      string
	filter        string
	serves        int
	now           time.Time
	refreshing    bool
	pulls         map[string]pulling
	server        *serving
	starting      string
	prefill       preseed.Prefill
	answers       app.Answers
	mode          mode
	status        string
	failure       string
	notices       map[string]string
	iface         string
}

func New(ctx context.Context, backend Backend) Model {
	return Model{ctx: ctx, backend: backend, work: &sync.WaitGroup{}, width: 80, height: 24, refreshing: true, pulls: map[string]pulling{}, notices: map[string]string{}, mode: browsing{}}
}

func Run(ctx context.Context, backend Backend) error {
	work, cancel := context.WithCancel(ctx)
	defer cancel()
	model := New(work, backend)
	final, err := tea.NewProgram(model, tea.WithAltScreen(), tea.WithContext(ctx)).Run()
	cancel()
	model.work.Wait()
	if m, ok := final.(Model); ok && m.server != nil {
		m.server.session.Close()
	}
	if ctx.Err() != nil {
		return nil
	}
	return err
}
