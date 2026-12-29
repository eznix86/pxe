package tui

import (
	"fmt"
	"slices"
	"strings"

	"github.com/eznix86/pxe/internal/app"
	"github.com/eznix86/pxe/internal/event"
	"github.com/eznix86/pxe/internal/units"
)

const (
	labelWidth = 12
	pullBar    = 16
)

func (m Model) visible() []app.Image { return app.Matching(m.images, m.filter) }

func (m Model) at(images []app.Image) int {
	return max(0, slices.IndexFunc(images, func(i app.Image) bool { return i.Ref == m.selected }))
}

func (m Model) current() (app.Image, bool) {
	images := m.visible()
	if len(images) == 0 {
		return app.Image{}, false
	}
	return images[m.at(images)], true
}

func (m Model) reselect() Model {
	if image, ok := m.current(); ok {
		m.selected = image.Ref
	}
	return m
}

func (m Model) move(by int) Model {
	images := m.visible()
	if len(images) == 0 {
		return m
	}
	m.selected = images[max(0, min(len(images)-1, m.at(images)+by))].Ref
	return m
}

func (m Model) row(image app.Image, chosen bool) []string {
	marker, label := "  ", muted.Render(pad(image.Label(), labelWidth))
	if chosen {
		marker, label = accent.Render("› "), strong.Render(pad(image.Label(), labelWidth))
	}
	state := dim.Render("pull")
	if image.Cached {
		text := "cached"
		if image.Size > 0 {
			text = pad(text, 7) + units.Bytes(image.Size)
		}
		state = accent.Render(text)
	}
	p, busy := m.pulls[image.Ref]
	if busy {
		state = muted.Render("check")
		if p.total > 0 {
			state = muted.Render("pulling")
		}
	}
	lines := []string{marker + label + " " + state}
	if !busy || p.total <= 0 {
		return lines
	}
	stage := event.Stage{Status: event.Active, Done: p.done, Total: p.total, Moved: p.moved}
	detail := units.Progress(p.done, p.total)
	if quiet, stalled := stage.Stalled(m.now); stalled && p.done < p.total {
		lines = append(lines, "    "+bar(stage.Percent(), pullBar), "    "+muted.Render(detail), "    "+bad.Render(noData(quiet)))
		return lines
	}
	lines = append(lines, "    "+bar(stage.Percent(), pullBar), "    "+muted.Render(detail))
	if p.speed > 0 && p.done < p.total {
		lines = append(lines, "    "+muted.Render(units.Bytes(int64(p.speed))+"/s"))
	}
	return lines
}

func bar(percent, width int) string {
	filled := max(0, min(width, percent*width/100))
	return accent.Render(strings.Repeat("█", filled)) + dim.Render(strings.Repeat("░", width-filled)) + fmt.Sprintf(" %3d%%", percent)
}

func (m Model) list(height int) []string {
	images := m.visible()
	if len(images) == 0 {
		return []string{dim.Render("  no match")}
	}
	grouped := m.height >= groupRows
	var lines []string
	var first, last int
	for i, image := range images {
		if i == 0 || images[i-1].Provider != image.Provider {
			if i > 0 && grouped {
				lines = append(lines, "")
			}
			lines = append(lines, strong.Render(image.Provider))
		}
		chosen := i == m.at(images)
		row := m.row(image, chosen)
		if chosen {
			first, last = len(lines), len(lines)+len(row)
		}
		lines = append(lines, row...)
	}
	return window(lines, first, last, height)
}

func window(lines []string, first, last, height int) []string {
	if len(lines) <= height {
		return lines
	}
	room := max(1, height-1)
	start := max(0, min((first+last)/2-room/2, len(lines)-room))
	start = min(start, first)
	shown := slices.Clone(lines[start:min(len(lines), start+room)])
	return append(shown, dim.Render(fmt.Sprintf("  … %d more", len(lines)-len(shown))))
}
