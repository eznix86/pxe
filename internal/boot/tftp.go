package boot

import (
	"encoding/binary"
	"errors"
	"io"
	"net"
	"net/netip"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/eznix86/pxe/internal/event"
	"github.com/eznix86/pxe/internal/netif"
)

const (
	opRead   = 1
	opData   = 3
	opAck    = 4
	opError  = 5
	opOptAck = 6

	errNotFound  = 1
	errAccess    = 2
	errIllegalOp = 4

	defaultBlock = 512
	maxBlock     = 1468
	maxWindow    = 16
	retries      = 5

	maxSessions      = 64
	maxSessionsPerIP = 8
)

var tftpTimeout = time.Second

type sessions struct {
	mu     sync.Mutex
	active map[netip.AddrPort]bool
}

var (
	errDuplicate = errors.New("request is already being served")
	errBusy      = errors.New("too many transfers at once")
)

func (s *sessions) acquire(client netip.AddrPort) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.active[client] {
		return errDuplicate
	}
	same := 0
	for other := range s.active {
		if other.Addr() == client.Addr() {
			same++
		}
	}
	if same >= maxSessionsPerIP || len(s.active) >= maxSessions {
		return errBusy
	}
	if s.active == nil {
		s.active = map[netip.AddrPort]bool{}
	}
	s.active[client] = true
	return nil
}

func (s *sessions) release(client netip.AddrPort) {
	s.mu.Lock()
	defer s.mu.Unlock()
	delete(s.active, client)
}

func (s *Server) serveTFTP() {
	buf := make([]byte, 1500)
	for {
		n, from, err := s.tftp.ReadFromUDPAddrPort(buf)
		if err != nil {
			s.fail(err)
			return
		}
		if n < 2 {
			continue
		}
		if binary.BigEndian.Uint16(buf) != opRead {
			_, _ = s.tftp.WriteToUDPAddrPort(tftpError(errIllegalOp, "read only server"), from)
			continue
		}
		fields := strings.Split(string(buf[2:n]), "\x00")
		if len(fields) < 3 {
			continue
		}
		if err := s.transfers.acquire(from); err != nil {
			if errors.Is(err, errBusy) {
				_, _ = s.tftp.WriteToUDPAddrPort(tftpError(0, err.Error()), from)
				s.emit(event.ClientFailed{IP: from.Addr().Unmap(), Reason: err.Error()})
			}
			continue
		}
		s.spawn(func() {
			defer s.transfers.release(from)
			s.send(from, fields[0], fields[2:])
		})
	}
}

func tftpError(code uint16, message string) []byte {
	b := binary.BigEndian.AppendUint16(nil, opError)
	b = binary.BigEndian.AppendUint16(b, code)
	return append(append(b, message...), 0)
}

type options struct {
	block, window int
	ack           []byte
}

func negotiate(raw []string, size int64) options {
	o := options{block: defaultBlock, window: 1}
	ack := binary.BigEndian.AppendUint16(nil, opOptAck)
	add := func(name string, value int64) {
		ack = append(append(ack, name...), 0)
		ack = append(strconv.AppendInt(ack, value, 10), 0)
	}
	for i := 0; i+1 < len(raw); i += 2 {
		name := strings.ToLower(raw[i])
		n, err := strconv.Atoi(raw[i+1])
		if err != nil {
			continue
		}
		switch {
		case name == "blksize" && n >= 8:
			o.block = min(n, maxBlock)
			add(name, int64(o.block))
		case name == "windowsize" && n >= 1:
			o.window = min(n, maxWindow)
			add(name, int64(o.window))
		case name == "tsize":
			add(name, size)
		}
	}
	if len(ack) > 2 {
		o.ack = ack
	}
	return o
}

type session struct {
	conn *net.UDPConn
	buf  [1500]byte
}

var errClientStopped = errors.New("client stopped the transfer")

func (t *session) readAck(deadline time.Time) (uint16, error) {
	if err := t.conn.SetReadDeadline(deadline); err != nil {
		return 0, err
	}
	for {
		n, err := t.conn.Read(t.buf[:])
		if err != nil {
			return 0, err
		}
		if n < 4 {
			continue
		}
		switch binary.BigEndian.Uint16(t.buf[:]) {
		case opAck:
			return binary.BigEndian.Uint16(t.buf[2:]), nil
		case opError:
			return 0, errClientStopped
		}
	}
}

func timedOut(err error) bool {
	var ne net.Error
	return errors.As(err, &ne) && ne.Timeout()
}

