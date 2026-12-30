package cli

import (
	"slices"
	"strings"

	"github.com/charmbracelet/bubbles/textinput"
	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/x/ansi"

	"github.com/eznix86/pxe/internal/preseed"
	"github.com/eznix86/pxe/internal/printable"
)

type question struct {
	label, fallback string
	hidden          bool
	accept          func(typed string) (*question, error)
}

func (q question) prompt() string {
	if q.fallback != "" {
		return q.label + " [" + printable.Text(q.fallback) + "]: "
	}
	return q.label + ": "
}

type outcome int

const (
	asking outcome = iota
	answered
	cancelled
)

type prompter struct {
	lines   []string
	pending []func() *question
	current question
	input   textinput.Model
	outcome outcome
	width   int
}

func newPrompter(intro []string, pending []func() *question) prompter {
	return prompter{lines: intro, pending: pending}.advance()
}

func (p prompter) advance() prompter {
	for len(p.pending) > 0 {
		next := p.pending[0]()
		p.pending = p.pending[1:]
		if next != nil {
			return p.ask(*next)
		}
	}
	p.outcome = answered
	return p
}

func (p prompter) ask(q question) prompter {
	p.current = q
	p.input = textinput.New()
	p.input.Prompt = q.prompt()
	if q.hidden {
		p.input.EchoMode = textinput.EchoNone
		p.input.KeyMap.Paste.SetEnabled(false)
	}
	p.input.Focus()
	return p
}

func (p prompter) Init() tea.Cmd {
	if p.outcome == answered {
		return tea.Quit
	}
	return textinput.Blink
}

func (p prompter) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	switch msg := msg.(type) {
	case tea.WindowSizeMsg:
		p.width = msg.Width
		return p, nil
	case tea.KeyMsg:
		switch msg.Type {
		case tea.KeyCtrlC, tea.KeyEsc:
			p.outcome = cancelled
			return p, tea.Quit
		case tea.KeyEnter:
			return p.submit()
		case tea.KeyRunes:
			if p.current.hidden {
				if err := preseed.CheckPassword(string(msg.Runes)); err != nil {
					return p.say(err.Error()).ask(p.current), nil
				}
			}
		}
	}
	var cmd tea.Cmd
	p.input, cmd = p.input.Update(msg)
	return p, cmd
}

func (p prompter) say(line string) prompter {
	p.lines = append(slices.Clip(p.lines), printable.Text(line))
	return p
}

func (p prompter) submit() (tea.Model, tea.Cmd) {
	typed := p.input.Value()
	switch {
	case p.current.hidden:
		p = p.say(p.current.prompt())
	case typed == "":
		p = p.say(p.current.prompt() + p.current.fallback)
	default:
		p = p.say(p.current.prompt() + typed)
	}
	next, err := p.current.accept(typed)
	if err != nil {
		p = p.say(err.Error())
		if next == nil {
			next = &p.current
		}
	}
	if next != nil {
		return p.ask(*next), nil
	}
	if p = p.advance(); p.outcome == answered {
		return p, tea.Quit
	}
	return p, nil
}

func (p prompter) View() string {
	lines := p.lines
	switch p.outcome {
	case asking:
		lines = append(slices.Clip(lines), p.input.View())
	case cancelled:
		lines = append(slices.Clip(lines), p.current.prompt())
	case answered:
	}
	view := strings.Join(lines, "\n") + "\n"
	if p.width > 0 {
		view = ansi.Wrap(view, p.width, "")
	}
	return view
}
