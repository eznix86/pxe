package boot

import (
	"context"
	"errors"
	"net"
	"net/http"
	"net/netip"
	"os"
	"sync"
	"sync/atomic"
	"time"

	"github.com/eznix86/pxe/internal/event"
	"github.com/eznix86/pxe/internal/netif"
	"github.com/eznix86/pxe/internal/preseed"
	"github.com/eznix86/pxe/internal/source"
)

type Ports struct{ DHCP, PXE, TFTP, HTTP int }

var StandardPorts = Ports{DHCP: 67, PXE: 4011, TFTP: 69}

var broadcast = netip.MustParseAddrPort("255.255.255.255:68")

type Config struct {
	Dirs     []string
	Layout   source.Layout
	ServerIP netip.Addr
	ListenIP netip.Addr
	Device   string
	Ports    Ports
	OfferTo  netip.AddrPort
	Prefill  preseed.Prefill
}

type Server struct {
	cfg    Config
	ctx    context.Context
	cancel context.CancelFunc
	events chan event.Event
	wg     sync.WaitGroup
	ids    atomic.Uint64
	tree   tree

	transfers sessions

	closing sync.RWMutex
	closed  bool

	dhcp, pxe, tftp *net.UDPConn
	httpListener    net.Listener
	http            *http.Server
}

func Start(cfg Config) (_ *Server, err error) {
	if !cfg.OfferTo.IsValid() {
		cfg.OfferTo = broadcast
	}
	cfg.OfferTo = unmap(cfg.OfferTo)
	s := &Server{cfg: cfg, events: make(chan event.Event, 512)}
	s.ctx, s.cancel = context.WithCancel(context.Background())
	defer func() {
		if err != nil {
			s.release()
		}
	}()
	for _, dir := range cfg.Dirs {
		root, err := os.OpenRoot(dir)
		if err != nil {
			return nil, err
		}
		s.tree.roots = append(s.tree.roots, root)
	}
	if s.dhcp, err = netif.ListenUDP(cfg.ListenIP, cfg.Ports.DHCP, cfg.Device); err != nil {
		return nil, err
	}
	if s.pxe, err = netif.ListenUDP(cfg.ListenIP, cfg.Ports.PXE, cfg.Device); err != nil {
		return nil, err
	}
	if s.tftp, err = netif.ListenUDP(cfg.ListenIP, cfg.Ports.TFTP, cfg.Device); err != nil {
		return nil, err
	}
	address := netip.AddrPortFrom(cfg.ListenIP, uint16(cfg.Ports.HTTP)).String()
	if s.httpListener, err = net.Listen("tcp4", address); err != nil {
		return nil, netif.Explain(cfg.Ports.HTTP, "tcp", err)
	}
	advertised := netip.AddrPortFrom(cfg.ServerIP, s.HTTPAddr().Port())
	s.tree.virtual = menus(cfg.Layout, advertised)
	s.tree.rewrite = rewriter(cfg.Layout, advertised, cfg.Prefill)
	s.http = &http.Server{Handler: http.HandlerFunc(s.serveHTTP), ReadHeaderTimeout: 30 * time.Second}

	s.spawn(func() { s.serveDHCP(s.dhcp, s.onDHCP) })
	s.spawn(func() { s.serveDHCP(s.pxe, s.onPXE) })
	s.spawn(s.serveTFTP)
	s.spawn(func() {
		if err := s.http.Serve(s.httpListener); !errors.Is(err, http.ErrServerClosed) {
			s.fail(err)
		}
	})
	return s, nil
}

func (s *Server) Events() <-chan event.Event { return s.events }

func (s *Server) DHCPAddr() netip.AddrPort { return udpAddr(s.dhcp) }
func (s *Server) PXEAddr() netip.AddrPort  { return udpAddr(s.pxe) }
func (s *Server) TFTPAddr() netip.AddrPort { return udpAddr(s.tftp) }
func (s *Server) HTTPAddr() netip.AddrPort {
	return unmap(s.httpListener.Addr().(*net.TCPAddr).AddrPort())
}

func udpAddr(c *net.UDPConn) netip.AddrPort { return unmap(c.LocalAddr().(*net.UDPAddr).AddrPort()) }

func unmap(a netip.AddrPort) netip.AddrPort { return netip.AddrPortFrom(a.Addr().Unmap(), a.Port()) }

func (s *Server) Close() {
	s.release()
	s.wg.Wait()
	s.closing.Lock()
	defer s.closing.Unlock()
	s.closed = true
	close(s.events)
}

func (s *Server) release() {
	s.cancel()
	for _, c := range []*net.UDPConn{s.dhcp, s.pxe, s.tftp} {
		if c != nil {
			_ = c.Close()
		}
	}
	if s.http != nil {
		_ = s.http.Close()
	}
	if s.httpListener != nil {
		_ = s.httpListener.Close()
	}
	for _, root := range s.tree.roots {
		_ = root.Close()
	}
}

func (s *Server) spawn(f func()) {
	s.wg.Go(func() {
		f()
	})
}

func (s *Server) emit(e event.Event) {
	s.closing.RLock()
	defer s.closing.RUnlock()
	if s.closed {
		return
	}
	if _, lossy := e.(event.TransferProgress); lossy {
		select {
		case s.events <- e:
		default:
		}
		return
	}
	select {
	case s.events <- e:
	case <-s.ctx.Done():
	}
}

func (s *Server) fail(err error) {
	if s.ctx.Err() == nil {
		s.emit(event.ServerFailed{Reason: err.Error()})
	}
}
