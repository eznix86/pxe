package tui

import "github.com/charmbracelet/lipgloss"

func tone(dark256, light256, ansi string) lipgloss.CompleteAdaptiveColor {
	return lipgloss.CompleteAdaptiveColor{
		Dark:  lipgloss.CompleteColor{TrueColor: dark256, ANSI256: dark256, ANSI: ansi},
		Light: lipgloss.CompleteColor{TrueColor: light256, ANSI256: light256, ANSI: ansi},
	}
}

var (
	strong = lipgloss.NewStyle().Bold(true).Foreground(tone("255", "235", ""))
	muted  = lipgloss.NewStyle().Foreground(tone("250", "241", ""))
	dim    = lipgloss.NewStyle().Faint(true).Foreground(tone("245", "246", ""))
	accent = lipgloss.NewStyle().Foreground(lipgloss.CompleteAdaptiveColor{
		Dark:  lipgloss.CompleteColor{TrueColor: "#35D491", ANSI256: "78", ANSI: "2"},
		Light: lipgloss.CompleteColor{TrueColor: "#12704B", ANSI256: "29", ANSI: "2"},
	})
	bad = lipgloss.NewStyle().Foreground(tone("167", "160", "1"))
)
