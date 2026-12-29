package source

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"regexp"
	"strings"
	"time"
)

type Alpine struct {
	Mirror      string
	ReleaseList string
	Loader      *Entry
	Now         func() time.Time
}

const alpineModloop = "boot/modloop-lts"

func alpineLayout() Layout {
	layout := borrowedLayout("boot/vmlinuz-lts", "boot/initramfs-lts", "initramfs")
	layout.Modloop = alpineModloop
	return layout
}

const latest = "latest"

var (
	alpineBranch = regexp.MustCompile(`^\d{1,2}\.\d{1,3}$`)
	alpineTag    = regexp.MustCompile(`^v(\d{1,2}\.\d{1,3})$`)
)

func (a Alpine) Name() string     { return "alpine" }
func (a Alpine) Title() string    { return "Alpine Linux" }
func (a Alpine) Window() int      { return 0 }
func (a Alpine) Builtin() []Offer { return []Offer{{Version: latest}} }

func (a Alpine) Entry(o Offer) (Entry, bool) {
	branch, title := "latest-stable", "Alpine Linux, latest release"
	if o.Version != latest {
		if !alpineBranch.MatchString(o.Version) {
			return Entry{}, false
		}
		branch, title = "v"+o.Version, "Alpine Linux "+o.Version+" stable branch"
	}
	return Entry{
		Ref:    "alpine:" + o.Version,
		Title:  title,
		Notes:  []string{secureBootOff},
		Layout: alpineLayout(),
		Loader: a.Loader,
		Resolve: func(ctx context.Context, client *http.Client) (Release, error) {
			return a.release(ctx, client, branch)
		},
	}, true
}

func (a Alpine) Candidates(ctx context.Context, client *http.Client) ([]Offer, error) {
	raw, err := text(ctx, client, a.ReleaseList)
	if err != nil {
		return nil, err
	}
	var list struct {
		Branches []struct {
			Name string `json:"rel_branch"`
			End  string `json:"eol_date"`
		} `json:"release_branches"`
	}
	if err := json.Unmarshal([]byte(raw), &list); err != nil {
		return nil, fmt.Errorf("read %s: %w: %w", a.ReleaseList, err, errUnusable)
	}
	today := clock(a.Now).Format(time.DateOnly)
	offers := []Offer{{Version: latest}}
	for _, b := range list.Branches {
		tag := alpineTag.FindStringSubmatch(b.Name)
		if _, err := time.Parse(time.DateOnly, b.End); tag != nil && err == nil && b.End >= today {
			offers = append(offers, Offer{Version: tag[1]})
		}
	}
	return offers, nil
}

func netbootFields(yaml string) (map[string]string, bool) {
	for block := range strings.SplitSeq(yaml, "\n-") {
		fields := map[string]string{}
		for line := range strings.SplitSeq(block, "\n") {
			if key, value, ok := strings.Cut(strings.TrimSpace(line), ": "); ok {
				fields[key] = strings.TrimSpace(value)
			}
		}
		if fields["flavor"] == "alpine-netboot" {
			return fields, true
		}
	}
	return nil, false
}

func (a Alpine) release(ctx context.Context, client *http.Client, branch string) (Release, error) {
	dir := a.Mirror + "/" + branch + "/releases/x86_64/"
	yaml, err := text(ctx, client, dir+"latest-releases.yaml")
	if err != nil {
		return Release{}, err
	}
	fields, ok := netbootFields(yaml)
	version, name, sum := fields["version"], fields["file"], fields["sha256"]
	parts := strings.Split(version, ".")
	if !ok || !versionPattern.MatchString(version) || len(parts) < 2 || name != "alpine-netboot-"+version+"-x86_64.tar.gz" || !sumPattern.MatchString(sum) {
		return Release{}, fmt.Errorf("no netboot release with a checksum in %slatest-releases.yaml: %w", dir, errUnusable)
	}
	layout := alpineLayout()
	layout.Menu = &Menu{Title: "Alpine Linux " + version, Args: []string{
		"modules=loop,squashfs",
		"ip=dhcp",
		"alpine_repo=" + a.Mirror + "/v" + parts[0] + "." + parts[1] + "/main",
		"modloop=" + ServerPlaceholder + "/" + alpineModloop,
	}}
	keep := map[string]string{}
	for _, f := range []string{layout.Kernel, layout.Initrd, layout.Modloop} {
		keep[f] = f
	}
	return Release{
		Version: version,
		Files:   []File{{URL: dir + name, SHA256: sum, Unpack: &Unpack{Keep: keep}}},
		Layout:  layout,
	}, nil
}
