package source

import (
	"context"
	"fmt"
	"net/http"
	"regexp"
	"strings"
)

type Debian struct {
	Mirror string
}

const debianDir = "debian-installer/amd64/"

func debianLayout() Layout {
	return Layout{
		BootFiles: map[Arch]string{
			ArchBIOS:      "pxelinux.0",
			ArchUEFI64:    debianDir + "bootnetx64.efi",
			ArchUEFI64Alt: debianDir + "bootnetx64.efi",
		},
		GrubConfig: debianDir + "grub/grub.cfg",
		Loaders:    []string{"bootnetx64.efi", "grubx64.efi", "pxelinux.0"},
		Kernel:     debianDir + "linux",
		Initrd:     debianDir + "initrd.gz",
		InitrdName: "installer",
	}
}

var (
	debianVersion  = regexp.MustCompile(`^\d{1,3}$`)
	codenameFormat = regexp.MustCompile(`^[a-z]{0,32}$`)
)

func (d Debian) Name() string  { return "debian" }
func (d Debian) Title() string { return "Debian" }
func (d Debian) Window() int   { return 0 }

func (d Debian) Builtin() []Offer {
	return []Offer{{Version: "12", Codename: "bookworm"}, {Version: "13", Codename: "trixie"}}
}

func (d Debian) Entry(o Offer) (Entry, bool) {
	if !debianVersion.MatchString(o.Version) || !codenameFormat.MatchString(o.Codename) {
		return Entry{}, false
	}
	title := "Debian " + o.Version + " netboot installer"
	if o.Codename != "" {
		title = "Debian " + o.Version + " (" + o.Codename + ") netboot installer"
	}
	return Entry{
		Ref:     "debian:" + o.Version,
		Title:   title,
		Prefill: true,
		Layout:  debianLayout(),
		Resolve: func(ctx context.Context, client *http.Client) (Release, error) {
			if o.Codename == "" {
				return Release{}, fmt.Errorf("the codename of debian:%s is not known: run `pxe search --refresh`: %w", o.Version, errUnusable)
			}
			return d.release(ctx, client, o.Codename, nil)
		},
	}, true
}

func releaseField(release, key string) string {
	for line := range strings.SplitSeq(release, "\n") {
		if value, ok := strings.CutPrefix(line, key+": "); ok {
			return strings.TrimSpace(value)
		}
	}
	return ""
}

func (d Debian) Candidates(ctx context.Context, client *http.Client) ([]Offer, error) {
	var offers []Offer
	for _, suite := range []string{"stable", "oldstable"} {
		url := d.Mirror + "/dists/" + suite + "/Release"
		release, err := text(ctx, client, url)
		if err != nil {
			return nil, err
		}
		point, codename := releaseField(release, "Version"), releaseField(release, "Codename")
		major, _, _ := strings.Cut(point, ".")
		if !versionPattern.MatchString(point) || !debianVersion.MatchString(major) || codename == "" || !codenameFormat.MatchString(codename) {
			return nil, fmt.Errorf("no usable version in %s: %w", url, errUnusable)
		}
		offers = append(offers, Offer{Version: major, Codename: codename, Latest: point})
	}
	return offers, nil
}

func (d Debian) Loader() *Entry {
	return &Entry{
		Ref: "debian:13",
		Resolve: func(ctx context.Context, client *http.Client) (Release, error) {
			return d.release(ctx, client, "trixie", &Unpack{Keep: map[string]string{
				debianDir + "bootnetx64.efi":           debianDir + "bootnetx64.efi",
				debianDir + "grubx64.efi":              debianDir + "grubx64.efi",
				debianDir + "pxelinux.0":               "pxelinux.0",
				debianDir + "boot-screens/ldlinux.c32": "ldlinux.c32",
			}})
		},
	}
}

func (d Debian) release(ctx context.Context, client *http.Client, codename string, unpack *Unpack) (Release, error) {
	images := d.Mirror + "/dists/" + codename + "/main/installer-amd64/current/images"
	listing, err := text(ctx, client, images+"/SHA256SUMS")
	if err != nil {
		return Release{}, err
	}
	sum, err := published(checksumList(listing), "./netboot/netboot.tar.gz", images+"/SHA256SUMS")
	if err != nil {
		return Release{}, err
	}
	layout := Layout{}
	if unpack == nil {
		unpack, layout = &Unpack{}, debianLayout()
	}
	return Release{
		Files:  []File{{URL: images + "/netboot/netboot.tar.gz", SHA256: sum, Unpack: unpack}},
		Layout: layout,
	}, nil
}
