package source

import (
	"context"
	"fmt"
	"net/http"
	"regexp"
)

type OpenSUSE struct {
	Mirror string
	Loader *Entry
}

const (
	suseKernel = "boot/x86_64/loader/linux"
	suseInitrd = "boot/x86_64/loader/initrd"
)

func suseLayout() Layout {
	return signedLayout("bootx64.efi", "grub.efi", Layout{Kernel: suseKernel, Initrd: suseInitrd, InitrdName: "installer"})
}

const tumbleweed = "tumbleweed"

var snapshot = regexp.MustCompile(`openSUSE (\d{8}-\d{1,4})`)

func (o OpenSUSE) Name() string     { return "opensuse" }
func (o OpenSUSE) Title() string    { return "openSUSE" }
func (o OpenSUSE) Window() int      { return 0 }
func (o OpenSUSE) Builtin() []Offer { return []Offer{{Version: tumbleweed}} }

func (o OpenSUSE) Entry(offer Offer) (Entry, bool) {
	if offer.Version != tumbleweed {
		return Entry{}, false
	}
	return Entry{
		Ref:     "opensuse:tumbleweed",
		Title:   "openSUSE Tumbleweed network installer",
		Layout:  suseLayout(),
		Loader:  o.Loader,
		Resolve: o.release,
	}, true
}

func (o OpenSUSE) Candidates(ctx context.Context, client *http.Client) ([]Offer, error) {
	url := o.Mirror + "/media.1/products"
	products, err := text(ctx, client, url)
	if err != nil {
		return nil, err
	}
	found := snapshot.FindStringSubmatch(products)
	if found == nil {
		return nil, fmt.Errorf("no snapshot named in %s: %w", url, errUnusable)
	}
	return []Offer{{Version: tumbleweed, Latest: found[1]}}, nil
}

func (o OpenSUSE) release(ctx context.Context, client *http.Client) (Release, error) {
	listing, err := text(ctx, client, o.Mirror+"/CHECKSUMS")
	if err != nil {
		return Release{}, err
	}
	sums := checksumList(listing)
	var files []File
	for _, name := range []string{suseKernel, suseInitrd, "EFI/BOOT/bootx64.efi", "EFI/BOOT/grub.efi"} {
		sum, err := published(sums, name, o.Mirror+"/CHECKSUMS")
		if err != nil {
			return Release{}, err
		}
		files = append(files, File{Path: name, URL: o.Mirror + "/" + name, SHA256: sum})
	}
	layout := suseLayout()
	layout.Menu = &Menu{Title: "Install openSUSE Tumbleweed", Args: []string{"install=" + o.Mirror + "/"}}
	return Release{Files: files, Layout: layout}, nil
}