func (t *session) handshake(oack []byte) error {
	for range retries {
		if _, err := t.conn.Write(oack); err != nil {
			return err
		}
		block, err := t.readAck(time.Now().Add(tftpTimeout))
		if timedOut(err) || (err == nil && block != 0) {
			continue
		}
		return err
	}
	return errors.New("client did not answer")
}

func (s *Server) dialClient(client netip.AddrPort) (*net.UDPConn, error) {
	return netif.DialUDP(s.cfg.ServerIP, unmap(client), s.cfg.Device)
}

func (s *Server) send(client netip.AddrPort, requested string, rawOptions []string) {
	conn, err := s.dialClient(client)
	if err != nil {
		s.emit(event.ClientFailed{IP: client.Addr().Unmap(), Reason: "open a transfer: " + err.Error()})
		return
	}
	defer func() { _ = conn.Close() }()
	stop := make(chan struct{})
	defer close(stop)
	go func() {
		select {
		case <-s.ctx.Done():
			_ = conn.Close()
		case <-stop:
		}
	}()

	ip := client.Addr().Unmap()
	name, err := cleanPath(requested)
	if err != nil {
		_, _ = conn.Write(tftpError(errAccess, "access violation"))
		s.emit(event.FileMissing{IP: ip, Proto: event.TFTP, Path: requested})
		return
	}
	file, size, err := s.tree.open(name)
	if err != nil {
		_, _ = conn.Write(tftpError(errNotFound, "file not found"))
		s.emit(event.FileMissing{IP: ip, Proto: event.TFTP, Path: name})
		return
	}
	defer func() { _ = file.Close() }()

	o := negotiate(rawOptions, size)
	t := &session{conn: conn}
	if o.ack != nil && t.handshake(o.ack) != nil {
		return
	}
	start := event.TransferStarted{ID: s.ids.Add(1), IP: ip, Proto: event.TFTP, Path: name, Role: role(s.cfg.Layout, name), Total: size, Started: time.Now()}
	s.emit(start)
	if err := s.sendBlocks(t, file, size, o, start.ID); err != nil {
		s.emit(event.TransferAborted{ID: start.ID, Reason: err.Error()})
		return
	}
	s.emit(event.TransferFinished{ID: start.ID, At: time.Now()})
}

func unlessAllSent(sent, last int64, err error) error {
	if sent == last {
		return nil
	}
	return err
}

func (s *Server) sendBlocks(t *session, file io.ReaderAt, size int64, o options, id uint64) error {
	last := size/int64(o.block) + 1
	packet := make([]byte, 4+o.block)
	w := window{size: o.window, resent: -1}
	var reported time.Time
	for w.acked < last {
		end := min(w.acked+int64(w.size), last)
		if sent, err := t.writeWindow(packet, file, w.acked, end); err != nil {
			return unlessAllSent(sent, last, err)
		}
		if sent, err := t.awaitAck(&w, end); err != nil {
			return unlessAllSent(sent, last, err)
		}
		if now := time.Now(); now.Sub(reported) >= progressEvery {
			reported = now
			s.emit(event.TransferProgress{ID: id, Done: min(w.acked*int64(o.block), size), At: now})
		}
	}
	return nil
}

func (t *session) writeWindow(packet []byte, file io.ReaderAt, acked, end int64) (int64, error) {
	blockSize := int64(len(packet) - 4)
	for block := acked + 1; block <= end; block++ {
		binary.BigEndian.PutUint16(packet, opData)
		binary.BigEndian.PutUint16(packet[2:], uint16(block))
		n, err := file.ReadAt(packet[4:], (block-1)*blockSize)
		if err != nil && !errors.Is(err, io.EOF) {
			return 0, err
		}
		if _, err := t.conn.Write(packet[:4+n]); err != nil {
			return block, err
		}
	}
	return end, nil
}

type window struct {
	size          int
	acked, resent int64
	tries         int
}

func (w *window) accept(ack uint16, end int64) bool {
	advance := int64(ack - uint16(w.acked))
	if advance == 0 && w.size > 1 && w.resent != w.acked {
		w.resent = w.acked
		return true
	}
	if advance > 0 && advance <= end-w.acked {
		w.acked, w.tries = w.acked+advance, 0
		return true
	}
	return false
}

func (t *session) awaitAck(w *window, end int64) (int64, error) {
	deadline := time.Now().Add(tftpTimeout)
	for {
		ack, err := t.readAck(deadline)
		switch {
		case timedOut(err):
			if w.tries++; w.tries >= retries {
				return end, errors.New("client stopped answering")
			}
			return end, nil
		case errors.Is(err, errClientStopped):
			return 0, err
		case err != nil:
			return end, err
		case w.accept(ack, end):
			return end, nil
		}
	}
}
