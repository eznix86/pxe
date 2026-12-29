package source

import (
	"context"
	"fmt"
	"net/http"
	"regexp"
	"slices"
	"strings"
)

type Arch uint16

const (
	ArchBIOS      Arch = 0
	ArchUEFI64    Arch = 7
	ArchUEFI64Alt Arch = 9
)

const ServerPlaceholder = "{server}"

type Menu struct {
	Title string
	Args  []string
}

type Layout struct {
	BootFiles  map[Arch]string
	Loaders    []string
	Kernel     string
	Initrd     string
	InitrdName string
	Modloop    string
	GrubConfig string
	Menu       *Menu
}

type Unpack struct {
	Strip string
	Keep  map[string]string
}

type File struct {
	Path   string
	URL    string
	SHA256 string
	Unpack *Unpack
}

type Release struct {
	Version string
	Files   []File
	Layout  Layout
}

type Offer struct {
	Version  string `json:"version"`
	Codename string `json:"codename,omitempty"`
	Latest   string `json:"latest,omitempty"`
}

type Entry struct {
	Ref     string
	Title   string
	Latest  string
	Notes   []string
	Prefill bool
	Layout  Layout
	Loader  *Entry
	Resolve func(context.Context, *http.Client) (Release, error)
}

type Source interface {
	Name() string
	Title() string
	Builtin() []Offer
	Entry(Offer) (Entry, bool)
	Candidates(context.Context, *http.Client) ([]Offer, error)
	Window() int
}

const Untested = "new, not tested"

var latestPattern = regexp.MustCompile(`^(\d[\d.-]{0,23})?$`)

func Offered(s Source, o Offer) (Entry, bool) {
	if !latestPattern.MatchString(o.Latest) {
		return Entry{}, false
	}
	entry, ok := s.Entry(o)
	if !ok {
		return Entry{}, false
	}
	if !slices.ContainsFunc(s.Builtin(), func(b Offer) bool { return b.Version == o.Version }) {
		entry.Notes = append(slices.Clone(entry.Notes), Untested)
	}
	return entry, true
}

func Builtin(s Source) []Entry {
	var entries []Entry
	for _, o := range s.Builtin() {
		if e, ok := Offered(s, o); ok {
			entries = append(entries, e)
		}
	}
	return entries
}

type Catalog []Source

func (c Catalog) Entries() []Entry {
	var all []Entry
	for _, s := range c {
		all = append(all, Builtin(s)...)
	}
	slices.SortFunc(all, func(a, b Entry) int { return strings.Compare(a.Ref, b.Ref) })
	return all
}

func (c Catalog) Find(ref string) (Entry, error) {
	all := c.Entries()
	i := slices.IndexFunc(all, func(e Entry) bool { return e.Ref == ref })
	if i < 0 {
		return Entry{}, fmt.Errorf("unknown image %q: run `pxe search` to list images", ref)
	}
	return all[i], nil
}

func Official() Catalog {
	debian := Debian{Mirror: "https://deb.debian.org/debian"}
	loader := debian.Loader()
	return Catalog{
		debian,
		Ubuntu{Mirror: "https://releases.ubuntu.com", ReleaseList: "https://changelogs.ubuntu.com/meta-release"},
		Alpine{Mirror: "https://dl-cdn.alpinelinux.org/alpine", ReleaseList: "https://alpinelinux.org/releases.json", Loader: loader},
		RedHat{Family: Fedora, Loader: loader},
		RedHat{Family: Rocky, Loader: loader},
		RedHat{Family: Alma, Loader: loader},
		ArchLinux{Mirror: "https://geo.mirror.pkgbuild.com/iso", Loader: loader},
		OpenSUSE{Mirror: "https://download.opensuse.org/tumbleweed/repo/oss", Loader: loader},
	}
}
