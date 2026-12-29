package source

import (
	"context"
	"fmt"
	"net/http"
	"regexp"
)

type ArchLinux struct {
	Mirror string
	Loader *Entry
}

var archISO = regexp.MustCompile(`archlinux-(\d{4}\.\d{2}\.\d{2})-x86_64\.iso`)

const (
	archKernel = "arch/boot/x86_64/vmlinuz-linux"
	archInitrd = "arch/boot/x86_64/initramfs-linux.img"
)

func archLayout() Layout { return borrowedLayout(archKernel, archInitrd, "initramfs") }

func (a ArchLinux) Name() string     { return "arch" }
func (a ArchLinux) Title() string    { return "Arch Linux" }
func (a ArchLinux) Window() int      { return 0 }
func (a ArchLinux) Builtin() []Offer { return []Offer{{Version: latest}} }

func (a ArchLinux) Entry(o Offer) (Entry, bool) {
	if o.Version != latest {
		return Entry{}, false
	}
	return Entry{
		Ref:     "arch:latest",
		Title:   "Arch Linux live system, latest release",
		Notes:   []string{secureBootOff, "root image goes into RAM"},
		Layout:  archLayout(),
		Loader:  a.Loader,
		Resolve: a.release,
	}, true
}

func (a ArchLinux) Candidates(context.Context, *http.Client) ([]Offer, error) {
	return a.Builtin(), nil
}

func (a ArchLinux) release(ctx context.Context, client *http.Client) (Release, error) {
	listing, err := text(ctx, client, a.Mirror+"/latest/sha256sums.txt")
	if err != nil {
		return Release{}, err
	}
	m := archISO.FindStringSubmatch(listing)
	if m == nil {
		return Release{}, fmt.Errorf("no release listed in %s/latest/sha256sums.txt: %w", a.Mirror, errUnusable)
	}
	base := a.Mirror + "/" + m[1] + "/"
	layout := archLayout()
	layout.Menu = &Menu{Title: "Arch Linux " + m[1], Args: []string{"archisobasedir=arch", "archiso_http_srv=" + base, "ip=dhcp", "cms_verify=y"}}
	return Release{
		Version: m[1],
		Files:   []File{{Path: archKernel, URL: base + archKernel}, {Path: archInitrd, URL: base + archInitrd}},
		Layout:  layout,
	}, nil
}
