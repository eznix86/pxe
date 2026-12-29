package source

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"regexp"
	"slices"
	"strings"
)

type Family struct {
	Name, Title, Base string
	Versions          []string
	List              string
	Window            int
}

var (
	Fedora = Family{"fedora", "Fedora", "https://dl.fedoraproject.org/pub/fedora/linux/releases/%s/Everything/x86_64/os", []string{"44", "45"}, "https://fedoraproject.org/releases.json", 0}
	Rocky  = Family{"rocky", "Rocky Linux", "https://download.rockylinux.org/pub/rocky/%s/BaseOS/x86_64/os", []string{"10", "9"}, "https://download.rockylinux.org/pub/rocky/", 2}
	Alma   = Family{"alma", "AlmaLinux", "https://repo.almalinux.org/almalinux/%s/BaseOS/x86_64/os", []string{"10", "9"}, "https://repo.almalinux.org/almalinux/", 2}
)

type RedHat struct {
	Family Family
	Loader *Entry
}

const (
	pxeKernel = "images/pxeboot/vmlinuz"
	pxeInitrd = "images/pxeboot/initrd.img"
	shimPath  = "EFI/BOOT/BOOTX64.EFI"
	grubPath  = "EFI/BOOT/grubx64.efi"
)

func redHatLayout() Layout {
	return signedLayout("BOOTX64.EFI", "grubx64.efi", Layout{Kernel: pxeKernel, Initrd: pxeInitrd, InitrdName: "initrd"})
}

var (
	majorVersion = regexp.MustCompile(`^\d{1,3}$`)
	majorFolder  = regexp.MustCompile(`href="(\d{1,3})/"`)
)

func (r RedHat) Name() string  { return r.Family.Name }
func (r RedHat) Title() string { return r.Family.Title }
func (r RedHat) Window() int   { return r.Family.Window }

func (r RedHat) Builtin() []Offer {
	var offers []Offer
	for _, v := range r.Family.Versions {
		offers = append(offers, Offer{Version: v})
	}
	return offers
}

func (r RedHat) Entry(o Offer) (Entry, bool) {
	version := o.Version
	if !majorVersion.MatchString(version) {
		return Entry{}, false
	}
	return Entry{
		Ref:    r.Family.Name + ":" + version,
		Title:  r.Family.Title + " " + version + " network installer",
		Notes:  []string{"installer runs from RAM"},
		Layout: redHatLayout(),
		Loader: r.Loader,
		Resolve: func(ctx context.Context, client *http.Client) (Release, error) {
			return r.release(ctx, client, version)
		},
	}, true
}

func (r RedHat) Candidates(ctx context.Context, client *http.Client) ([]Offer, error) {
	list, err := text(ctx, client, r.Family.List)
	if err != nil {
		return nil, err
	}
	var versions []string
	if strings.HasSuffix(r.Family.List, ".json") {
		if versions, err = everything(list); err != nil {
			return nil, fmt.Errorf("read %s: %w: %w", r.Family.List, err, errUnusable)
		}
	} else {
		for _, m := range majorFolder.FindAllStringSubmatch(list, -1) {
			versions = append(versions, m[1])
		}
	}
	slices.Sort(versions)
	var offers []Offer
	for _, v := range slices.Compact(versions) {
		if majorVersion.MatchString(v) {
			offers = append(offers, Offer{Version: v})
		}
	}
	return offers, nil
}

func everything(releases string) ([]string, error) {
	var list []struct {
		Version, Arch, Variant string
	}
	if err := json.Unmarshal([]byte(releases), &list); err != nil {
		return nil, err
	}
	var versions []string
	for _, r := range list {
		if r.Arch == "x86_64" && r.Variant == "Everything" {
			versions = append(versions, r.Version)
		}
	}
	return versions, nil
}

func treeinfo(text string) (version string, sums map[string]string) {
	sums = map[string]string{}
	section := ""
	for line := range strings.SplitSeq(text, "\n") {
		line = strings.TrimSpace(line)
		if strings.HasPrefix(line, "[") {
			section = line
			continue
		}
		key, value, ok := strings.Cut(line, "=")
		if !ok {
			continue
		}
		key, value = strings.TrimSpace(key), strings.TrimSpace(value)
		if sum, isSHA := strings.CutPrefix(value, "sha256:"); section == "[checksums]" && isSHA && sumPattern.MatchString(strings.ToLower(sum)) {
			sums[key] = strings.ToLower(sum)
		}
		if section == "[release]" && key == "version" {
			version = value
		}
	}
	return version, sums
}

func (r RedHat) release(ctx context.Context, client *http.Client, series string) (Release, error) {
	base := fmt.Sprintf(r.Family.Base, series)
	info, err := text(ctx, client, base+"/.treeinfo")
	if err != nil {
		return Release{}, err
	}
	version, sums := treeinfo(info)
	if !versionPattern.MatchString(version) {
		return Release{}, fmt.Errorf("no usable release version in %s/.treeinfo: %q: %w", base, version, errUnusable)
	}
	var files []File
	for _, name := range []string{pxeKernel, pxeInitrd} {
		sum, err := published(sums, name, base+"/.treeinfo")
		if err != nil {
			return Release{}, err
		}
		files = append(files, File{Path: name, URL: base + "/" + name, SHA256: sum})
	}
	for _, name := range []string{shimPath, grubPath} {
		files = append(files, File{Path: name, URL: base + "/" + name, SHA256: sums[name]})
	}
	layout := redHatLayout()
	layout.Menu = &Menu{Title: "Install " + r.Family.Title + " " + version, Args: []string{"inst.repo=" + base + "/", "ip=dhcp"}}
	return Release{Version: version, Files: files, Layout: layout}, nil
}
