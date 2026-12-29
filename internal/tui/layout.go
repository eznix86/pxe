package tui

import (
	"strings"

	"github.com/charmbracelet/lipgloss"
	"github.com/charmbracelet/x/ansi"

	"github.com/eznix86/pxe/internal/printable"
)

const (
	leftWidth   = 29
	sideBySide  = 76
	sectionRows = 22
	airyRows    = 30
	groupRows   = 20
)

type spacing struct {
	margin, gap       int
	top, section, air int
}

func spacingFor(width, height int) spacing {
	s := spacing{margin: 1, gap: 2}
	if width >= 80 {
		s.margin = 2
	}
	if width >= 100 {
		s.gap = 6
	}
	if height >= sectionRows {
		s.section = 1
	}
	if height >= airyRows {
		s.top, s.air = 1, 1
	}
	return s
}

func fit(line string, width int) string {
	if ansi.StringWidth(line) <= width {
		return line
	}
	return ansi.Truncate(line, width, "…")
}

func wrap(text string, width int) []string {
	if text == "" {
		return nil
	}
	return strings.Split(ansi.Wrap(printable.Text(text), max(1, width), ""), "\n")
}

func painted(style lipgloss.Style, lines []string) []string {
	out := make([]string, len(lines))
	for i, l := range lines {
		out[i] = style.Render(l)
	}
	return out
}

func pad(text string, width int) string {
	return text + strings.Repeat(" ", max(0, width-ansi.StringWidth(text)))
}

func beside(left, right []string, width, gap int) []string {
	lines := make([]string, max(len(left), len(right)))
	for i := range lines {
		var l, r string
		if i < len(left) {
			l = fit(left[i], width)
		}
		if i < len(right) {
			r = right[i]
		}
		lines[i] = strings.TrimRight(pad(l, width+gap)+r, " ")
	}
	return lines
}

func packed(parts []string, width int) []string {
	var lines []string
	for _, part := range parts {
		if n := len(lines); n > 0 && ansi.StringWidth(lines[n-1]+" · "+part) <= width {
			lines[n-1] += " · " + part
			continue
		}
		lines = append(lines, part)
	}
	return lines
}

func blank(n int) []string { return make([]string, n) }
