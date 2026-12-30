package cli

import (
	"testing"

	tea "github.com/charmbracelet/bubbletea"
)

func hiddenPrompts() prompter {
	var password string
	return newPrompter(nil, []func() *question{func() *question { return passwordQuestion(&password, true) }})
}

func typing(t *testing.T, p prompter, text string) prompter {
	t.Helper()
	empty := p.View()
	for _, r := range text {
		m, _ := p.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{r}})
		p = m.(prompter)
		if got := p.View(); got != empty {
			t.Fatalf("typing shows on the screen:\n%q\n%q", empty, got)
		}
	}
	return p
}

func TestNothingOfThePasswordShowsWhileItIsTyped(t *testing.T) {
	p := typing(t, hiddenPrompts(), "s3cret")
	m, _ := p.Update(tea.KeyMsg{Type: tea.KeyEnter})
	typing(t, m.(prompter), "s3cret")
}

func TestCtrlVInAHiddenPromptPastesNothing(t *testing.T) {
	p := typing(t, hiddenPrompts(), "abc")
	m, cmd := p.Update(tea.KeyMsg{Type: tea.KeyCtrlV})
	if cmd != nil || m.(prompter).input.Value() != "abc" {
		t.Fatalf("command %v, value %q", cmd != nil, m.(prompter).input.Value())
	}
}
