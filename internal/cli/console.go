package cli

import (
	"context"
	"os"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/mattn/go-isatty"

	"github.com/eznix86/pxe/internal/answers"
	"github.com/eznix86/pxe/internal/thiscomputer"
)

type console struct {
	terminal func() bool
	run      func(context.Context, tea.Model) (tea.Model, error)
	computer func(context.Context) thiscomputer.Facts
	saved    answers.Store
}

func systemConsole() console {
	return console{
		terminal: func() bool { return isatty.IsTerminal(os.Stdin.Fd()) && isatty.IsTerminal(os.Stdout.Fd()) },
		run: func(ctx context.Context, m tea.Model) (tea.Model, error) {
			return tea.NewProgram(m, tea.WithContext(ctx)).Run()
		},
		computer: thiscomputer.Read,
		saved:    answers.Open(),
	}
}
