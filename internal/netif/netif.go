package netif

import (
	"errors"
	"fmt"
	"net"
	"net/netip"
	"slices"
	"strings"
)

type Interface struct {
	Name string
	IP   netip.Addr
}

func (i Interface) String() string { return fmt.Sprintf("%s (%s)", i.Name, i.IP) }

type candidate struct {
	Interface
	flags net.Flags
	mac   bool
}

func (c candidate) lan() bool {
	const needed = net.FlagUp | net.FlagBroadcast
	return c.flags&needed == needed && c.flags&(net.FlagLoopback|net.FlagPointToPoint) == 0 && c.mac && !c.IP.IsLinkLocalUnicast()
}

func Choose(name string) (Interface, error) {
	all, err := candidates()
	if err != nil {
		return Interface{}, err
	}
	if name == "" {
		return pick(all, defaultRouteAddress())
	}
	i := slices.IndexFunc(all, func(c candidate) bool { return c.Name == name })
	if i < 0 {
		return Interface{}, fmt.Errorf("interface %s does not exist or has no IPv4 address", name)
	}
	return all[i].Interface, nil
}

func Usable() ([]Interface, error) {
	all, err := candidates()
	if err != nil {
		return nil, err
	}
	return lans(all), nil
}

func lans(all []candidate) []Interface {
	var out []Interface
	for _, c := range all {
		if c.lan() && !slices.ContainsFunc(out, func(i Interface) bool { return i.Name == c.Name }) {
			out = append(out, c.Interface)
		}
	}
	return out
}

func pick(all []candidate, route netip.Addr) (Interface, error) {
	if i := slices.IndexFunc(all, func(c candidate) bool { return c.IP == route && c.lan() }); i >= 0 {
		return all[i].Interface, nil
	}
	usable := lans(all)
	switch len(usable) {
	case 0:
		return Interface{}, errors.New("no usable LAN interface found: use --interface")
	case 1:
		return usable[0], nil
	}
	names := make([]string, len(usable))
	for i, u := range usable {
		names[i] = u.String()
	}
	return Interface{}, fmt.Errorf("the default route is not a LAN interface and there are several: %s: choose one with --interface (key i in the TUI)", strings.Join(names, ", "))
}

func defaultRouteAddress() netip.Addr {
	conn, err := net.Dial("udp4", "192.0.2.1:9")
	if err != nil {
		return netip.Addr{}
	}
	defer func() { _ = conn.Close() }()
	return conn.LocalAddr().(*net.UDPAddr).AddrPort().Addr().Unmap()
}

func candidates() ([]candidate, error) {
	all, err := net.Interfaces()
	if err != nil {
		return nil, err
	}
	var out []candidate
	for _, iface := range all {
		addrs, err := iface.Addrs()
		if err != nil {
			return nil, err
		}
		for _, a := range addrs {
			prefix, err := netip.ParsePrefix(a.String())
			if err == nil && prefix.Addr().Is4() {
				out = append(out, candidate{Interface{iface.Name, prefix.Addr()}, iface.Flags, len(iface.HardwareAddr) > 0})
			}
		}
	}
	return out, nil
}
