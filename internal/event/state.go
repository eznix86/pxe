package event

import (
	"maps"
	"net/netip"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/eznix86/pxe/internal/source"
)

type Status int

const (
	Pending Status = iota
	Active
	Done
	Failed
)

type Stage struct {
	Status  Status
	Done    int64
	Total   int64
	Speed   float64
	Moved   time.Time
	Problem string
}

const StallAfter = 5 * time.Second

func (s Stage) Stalled(now time.Time) (time.Duration, bool) {
	if s.Status != Active || s.Moved.IsZero() {
		return 0, false
	}
	quiet := now.Sub(s.Moved)
	return quiet, quiet >= StallAfter
}

func (s Stage) Percent() int {
	if s.Total <= 0 {
		return 0
	}
	return int(s.Done * 100 / s.Total)
}

func (s Stage) Remaining() (time.Duration, bool) {
	if s.Status != Active || s.Speed <= 0 {
		return 0, false
	}
	return time.Duration(float64(s.Total-s.Done) / s.Speed * float64(time.Second)), true
}

type Machine struct {
	Key       string
	MAC       string
	IP        netip.Addr
	Arch      source.Arch
	ArchKnown bool
	Supported bool
	Loader    Stage
	Kernel    Stage
	Initrd    Stage
	Modloop   Stage
	Started   bool
}

func (m Machine) Firmware() string {
	switch {
	case !m.ArchKnown:
		return ""
	case m.Arch == source.ArchBIOS:
		return "BIOS"
	case m.Arch == source.ArchUEFI64, m.Arch == source.ArchUEFI64Alt:
		return "UEFI"
	default:
		return "unsupported"
	}
}

type file struct {
	path   string
	done   int64
	total  int64
	finish bool
}

type transfer struct {
	machine string
	role    Role
	path    string
	offset  int64
	total   int64
	done    int64
	started time.Time
	rate    Rate
	moved   time.Time
}

type State struct {
	Machines  []Machine
	transfers map[uint64]transfer
	files     map[string]file
	Failure   string
}

func (s State) Find(mac string, ip netip.Addr) (Machine, bool) {
	if mac == "" {
		return s.Resolve(ip)
	}
	i := slices.IndexFunc(s.Machines, func(m Machine) bool { return m.MAC == mac })
	if i < 0 {
		return Machine{}, false
	}
	return s.Machines[i], true
}

func (s State) Resolve(ip netip.Addr) (Machine, bool) {
	i := slices.IndexFunc(s.Machines, func(m Machine) bool { return m.IP == ip })
	if i < 0 {
		return Machine{}, false
	}
	return s.Machines[i], true
}

func (s State) Transfer(id uint64) (Machine, string, Stage, bool) {
	t, ok := s.transfers[id]
	if !ok {
		return Machine{}, "", Stage{}, false
	}
	i := slices.IndexFunc(s.Machines, func(m Machine) bool { return m.Key == t.machine })
	return s.Machines[i], t.path, Stage{Done: t.offset + t.done, Total: t.total}, true
}

func (s State) Busy() int {
	machines := map[string]bool{}
	for _, t := range s.transfers {
		machines[t.machine] = true
	}
	return len(machines)
}

