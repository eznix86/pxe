package netif

import (
	"context"
	"errors"
	"fmt"
	"net"
	"net/netip"
	"syscall"
)

func ListenUDP(ip netip.Addr, port int, device string) (*net.UDPConn, error) {
	var config net.ListenConfig
	if device != "" {
		config.Control = bindToDevice(device)
	}
	conn, err := config.ListenPacket(context.Background(), "udp4", netip.AddrPortFrom(ip, uint16(port)).String())
	if err != nil {
		return nil, Explain(port, "udp", err)
	}
	return conn.(*net.UDPConn), nil
}

func DialUDP(local netip.Addr, remote netip.AddrPort, device string) (*net.UDPConn, error) {
	dialer := net.Dialer{LocalAddr: net.UDPAddrFromAddrPort(netip.AddrPortFrom(local, 0))}
	if device != "" {
		dialer.Control = bindToDevice(device)
	}
	conn, err := dialer.Dial("udp4", remote.String())
	if err != nil {
		return nil, err
	}
	return conn.(*net.UDPConn), nil
}

func Explain(port int, proto string, err error) error {
	switch {
	case errors.Is(err, syscall.EADDRINUSE):
		return fmt.Errorf("port %d/%s is already in use: another boot server (for example dnsmasq) is probably running: %w", port, proto, err)
	case errors.Is(err, syscall.EACCES), errors.Is(err, syscall.EPERM):
		return fmt.Errorf("not allowed to open port %d/%s: %s: %w", port, proto, privilegeHint, err)
	default:
		return fmt.Errorf("open port %d/%s: %w", port, proto, err)
	}
}
