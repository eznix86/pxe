package cli

import (
	"context"
	"errors"
	"fmt"
	"io"

	"github.com/eznix86/pxe/internal/app"
	"github.com/eznix86/pxe/internal/event"
	"github.com/eznix86/pxe/internal/units"
)

func follow(ctx context.Context, events <-chan event.Event, p *printer, w io.Writer) error {
	for {
		select {
		case <-ctx.Done():
			return nil
		case e, ok := <-events:
			if !ok {
				return nil
			}
			if line := p.line(e); line != "" {
				_, _ = fmt.Fprintln(w, line)
			}
			if p.state.Failure != "" {
				return errors.New(p.state.Failure)
			}
		}
	}
}

type printer struct {
	state     event.State
	image     app.Image
	prefilled bool
	quarter   map[uint64]int
}

func (p *printer) stageName(role event.Role) string {
	switch role {
	case event.RoleLoader:
		return "boot loader"
	case event.RoleKernel:
		return "kernel"
	case event.RoleInitrd:
		return p.image.InitrdName
	case event.RoleModloop:
		return "modloop"
	case event.RoleOther:
	}
	return ""
}

func (p *printer) last(m event.Machine) event.Stage {
	if p.image.Modloop {
		return m.Modloop
	}
	return m.Initrd
}

func label(m event.Machine) string {
	if m.MAC != "" {
		return m.MAC
	}
	return m.IP.String()
}

func (p *printer) line(e event.Event) string {
	before := p.state
	p.state = event.Reduce(p.state, e)
	switch e := e.(type) {
	case event.MachineSeen:
		if len(p.state.Machines) == len(before.Machines) {
			return ""
		}
		return fmt.Sprintf("%s connected (%s)", e.MAC, p.state.Machines[len(p.state.Machines)-1].Firmware())
	case event.BootOffered:
		return fmt.Sprintf("%s at %s told to load %s", e.MAC, e.IP, e.File)
	case event.UnsupportedArch:
		return fmt.Sprintf("%s ignored: unsupported architecture %d", e.MAC, e.Arch)
	case event.TransferStarted:
		return p.started(e)
	case event.TransferProgress:
		return p.progressed(e)
	case event.TransferFinished:
		return p.finished(before, e)
	case event.TransferAborted:
		m, path, _, ok := before.Transfer(e.ID)
		if !ok {
			return ""
		}
		return fmt.Sprintf("%s transfer of %s stopped: %s", label(m), path, e.Reason)
	case event.PreseedFetched:
		return p.installerStarted(before, e)
	case event.ClientFailed:
		who := e.MAC
		if who == "" {
			who = e.IP.String()
		}
		return fmt.Sprintf("%s: %s", who, e.Reason)
	case event.ServerFailed:
		return "server error: " + e.Reason
	case event.FileMissing:
		return ""
	}
	return ""
}

func (p *printer) started(e event.TransferStarted) string {
	if e.Role == event.RoleOther {
		return ""
	}
	m, path, stage, ok := p.state.Transfer(e.ID)
	if !ok {
		return ""
	}
	return fmt.Sprintf("%s %s: sending %s over %s (%s)", label(m), p.stageName(e.Role), path, e.Proto, units.Bytes(stage.Total))
}

func (p *printer) progressed(e event.TransferProgress) string {
	m, path, stage, ok := p.state.Transfer(e.ID)
	if !ok {
		return ""
	}
	if p.quarter == nil {
		p.quarter = map[uint64]int{}
	}
	q := stage.Percent() / 25
	if q <= p.quarter[e.ID] || q >= 4 || stage.Total < 5_000_000 {
		return ""
	}
	p.quarter[e.ID] = q
	return fmt.Sprintf("%s %s %d%% (%s of %s)", label(m), path, stage.Percent(), units.Bytes(stage.Done), units.Bytes(stage.Total))
}

func (p *printer) finished(before event.State, e event.TransferFinished) string {
	m, path, stage, ok := before.Transfer(e.ID)
	if !ok {
		return ""
	}
	line := fmt.Sprintf("%s sent %s (%s)", label(m), path, units.Bytes(stage.Total))
	if now, found := p.state.Resolve(m.IP); found && !p.prefilled && p.last(m).Status == event.Active && p.last(now).Status == event.Done {
		last := p.image.InitrdName
		if p.image.Modloop {
			last = "modloop"
		}
		line += "\n" + label(now) + " " + last + " sent, look at the machine's screen"
	}
	return line
}

func (p *printer) installerStarted(before event.State, e event.PreseedFetched) string {
	m, ok := p.state.Find(e.MAC, e.IP)
	if previous, _ := before.Find(e.MAC, e.IP); !ok || !m.Started || previous.Started {
		return ""
	}
	return label(m) + " installer started (it fetched the preseed)"
}
