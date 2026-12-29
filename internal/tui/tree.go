package tui

import (
	"cmp"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/eznix86/pxe/internal/app"
	"github.com/eznix86/pxe/internal/event"
	"github.com/eznix86/pxe/internal/units"
)

const (
	narrowBar = 12
	wideBar   = 24
	wideTree  = 60
)

type rank int

const (
	detail rank = iota
	heading
	live
)

type node struct {
	text string
	rank rank
}

func (m Model) tree(width int) []node {
	if m.server == nil {
		note := "nothing is served: press enter"
		if m.starting != "" {
			note = "starting " + m.starting
		}
		return nodes(dim, live, wrap(note, width))
	}
	out := []node{{strong.Render(m.server.ref), heading}}
	machines := m.server.state.Machines
	if len(machines) == 0 {
		return append(out, nodes(muted, live, wrap("waiting for a computer to boot from the network", width))...)
	}
	for i, machine := range machines {
		branch, indent := "└─ ", "   "
		if i < len(machines)-1 {
			branch, indent = "├─ ", "│  "
		}
		name := machine.MAC
		if machine.IP.IsValid() {
			name = strings.TrimSpace(name + "  " + machine.IP.String())
		}
		for j, l := range wrap(strings.TrimSpace(name+"  "+machine.Firmware()), width-3) {
			lead := branch
			if j > 0 {
				lead = indent
			}
			out = append(out, node{lead + strong.Render(l), heading})
		}
		out = append(out, node{indent + dim.Render("│"), detail})
		for _, child := range m.stages(machine, width-len([]rune(indent))) {
			out = append(out, node{indent + child.text, child.rank})
		}
	}
	return out
}

type step struct {
	name  string
	stage event.Stage
}

func (m Model) stages(machine event.Machine, width int) []node {
	if !machine.Supported {
		return verdict("└─ ", fmt.Sprintf("✗ unsupported architecture %d", machine.Arch), live, width)
	}
	image := m.server.image
	steps := []step{{"boot loader", machine.Loader}, {"kernel", machine.Kernel}, {image.InitrdName, machine.Initrd}}
	if image.Modloop {
		steps = append(steps, step{"modloop", machine.Modloop})
	}
	out := []node{{"├─ " + accent.Render("✓") + " connected", detail}}
	for _, s := range steps {
		out = append(out, m.stageRows(s, width)...)
	}
	return append(out, ending(machine, image, !m.server.options.Prefill.Empty(), width)...)
}

func ending(machine event.Machine, image app.Image, prefilled bool, width int) []node {
	last := step{image.InitrdName, machine.Initrd}
	if image.Modloop {
		last = step{"modloop", machine.Modloop}
	}
	switch {
	case machine.Started:
		return verdict("└─ ", "✓ installer started", live, width)
	case prefilled:
		return verdict("└─ ", "○ installer started", detail, width)
	case last.stage.Status == event.Done:
		return verdict("└─ ", last.name+" sent, look at the machine's screen", live, width)
	default:
		return verdict("└─ ", "○ "+last.name+" sent", detail, width)
	}
}

func verdict(branch, text string, r rank, width int) []node {
	var out []node
	for i, l := range wrap(text, width-3) {
		lead := branch
		if i > 0 {
			lead = "   "
		}
		out = append(out, node{lead + l, r})
	}
	return out
}

func (m Model) stageRows(s step, width int) []node {
	glyph := map[event.Status]string{event.Pending: dim.Render("○"), event.Active: accent.Render("●"), event.Done: accent.Render("✓"), event.Failed: bad.Render("✗")}[s.stage.Status]
	head := fmt.Sprintf("├─ %s %-11s", glyph, s.name)
	switch s.stage.Status {
	case event.Done:
		return []node{{fmt.Sprintf("%s %8s", head, units.Bytes(s.stage.Total)), detail}}
	case event.Failed:
		out := []node{{head, live}}
		for _, l := range wrap(s.stage.Problem, width-5) {
			out = append(out, node{"│    " + bad.Render(l), live})
		}
		return out
	case event.Active:
		size := narrowBar
		if width >= wideTree {
			size = wideBar
		}
		out := []node{{head + " " + bar(s.stage.Percent(), size), live}}
		for _, l := range wrap(progress(s.stage, m.now), width-5) {
			out = append(out, node{"│    " + muted.Render(l), live})
		}
		return out
	default:
		return []node{{strings.TrimRight(head, " "), detail}}
	}
}

func noData(quiet time.Duration) string { return fmt.Sprintf("no data for %ds", int(quiet.Seconds())) }

func progress(s event.Stage, now time.Time) string {
	text := units.Progress(s.Done, s.Total)
	if quiet, stalled := s.Stalled(now); stalled {
		return text + "  " + noData(quiet)
	}
	if left, ok := s.Remaining(); ok {
		text += fmt.Sprintf("  %s/s  %s", units.Bytes(int64(s.Speed)), units.Left(left))
	}
	return text
}

func nodes(style interface{ Render(...string) string }, r rank, lines []string) []node {
	out := make([]node, len(lines))
	for i, l := range lines {
		out[i] = node{style.Render(l), r}
	}
	return out
}

func trim(tree []node, height int) []string {
	keep := make([]int, len(tree))
	for i := range keep {
		keep[i] = i
	}
	hidden := 0
	if len(tree) > height {
		slices.SortStableFunc(keep, func(a, b int) int { return cmp.Or(int(tree[b].rank-tree[a].rank), b-a) })
		keep = keep[:max(1, height-1)]
		slices.Sort(keep)
		hidden = len(tree) - len(keep)
	}
	var out []string
	if hidden > 0 {
		out = append(out, dim.Render(fmt.Sprintf("… %d more", hidden)))
	}
	for _, i := range keep {
		out = append(out, tree[i].text)
	}
	return out
}
