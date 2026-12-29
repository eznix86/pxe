package boot

import (
	"bytes"
	"fmt"
	"net/http"
	"net/netip"
	"regexp"
	"strings"
	"time"

	"github.com/eznix86/pxe/internal/event"
)

const progressEvery = 200 * time.Millisecond

type meter struct {
	http.ResponseWriter
	s      *Server
	start  event.TransferStarted
	status int
	done   int64
	last   time.Time
}

func (m *meter) WriteHeader(status int) {
	m.status = status
	m.ResponseWriter.WriteHeader(status)
}

func (m *meter) Write(p []byte) (int, error) {
	if m.status >= http.StatusMultipleChoices {
		return m.ResponseWriter.Write(p)
	}
	if m.start.ID == 0 {
		var end, total int64
		_, _ = fmt.Sscanf(m.Header().Get("Content-Range"), "bytes %d-%d/%d", &m.start.Offset, &end, &total)
		m.start.ID, m.start.Started = m.s.ids.Add(1), time.Now()
		m.s.emit(m.start)
	}
	n, err := m.ResponseWriter.Write(p)
	m.done += int64(n)
	if now := time.Now(); now.Sub(m.last) >= progressEvery {
		m.last = now
		m.s.emit(event.TransferProgress{ID: m.start.ID, Done: m.done, At: now})
	}
	return n, err
}

var macPattern = regexp.MustCompile(`^([0-9a-f]{2}:){5}[0-9a-f]{2}$`)

func preseedRequest(name string) (file, mac string, ok bool) {
	file, mac, _ = strings.Cut(name, "/")
	return file, mac, file == preseedPath
}

const macSegment = "mac-"

func modloopRequest(name, modloop string) (mac, file string) {
	first, rest, _ := strings.Cut(name, "/")
	mac, ok := strings.CutPrefix(first, macSegment)
	if !ok || rest != modloop || (mac != "" && !macPattern.MatchString(mac)) {
		return "", name
	}
	return mac, rest
}

func (s *Server) serveHTTP(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet && r.Method != http.MethodHead {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	from, err := netip.ParseAddrPort(r.RemoteAddr)
	if err != nil {
		http.Error(w, "bad address", http.StatusBadRequest)
		return
	}
	ip := from.Addr().Unmap()
	name, err := cleanPath(r.URL.Path)
	if err != nil {
		http.Error(w, err.Error(), http.StatusForbidden)
		return
	}
	if preseedName, mac, ok := preseedRequest(name); ok && !s.cfg.Prefill.Empty() {
		name = preseedName
		if mac != "" && !macPattern.MatchString(mac) {
			http.NotFound(w, r)
			return
		}
		http.ServeContent(w, r, name, time.Time{}, bytes.NewReader(s.cfg.Prefill.Render()))
		if r.Method == http.MethodGet {
			s.emit(event.PreseedFetched{IP: ip, MAC: mac})
		}
		return
	}
	var machine string
	if l := s.cfg.Layout; l.Modloop != "" {
		machine, name = modloopRequest(name, l.Modloop)
	}
	file, size, err := s.tree.open(name)
	if err != nil {
		s.emit(event.FileMissing{IP: ip, Proto: event.HTTP, Path: name})
		http.NotFound(w, r)
		return
	}
	defer func() { _ = file.Close() }()
	w.Header().Set("Content-Type", "application/octet-stream")
	m := &meter{ResponseWriter: w, s: s, start: event.TransferStarted{IP: ip, MAC: machine, Proto: event.HTTP, Path: name, Role: role(s.cfg.Layout, name), Total: size}}
	http.ServeContent(m, r, name, time.Time{}, file)
	if m.start.ID == 0 {
		return
	}
	switch {
	case m.start.Offset+m.done >= size:
		s.emit(event.TransferFinished{ID: m.start.ID, At: time.Now()})
	case fmt.Sprint(m.done) != w.Header().Get("Content-Length"):
		s.emit(event.TransferAborted{ID: m.start.ID, Reason: "connection closed"})
	default:
		s.emit(event.TransferProgress{ID: m.start.ID, Done: m.done, At: time.Now()})
	}
}