func Reduce(s State, e Event) State {
	s.Machines = slices.Clone(s.Machines)
	s.transfers = maps.Clone(s.transfers)
	s.files = maps.Clone(s.files)
	if s.transfers == nil {
		s.transfers = map[uint64]transfer{}
		s.files = map[string]file{}
	}
	switch e := e.(type) {
	case MachineSeen:
		if !e.IP.IsValid() {
			s.restart(e.MAC)
		}
		s.seen(e.MAC, e.IP, e.Arch, true)
	case BootOffered:
		s.seen(e.MAC, e.IP, e.Arch, true)
	case UnsupportedArch:
		s.seen(e.MAC, netip.Addr{}, e.Arch, false)
	case TransferStarted:
		i, ok := s.owner(e)
		if !ok {
			break
		}
		s.transfers[e.ID] = transfer{machine: s.Machines[i].Key, role: e.Role, path: e.Path, offset: e.Offset, total: e.Total, started: e.Started, rate: NewRate(e.Started, 0), moved: e.Started}
		s.apply(e.ID, e.Started, Active, "")
	case TransferProgress:
		if t, ok := s.transfers[e.ID]; ok {
			if e.Done > t.done {
				t.moved = e.At
			}
			t.done = e.Done
			t.rate = t.rate.Add(e.At, e.Done)
			s.transfers[e.ID] = t
			s.apply(e.ID, e.At, Active, "")
		}
	case TransferFinished:
		s.apply(e.ID, e.At, Done, "")
		delete(s.transfers, e.ID)
	case TransferAborted:
		s.apply(e.ID, time.Time{}, Failed, e.Reason)
		delete(s.transfers, e.ID)
	case PreseedFetched:
		s.installerStarted(e.MAC, e.IP)
	case ServerFailed:
		s.Failure = e.Reason
	case FileMissing:
		s.identify(e.Path, e.IP)
	case ClientFailed:
	}
	return s
}

func (s *State) restart(mac string) {
	i := slices.IndexFunc(s.Machines, func(m Machine) bool { return m.MAC == mac })
	if i < 0 {
		return
	}
	old := s.Machines[i]
	s.Machines[i] = Machine{Key: old.Key, MAC: old.MAC, IP: old.IP}
	maps.DeleteFunc(s.transfers, func(_ uint64, t transfer) bool { return t.machine == old.Key })
	maps.DeleteFunc(s.files, func(k string, _ file) bool { return strings.HasPrefix(k, old.Key+" ") })
}

func (s *State) seen(mac string, ip netip.Addr, arch source.Arch, supported bool) {
	i := slices.IndexFunc(s.Machines, func(m Machine) bool { return m.MAC == mac })
	if ip.IsValid() && !ip.IsUnspecified() {
		if j := slices.IndexFunc(s.Machines, func(m Machine) bool { return m.MAC == "" && m.IP == ip }); j >= 0 && i < 0 {
			i = j
		}
	}
	if i < 0 {
		s.Machines = append(s.Machines, Machine{Key: mac})
		i = len(s.Machines) - 1
	}
	m := &s.Machines[i]
	m.MAC, m.Arch, m.ArchKnown, m.Supported = mac, arch, true, supported
	if ip.IsValid() && !ip.IsUnspecified() {
		s.own(m.Key, ip)
	}
}

var macLookup = regexp.MustCompile(`(?:^|/)(?:pxelinux\.cfg/|grub\.cfg-)01-((?:[0-9a-f]{2}-){5}[0-9a-f]{2})$`)

func (s *State) identify(path string, ip netip.Addr) {
	found := macLookup.FindStringSubmatch(path)
	if found == nil {
		return
	}
	mac := strings.ReplaceAll(found[1], "-", ":")
	if i := slices.IndexFunc(s.Machines, func(m Machine) bool { return m.MAC == mac }); i >= 0 {
		s.own(s.Machines[i].Key, ip)
	}
}

func (s *State) own(key string, ip netip.Addr) {
	var orphans []Machine
	s.Machines = slices.DeleteFunc(s.Machines, func(m Machine) bool {
		if m.Key == key || m.MAC != "" || m.IP != ip {
			return false
		}
		orphans = append(orphans, m)
		for id, t := range s.transfers {
			if t.machine == m.Key {
				t.machine = key
				s.transfers[id] = t
			}
		}
		return true
	})
	for i := range s.Machines {
		switch {
		case s.Machines[i].Key == key:
			for _, orphan := range orphans {
				s.adopt(&s.Machines[i], orphan)
			}
			s.Machines[i].IP = ip
		case s.Machines[i].IP == ip:
			s.Machines[i].IP = netip.Addr{}
		}
	}
}

