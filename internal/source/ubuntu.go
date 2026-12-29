package source

import (
	"cmp"
	"context"
	"fmt"
	"net/http"
	"regexp"
	"strconv"
	"strings"
	"time"
)

type Ubuntu struct {
	Mirror      string
	ReleaseList string
	Now         func() time.Time
}

func ubuntuLayout() Layout {
	return Layout{
		BootFiles: map[Arch]string{
			ArchBIOS:      "pxelinux.0",
			ArchUEFI64:    "bootx64.efi",
			ArchUEFI64Alt: "bootx64.efi",
		},
		GrubConfig: "grub/grub.cfg",
		Loaders:    []string{"bootx64.efi", "grubx64.efi", "pxelinux.0"},
		Kernel:     "linux",
		Initrd:     "initrd",
		InitrdName: "initrd",
	}
}

var ubuntuSeries = regexp.MustCompile(`^\d{2}\.\d{2}$`)

const ltsYears = 5

func (u Ubuntu) Name() string  { return "ubuntu" }
func (u Ubuntu) Title() string { return "Ubuntu Server" }
func (u Ubuntu) Window() int   { return 0 }

func (u Ubuntu) Builtin() []Offer { return []Offer{{Version: "24.04"}, {Version: "26.04"}} }

func isLTS(series string) bool {
	year, month, _ := strings.Cut(series, ".")
	n, err := strconv.Atoi(year)
	return err == nil && n%2 == 0 && month == "04"
}

func (u Ubuntu) Entry(o Offer) (Entry, bool) {
	version := o.Version
	if !ubuntuSeries.MatchString(version) {
		return Entry{}, false
	}
	kind := ""
	if isLTS(version) {
		kind = " LTS"
	}
	return Entry{
		Ref:    "ubuntu:" + version,
		Title:  "Ubuntu Server " + version + kind + " netboot installer",
		Notes:  []string{"whole ISO goes into RAM"},
		Layout: ubuntuLayout(),
		Resolve: func(ctx context.Context, client *http.Client) (Release, error) {
			return u.release(ctx, client, version)
		},
	}, true
}

func (u Ubuntu) Candidates(ctx context.Context, client *http.Client) ([]Offer, error) {
	list, err := text(ctx, client, u.ReleaseList)
	if err != nil {
		return nil, err
	}
	now := clock(u.Now)
	var offers []Offer
	for stanza := range strings.SplitSeq(list, "\n\n") {
		fields := strings.Fields(releaseField(stanza, "Version"))
		if releaseField(stanza, "Supported") != "1" || len(fields) == 0 || !versionPattern.MatchString(fields[0]) {
			continue
		}
		parts := strings.Split(fields[0], ".")
		if len(parts) < 2 {
			continue
		}
		series := parts[0] + "." + parts[1]
		released, err := time.Parse("06.01", series)
		if err != nil || (isLTS(series) && !now.Before(released.AddDate(ltsYears, 1, 0))) {
			continue
		}
		offers = append(offers, Offer{Version: series})
	}
	return offers, nil
}

func newestNetboot(index, series string) (name, version string, ok bool) {
	pattern := regexp.MustCompile(`ubuntu-(` + regexp.QuoteMeta(series) + `(?:\.(\d+))?)-netboot-amd64\.tar\.gz`)
	newest := -1
	for _, m := range pattern.FindAllStringSubmatch(index, -1) {
		point, _ := strconv.Atoi(cmp.Or(m[2], "0"))
		if point > newest {
			newest, name, version = point, m[0], m[1]
		}
	}
	return name, version, newest >= 0
}

func (u Ubuntu) release(ctx context.Context, client *http.Client, series string) (Release, error) {
	dir := u.Mirror + "/" + series + "/"
	index, err := text(ctx, client, dir)
	if err != nil {
		return Release{}, err
	}
	name, version, ok := newestNetboot(index, series)
	if !ok {
		return Release{}, fmt.Errorf("no netboot archive listed at %s: %w", dir, errUnusable)
	}
	listing, err := text(ctx, client, dir+"SHA256SUMS")
	if err != nil {
		return Release{}, err
	}
	return Release{
		Version: version,
		Files:   []File{{URL: dir + name, SHA256: checksumList(listing)[name], Unpack: &Unpack{Strip: "amd64/"}}},
		Layout:  ubuntuLayout(),
	}, nil
}
