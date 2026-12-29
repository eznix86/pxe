package tui

import (
	"fmt"
	"slices"
	"strings"

	"github.com/charmbracelet/x/ansi"
)

const leastBody = 6

func (m Model) View() string {
	s := spacingFor(m.width, m.height)
	inner := max(1, m.width-2*s.margin)

	head := append(blank(s.top), m.title(inner)...)
	head = append(head, blank(s.section)...)
	if _, typing := m.mode.(filtering); typing || m.filter != "" {
		head = append(head, m.filterLine())
		head = append(head, blank(s.section)...)
	}

	var foot []string
	if failure := wrap(m.failure, inner); failure != nil {
		foot = append(foot, painted(bad, failure)...)
	}
	if status := wrap(m.status, inner); status != nil {
		foot = append(foot, painted(muted, status)...)
	}
	foot = append(foot, m.keys(inner)...)
	notes := m.about(inner)
	foot = append(blank(s.section), foot...)

	room := m.height - len(head) - len(foot)
	var under []string
	if len(notes) > 0 && room-len(notes)-s.section >= leastBody {
		under = append(blank(s.section), notes...)
		room -= len(under)
	}
	room = max(1, room)

	var body []string
	if f, ok := m.mode.(form); ok {
		body = f.view(inner, room)
	} else {
		body = m.body(s, inner, room)
	}
	body = body[:min(len(body), room)]

	lines := append(append(head, body...), under...)
	lines = append(lines, blank(room-len(body))...)
	lines = append(lines, foot...)
	lines = lines[max(0, len(lines)-m.height):]
	margin := strings.Repeat(" ", s.margin)
	for i, l := range lines {
		if l != "" {
			lines[i] = margin + fit(l, inner)
		}
	}
	return strings.Join(lines, "\n")
}

func (m Model) body(s spacing, inner, room int) []string {
	if m.width >= sideBySide {
		right := inner - leftWidth - s.gap
		return beside(m.list(room), trim(m.tree(right), room), leftWidth, s.gap)
	}
	tree := m.tree(inner)
	least := min(room, max(4, room/3))
	upper := max(least, room-len(tree)-s.section)
	list := m.list(min(upper, room))
	lines := append(list, blank(s.section)...)
	if left := room - len(lines); left > 0 {
		lines = append(lines, trim(tree, left)...)
	}
	return lines
}

func (m Model) title(width int) []string {
	name := strong.Render("pxe")
	right := ""
	switch {
	case m.server != nil:
		right = fmt.Sprintf("serving %s on %s", m.server.ref, m.server.session.Address())
	case m.refreshing:
		right = "checking for new versions"
	}
	if gap := width - 3 - ansi.StringWidth(right); right != "" && gap >= 2 {
		return []string{name + strings.Repeat(" ", gap) + accent.Render(right)}
	}
	return append([]string{name}, painted(accent, wrap(right, width))...)
}

func (m Model) filterLine() string {
	cursor := ""
	if _, typing := m.mode.(filtering); typing {
		cursor = accent.Render("▏")
	}
	return dim.Render("Filter: ") + m.filter + cursor
}

func (m Model) about(width int) []string {
	var lines []string
	if image, ok := m.current(); ok {
		parts := []string{image.Ref}
		if image.Latest != "" && image.Latest != image.Version {
			parts = append(parts, "release "+image.Latest)
		}
		parts = append(parts, image.Notes...)
		lines = painted(dim, wrap(strings.Join(parts, " · "), width))
	}
	if notice := m.notice(); notice != "" {
		lines = append(lines, painted(muted, wrap(notice, width))...)
	}
	return lines
}

func (m Model) notice() string {
	ref := ""
	if image, ok := m.current(); ok {
		ref = image.Ref
	}
	if m.server != nil && m.notices[m.server.ref] != "" {
		ref = m.server.ref
	}
	if m.notices[ref] == "" {
		return ""
	}
	return ref + ": " + m.notices[ref]
}

func (m Model) keys(width int) []string {
	parts := []string{"↑↓ select", "/ filter", "enter serve", "p pull", "d delete", "e prefill", "i interface", "r refresh", "q quit"}
	if image, ok := m.current(); ok {
		if _, pulling := m.pulls[image.Ref]; pulling {
			parts = slices.Insert(parts, 4, "x cancel pull")
		}
	}
	switch mode := m.mode.(type) {
	case form:
		parts = []string{"tab next field", "enter save", "esc cancel"}
	case filtering:
		parts = []string{"type to filter", "↑↓ select", "enter keep", "esc clear"}
	case confirmingDelete:
		return question(width, "delete %s from the cache?", mode.ref)
	case confirmingReplace:
		if m.server != nil {
			return question(width, "replace %s with %s?%s", m.server.ref, mode.ref, m.downloading())
		}
		return question(width, "serve %s?", mode.ref)
	case confirmingStop:
		return question(width, "stop serving %s?%s", mode.ref, m.downloading())
	case confirmingQuit:
		if m.server != nil {
			return question(width, "quit and stop serving %s?%s", m.server.ref, m.downloading())
		}
		return question(width, "quit?")
	case browsing:
		if m.filter != "" {
			parts = append(parts, "esc clear filter")
		}
	}
	return painted(dim, packed(parts, width))
}

func question(width int, format string, args ...any) []string {
	return painted(strong, wrap(fmt.Sprintf(format, args...)+" y/n", width))
}

func (m Model) downloading() string {
	switch n := m.busy(); n {
	case 0:
		return ""
	case 1:
		return " 1 machine is downloading from it."
	default:
		return fmt.Sprintf(" %d machines are downloading from it.", n)
	}
}
