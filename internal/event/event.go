package event

import (
	"net/netip"
	"time"

	"github.com/eznix86/pxe/internal/source"
)

type Event interface{ sealed() }

type Proto string

const (
	TFTP Proto = "tftp"
	HTTP Proto = "http"
)

type Role int

const (
	RoleOther Role = iota
	RoleLoader
	RoleKernel
	RoleInitrd
	RoleModloop
)

type MachineSeen struct {
	MAC  string
	IP   netip.Addr
	Arch source.Arch
}

type BootOffered struct {
	MAC  string
	IP   netip.Addr
	Arch source.Arch
	File string
}

type UnsupportedArch struct {
	MAC  string
	Arch source.Arch
}

type TransferStarted struct {
	ID      uint64
	IP      netip.Addr
	MAC     string
	Proto   Proto
	Path    string
	Role    Role
	Offset  int64
	Total   int64
	Started time.Time
}

type TransferProgress struct {
	ID   uint64
	Done int64
	At   time.Time
}

type TransferFinished struct {
	ID uint64
	At time.Time
}

type TransferAborted struct {
	ID     uint64
	Reason string
}

type FileMissing struct {
	IP    netip.Addr
	Proto Proto
	Path  string
}

type PreseedFetched struct {
	IP  netip.Addr
	MAC string
}

type ClientFailed struct {
	IP     netip.Addr
	MAC    string
	Reason string
}

type ServerFailed struct{ Reason string }

func (MachineSeen) sealed()      {}
func (BootOffered) sealed()      {}
func (UnsupportedArch) sealed()  {}
func (TransferStarted) sealed()  {}
func (TransferProgress) sealed() {}
func (TransferFinished) sealed() {}
func (TransferAborted) sealed()  {}
func (FileMissing) sealed()      {}
func (PreseedFetched) sealed()   {}
func (ServerFailed) sealed()     {}
func (ClientFailed) sealed()     {}
