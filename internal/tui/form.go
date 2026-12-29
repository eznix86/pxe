package tui

import (
	"slices"
	"strings"
	"unicode"

	"github.com/charmbracelet/bubbles/textinput"
	tea "github.com/charmbracelet/bubbletea"

	"github.com/eznix86/pxe/internal/app"
)

type field struct {
	label, hint string
	value       func(*app.Answers) *string
}

var fields = []field{
	{"hostname", "box", func(a *app.Answers) *string { return &a.Hostname }},
	{"user", "ann", func(a *app.Answers) *string { return &a.User }},
	{"full name", "Ann Lee", func(a *app.Answers) *string { return &a.FullName }},
	{"SSH key file", "/path/to/id_ed25519.pub", func(a *app.Answers) *string { return &a.SSHKeyFile }},
	{"locale", "en_US.UTF-8", func(a *app.Answers) *string { return &a.Locale }},
	{"keymap", "us", func(a *app.Answers) *string { return &a.Keymap }},
	{"timezone", "Europe/Paris", func(a *app.Answers) *string { return &a.Timezone }},
}

type form struct {
	inputs  []textinput.Model
	focus   int
	problem string
}

func newForm(answers app.Answers) form {
	f := form{}
	for i, field := range fields {
		in := textinput.New()
		in.Prompt, in.Placeholder, in.Width = "", field.hint, 50
		in.SetValue(*field.value(&answers))
		if i == 0 {
			in.Focus()
		}
		f.inputs = append(f.inputs, in)
	}
	return f
}

func (m Model) formKey(f form, msg tea.KeyMsg) (tea.Model, tea.Cmd) {
	switch msg.String() {
	case "esc":
		m.mode = browsing{}
		return m, nil
	case "enter":
		var answers app.Answers
		for i, field := range fields {
			*field.value(&answers) = f.inputs[i].Value()
		}
		prefill, err := app.Prefill(answers)
		if err != nil {
			f.problem = err.Error()
			m.mode = f
			return m, nil
		}
		m.answers, m.prefill, m.mode = answers, prefill, browsing{}
		m.status = "prefill saved"
		if prefill.Empty() {
			m.status = "prefill cleared"
		}
		if m.server != nil {
			m.status += ", press enter twice to serve with it"
		}
		return m, nil
	case "tab", "down":
		return m.focus(f, f.focus+1), nil
	case "shift+tab", "up":
		return m.focus(f, f.focus-1), nil
	}
	if msg.Type == tea.KeyRunes {
		if msg.Runes = typeable(msg.Runes); len(msg.Runes) == 0 {
			return m, nil
		}
	}
	var cmd tea.Cmd
	f.inputs[f.focus], cmd = f.inputs[f.focus].Update(msg)
	m.mode = f
	return m, cmd
}

func (m Model) focus(f form, to int) Model {
	f.inputs[f.focus].Blur()
	f.focus = (to + len(f.inputs)) % len(f.inputs)
	f.inputs[f.focus].Focus()
	m.mode = f
	return m
}

func (f form) view(width, height int) []string {
	lines := append(painted(strong, []string{"Prefill"}), painted(dim, wrap("Debian only. Empty fields, disks and passwords are asked.", width))...)
	lines = append(lines, "")
	var focused int
	for i, field := range fields {
		marker, label := "  ", muted.Render(pad(field.label, 13))
		if i == f.focus {
			marker, label, focused = accent.Render("› "), strong.Render(pad(field.label, 13)), len(lines)
		}
		f.inputs[i].Width = max(8, width-18)
		lines = append(lines, marker+label+" "+strings.TrimRight(f.inputs[i].View(), " "))
	}
	if f.problem != "" {
		lines = append(append(lines, ""), painted(bad, wrap(f.problem, width))...)
		focused = len(lines) - 1
	}
	return window(lines, focused, focused+1, height)
}

func typeable(runes []rune) []rune {
	return slices.DeleteFunc(slices.Clone(runes), func(r rune) bool { return !unicode.IsPrint(r) })
}
