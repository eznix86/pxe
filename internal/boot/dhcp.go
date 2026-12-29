package boot

import (
	"net"
	"net/netip"
	"strconv"
	"strings"

	"github.com/insomniacslk/dhcp/dhcpv4"

	"github.com/eznix86/pxe/internal/event"
	"github.com/eznix86/pxe/internal/source"
)

const pxeClass = "PXEClient"

var bypassDiscovery = []byte{6, 1, 8, 255}

func (s *Server) serveDHCP(conn *net.UDPConn, handle func(*dhcpv4.DHCPv4, netip.AddrPort)) {
	buf := make([]byte, 4096)
	for {
		n, from, err := conn.ReadFromUDPAddrPort(buf)
		if err != nil {
			s.fail(err)
			return
		}
		req, err := dhcpv4.FromBytes(buf[:n])
		if err != nil || req.OpCode != dhcpv4.OpcodeBootRequest || !strings.HasPrefix(req.ClassIdentifier(), pxeClass) {
			continue
		}
		handle(req, from)
	}
}

func clientArch(req *dhcpv4.DHCPv4) (source.Arch, bool) {
	if archs := req.ClientArch(); len(archs) > 0 {
		return source.Arch(archs[0]), true
	}
	_, rest, _ := strings.Cut(req.ClassIdentifier(), "Arch:")
	code, _, _ := strings.Cut(rest, ":")
	n, err := strconv.ParseUint(code, 10, 16)
	return source.Arch(n), err == nil
}

func requestedIP(req *dhcpv4.DHCPv4) netip.Addr {
	ip := req.RequestedIPAddress()
	if ip == nil || ip.IsUnspecified() {
		ip = req.ClientIPAddr
	}
	addr, _ := netip.AddrFromSlice(ip.To4())
	return addr
}

func (s *Server) onDHCP(req *dhcpv4.DHCPv4, _ netip.AddrPort) {
	arch, ok := clientArch(req)
	if !ok {
		return
	}
	mac := req.ClientHWAddr.String()
	file, supported := s.cfg.Layout.BootFiles[arch]
	switch req.MessageType() {
	case dhcpv4.MessageTypeRequest:
		if supported {
			s.emit(event.MachineSeen{MAC: mac, IP: requestedIP(req), Arch: arch})
		}
		return
	case dhcpv4.MessageTypeDiscover:
	default:
		return
	}
	if !supported {
		s.emit(event.UnsupportedArch{MAC: mac, Arch: arch})
		return
	}
	offer, err := s.reply(req, dhcpv4.MessageTypeOffer)
	if err != nil {
		s.emit(event.ClientFailed{MAC: mac, Reason: "build the offer: " + err.Error()})
		return
	}
	if arch == source.ArchBIOS {
		offer.UpdateOption(dhcpv4.OptGeneric(dhcpv4.OptionVendorSpecificInformation, bypassDiscovery))
		s.setBootFile(offer, file)
	}
	s.emit(event.MachineSeen{MAC: mac, Arch: arch})
	if _, err := s.dhcp.WriteToUDPAddrPort(offer.ToBytes(), s.cfg.OfferTo); err != nil {
		s.emit(event.ClientFailed{MAC: mac, Reason: "send the offer: " + err.Error()})
	}
}

func (s *Server) onPXE(req *dhcpv4.DHCPv4, from netip.AddrPort) {
	if t := req.MessageType(); t != dhcpv4.MessageTypeRequest && t != dhcpv4.MessageTypeInform {
		return
	}
	arch, ok := clientArch(req)
	if !ok {
		return
	}
	mac := req.ClientHWAddr.String()
	file, supported := s.cfg.Layout.BootFiles[arch]
	if !supported {
		s.emit(event.UnsupportedArch{MAC: mac, Arch: arch})
		return
	}
	ack, err := s.reply(req, dhcpv4.MessageTypeAck)
	if err != nil {
		s.emit(event.ClientFailed{MAC: mac, Reason: "build the boot reply: " + err.Error()})
		return
	}
	ack.ClientIPAddr = req.ClientIPAddr
	s.setBootFile(ack, file)
	s.emit(event.BootOffered{MAC: mac, IP: from.Addr().Unmap(), Arch: arch, File: file})
	if _, err := s.pxe.WriteToUDPAddrPort(ack.ToBytes(), from); err != nil {
		s.emit(event.ClientFailed{MAC: mac, Reason: "send the boot reply: " + err.Error()})
	}
}

func (s *Server) reply(req *dhcpv4.DHCPv4, kind dhcpv4.MessageType) (*dhcpv4.DHCPv4, error) {
	ip := net.IP(s.cfg.ServerIP.AsSlice())
	mods := []dhcpv4.Modifier{
		dhcpv4.WithMessageType(kind),
		dhcpv4.WithOption(dhcpv4.OptServerIdentifier(ip)),
		dhcpv4.WithOption(dhcpv4.OptClassIdentifier(pxeClass)),
	}
	if uuid := req.GetOneOption(dhcpv4.OptionClientMachineIdentifier); uuid != nil {
		mods = append(mods, dhcpv4.WithOption(dhcpv4.OptGeneric(dhcpv4.OptionClientMachineIdentifier, uuid)))
	}
	out, err := dhcpv4.NewReplyFromRequest(req, mods...)
	if err != nil {
		return nil, err
	}
	out.ServerIPAddr = ip
	return out, nil
}

func (s *Server) setBootFile(p *dhcpv4.DHCPv4, file string) {
	p.ServerHostName = s.cfg.ServerIP.String()
	p.BootFileName = file
}
