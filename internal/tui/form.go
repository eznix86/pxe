package tui

import (
	"errors"
	"slices"
	"strings"
	"unicode"

	"github.com/charmbracelet/bubbles/textinput"
	tea "github.com/charmbracelet/bubbletea"

	"github.com/eznix86/pxe/internal/app"
	"github.com/eznix86/pxe/internal/preseed"
)

type entered struct {
	app.Answers
	confirm string
}

type field struct {
	label, hint string
	hidden      bool
	value       func(*entered) *string
}

var fields = []field{
	{label: "hostname", hint: "box", value: func(e *entered) *string { return &e.Hostname }},
	{label: "user", hint: "ann", value: func(e *entered) *string { return &e.User }},
	{label: "password", hidden: true, value: func(e *entered) *string { return &e.Password }},
	{label: "confirm", hidden: true, value: func(e *entered) *string { return &e.confirm }},
	{label: "full name", hint: "Ann Lee", value: func(e *entered) *string { return &e.FullName }},
	{label: "SSH key file", hint: "/path/to/id_ed25519.pub", value: func(e *entered) *string { return &e.SSHKeyFile }},
	{label: "locale", hint: "en_US.UTF-8", value: func(e *entered) *string { return &e.Locale }},
	{label: "keymap", hint: "us", value: func(e *entered) *string { return &e.Keymap }},
	{label: "timezone", hint: "Europe/Paris", value: func(e *entered) *string { return &e.Timezone }},
}

type form struct {
	inputs  []textinput.Model
	focus   int
	problem string
}

func newForm(answers app.Answers) form {
	f := form{}
	current := entered{Answers: answers, confirm: answers.Password}
	for i, field := range fields {
		in := textinput.New()
		in.Prompt, in.Placeholder, in.Width = "", field.hint, 50
		if field.hidden {
			in.EchoMode = textinput.EchoPassword
			in.KeyMap.Paste.SetEnabled(false)
		}
		in.SetValue(*field.value(&current))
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
		return m.save(f), nil
	case "tab", "down":
		return m.focus(f, f.focus+1), nil
	case "shift+tab", "up":
		return m.focus(f, f.focus-1), nil
	}
	if msg.Type == tea.KeyRunes {
		if fields[f.focus].hidden {
			if err := preseed.CheckPassword(string(msg.Runes)); err != nil {
				f.problem = err.Error()
				m.mode = f
				return m, nil
			}
		} else if msg.Runes = typeable(msg.Runes); len(msg.Runes) == 0 {
			return m, nil
		}
	}
	var cmd tea.Cmd
	f.inputs[f.focus], cmd = f.inputs[f.focus].Update(msg)
	m.mode = f
	return m, cmd
}

func (m Model) save(f form) Model {
	var typed entered
	for i, field := range fields {
		*field.value(&typed) = f.inputs[i].Value()
	}
	var prefill preseed.Prefill
	err := errors.New("the passwords do not match")
	if typed.Password == typed.confirm {
		prefill, err = app.Prefill(typed.Answers)
	}
	if err != nil {
		f.problem = err.Error()
		m.mode = f
		return m
	}
	m.answers, m.prefill, m.mode = typed.Answers, prefill, browsing{}
	m.status = "prefill saved"
	if prefill.Empty() {
		m.status = "prefill cleared"
	}
	if m.server != nil {
		m.status += ", press enter twice to serve with it"
	}
	if prefill.HasPassword() {
		m.status += ". warning: " + app.PasswordWarning
	}
	return m
}

func (m Model) focus(f form, to int) Model {
	f.inputs[f.focus].Blur()
	f.focus = (to + len(f.inputs)) % len(f.inputs)
	f.inputs[f.focus].Focus()
	m.mode = f
	return m
}

func (f form) view(width, height int) []string {
	lines := append(painted(strong, []string{"Prefill"}), painted(dim, wrap("Debian only. The installer asks for empty fields and for the disk.", width))...)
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