func (s *State) adopt(m *Machine, orphan Machine) {
	for _, stage := range []struct{ to, from *Stage }{
		{&m.Loader, &orphan.Loader}, {&m.Kernel, &orphan.Kernel}, {&m.Initrd, &orphan.Initrd}, {&m.Modloop, &orphan.Modloop},
	} {
		if stage.from.Status != Pending {
			*stage.to = *stage.from
		}
	}
	for name, f := range maps.Clone(s.files) {
		if path, ok := strings.CutPrefix(name, orphan.Key+" "); ok {
			delete(s.files, name)
			s.files[m.Key+" "+path] = f
		}
	}
}

func (s *State) installerStarted(mac string, ip netip.Addr) {
	i := slices.IndexFunc(s.Machines, func(m Machine) bool {
		if mac != "" {
			return m.MAC == mac
		}
		return m.IP == ip
	})
	if i < 0 || s.Machines[i].Initrd.Status != Done {
		return
	}
	s.Machines[i].Started = true
	s.own(s.Machines[i].Key, ip)
}

func (s *State) owner(e TransferStarted) (int, bool) {
	at := func(match func(Machine) bool) int { return slices.IndexFunc(s.Machines, match) }
	if i := at(func(m Machine) bool { return e.MAC != "" && m.MAC == e.MAC }); i >= 0 {
		return s.moved(i, e.IP), true
	}
	if e.Role != RoleModloop || at(func(m Machine) bool { return m.IP == e.IP }) >= 0 {
		return s.byIP(e.IP), true
	}
	var waiting []int
	for i, m := range s.Machines {
		if m.Initrd.Status == Done && m.Modloop.Status == Pending {
			waiting = append(waiting, i)
		}
	}
	switch len(waiting) {
	case 0:
		return s.byIP(e.IP), true
	case 1:
		return s.moved(waiting[0], e.IP), true
	default:
		return 0, false
	}
}

func (s *State) moved(i int, ip netip.Addr) int {
	key := s.Machines[i].Key
	s.own(key, ip)
	return slices.IndexFunc(s.Machines, func(m Machine) bool { return m.Key == key })
}

func (s *State) byIP(ip netip.Addr) int {
	if i := slices.IndexFunc(s.Machines, func(m Machine) bool { return m.IP == ip }); i >= 0 {
		return i
	}
	s.Machines = append(s.Machines, Machine{Key: ip.String(), IP: ip, Supported: true})
	return len(s.Machines) - 1
}

func (s *State) apply(id uint64, at time.Time, status Status, problem string) {
	t, ok := s.transfers[id]
	if !ok || t.role == RoleOther {
		return
	}
	i := slices.IndexFunc(s.Machines, func(m Machine) bool { return m.Key == t.machine })
	if i < 0 {
		return
	}
	if t.role == RoleLoader {
		s.loader(i, t, status, problem)
		return
	}
	stage := &s.Machines[i].Kernel
	switch t.role {
	case RoleInitrd:
		stage = &s.Machines[i].Initrd
	case RoleModloop:
		stage = &s.Machines[i].Modloop
	}
	position := t.offset + t.done
	if status == Done {
		position = t.total
	}
	speed := stage.Speed
	if measured, ok := t.rate.Speed(at, t.done); ok && status != Done {
		speed = measured
	}
	if status == Done && position < stage.Done {
		return
	}
	*stage = Stage{Status: status, Done: position, Total: t.total, Speed: speed, Moved: t.moved, Problem: problem}
}

func (s *State) loader(i int, t transfer, status Status, problem string) {
	m := &s.Machines[i]
	key := m.Key + " " + t.path
	s.files[key] = file{path: t.path, done: t.offset + t.done, total: t.total, finish: status == Done}
	stage := Stage{Status: Done, Moved: t.moved, Problem: problem}
	for k, f := range s.files {
		if !strings.HasPrefix(k, m.Key+" ") {
			continue
		}
		done := f.done
		if f.finish {
			done = f.total
		} else {
			stage.Status = Active
		}
		stage.Done += done
		stage.Total += f.total
	}
	if status == Failed {
		stage.Status = Failed
	}
	m.Loader = stage
}
