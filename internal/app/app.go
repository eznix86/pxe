package app

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"net/netip"
	"os"
	"slices"
	"strings"

	"github.com/eznix86/pxe/internal/boot"
	"github.com/eznix86/pxe/internal/cache"
	"github.com/eznix86/pxe/internal/event"
	"github.com/eznix86/pxe/internal/netif"
	"github.com/eznix86/pxe/internal/preseed"
	"github.com/eznix86/pxe/internal/source"
	"github.com/eznix86/pxe/internal/versions"
)

type App struct {
	Cache   cache.Cache
	Sources source.Catalog
	Client  *http.Client
	Ports   boot.Ports
	Known   versions.Store

	Choose   func(string) (netif.Interface, error)
	ListenIP netip.Addr
	OfferTo  netip.AddrPort
}

func New() (App, error) {
	store, err := cache.Open()
	if err != nil {
		return App{}, err
	}
	return App{
		Cache:   store,
		Sources: source.Official(),
		Client:  http.DefaultClient,
		Ports:   boot.StandardPorts,
		Known:   versions.Store{Path: store.VersionsFile()},
	}, nil
}

type Image struct {
	Ref        string
	Provider   string
	Version    string
	Latest     string
	Title      string
	Size       int64
	Cached     bool
	Notes      []string
	Prefill    bool
	InitrdName string
	Modloop    bool
}

func (a App) describe(e source.Entry) Image {
	name, version, _ := strings.Cut(e.Ref, ":")
	return Image{
		Ref:        e.Ref,
		Provider:   a.provider(name),
		Version:    version,
		Latest:     e.Latest,
		Title:      e.Title,
		Notes:      e.Notes,
		Prefill:    e.Prefill,
		InitrdName: e.Layout.InitrdName,
		Modloop:    e.Layout.Modloop != "",
	}
}

func (a App) provider(name string) string {
	if s, ok := a.source(name); ok {
		return s.Title()
	}
	return name
}

func (a App) source(name string) (source.Source, bool) {
	i := slices.IndexFunc(a.Sources, func(s source.Source) bool { return s.Name() == name })
	if i < 0 {
		return nil, false
	}
	return a.Sources[i], true
}

func (a App) entry(ref string) (source.Entry, error) {
	for _, entries := range [][]source.Entry{a.Known.Entries(a.Sources), a.Sources.Entries()} {
		if i := slices.IndexFunc(entries, func(e source.Entry) bool { return e.Ref == ref }); i >= 0 {
			return entries[i], nil
		}
	}
	if _, _, err := a.Cache.Get(ref); err == nil {
		if e, ok := a.unlisted(ref); ok {
			return e, nil
		}
	}
	return source.Entry{}, fmt.Errorf("unknown image %q: run `pxe search` to list images", ref)
}

func (a App) unlisted(ref string) (source.Entry, bool) {
	name, version, _ := strings.Cut(ref, ":")
	s, ok := a.source(name)
	if !ok {
		return source.Entry{}, false
	}
	return source.Offered(s, source.Offer{Version: version})
}

func (a App) Image(ref string) (Image, error) {
	entry, err := a.entry(ref)
	if err != nil {
		return Image{}, err
	}
	return a.describe(entry), nil
}

type Catalogue struct {
	Images   []Image
	Warnings []string
}

func (a App) Images(context.Context) (Catalogue, error) {
	listing, err := a.Cache.List()
	if err != nil {
		return Catalogue{}, err
	}
	cached := listing.Images
	var images []Image
	for _, e := range a.Known.Entries(a.Sources) {
		img := a.describe(e)
		if i := slices.IndexFunc(cached, func(c cache.Image) bool { return c.Ref == e.Ref }); i >= 0 {
			img.Cached, img.Size = true, cached[i].Size
			if v := cached[i].Version; v != "" && !strings.Contains(e.Title, v) {
				img.Title += " (have " + v + ")"
				img.Latest = v
			}
		}
		images = append(images, img)
	}
	for _, c := range cached {
		if slices.ContainsFunc(images, func(i Image) bool { return i.Ref == c.Ref }) {
			continue
		}
		img := Image{Ref: c.Ref}
		if e, ok := a.unlisted(c.Ref); ok {
			img = a.describe(e)
		}
		img.Cached, img.Size, img.Latest = true, c.Size, c.Version
		images = append(images, img)
	}
	slices.SortFunc(images, func(x, y Image) int { return strings.Compare(x.Ref, y.Ref) })
	return Catalogue{images, listing.Warnings}, nil
}

func (a App) Refresh(ctx context.Context, force bool) (int, []string, error) {
	return a.Known.Refresh(ctx, a.Client, a.Sources, force)
}

const Unverified = "no checksum is published: HTTPS only, not verified"

type PullResult struct {
	Warning string
	Notices []string
}

func (a App) Lookup(ctx context.Context, ref string) error {
	_, err := a.find(ctx, ref)
	return err
}

func (a App) find(ctx context.Context, ref string) (source.Entry, error) {
	entry, unknown := a.entry(ref)
	name, _, _ := strings.Cut(ref, ":")
	src, ok := a.source(name)
	if unknown == nil || !ok {
		return entry, unknown
	}
	_, problems, err := a.Known.Refresh(ctx, a.Client, source.Catalog{src}, true)
	if err != nil {
		return source.Entry{}, err
	}
	if len(problems) > 0 {
		return source.Entry{}, fmt.Errorf("could not check which versions %s offers, so %q is not known", src.Title(), ref)
	}
	if entry, err = a.entry(ref); err == nil {
		return entry, nil
	}
	var offered []string
	for _, e := range a.Known.Entries(source.Catalog{src}) {
		offered = append(offered, e.Ref)
	}
	return source.Entry{}, fmt.Errorf("unknown image %q: %s offers %s", ref, src.Title(), strings.Join(offered, ", "))
}

func (a App) Pull(ctx context.Context, ref string, progress cache.Progress) (PullResult, error) {
	entry, err := a.find(ctx, ref)
	if err != nil {
		return PullResult{}, err
	}
	pulled, err := a.Cache.Pull(ctx, a.Client, entry, progress)
	result := PullResult{Warning: pulled.Warning}
	for _, name := range pulled.Unverified {
		result.Notices = append(result.Notices, fmt.Sprintf("no checksum is published for %s: downloaded over HTTPS, its SHA-256 is recorded but not verified", name))
	}
	return result, err
}

func (a App) Interfaces() ([]netif.Interface, error) { return netif.Usable() }

func (a App) Remove(ref string) error { return a.Cache.Remove(ref) }

type Answers struct {
	preseed.Options
	SSHKeyFile string
}

const PasswordWarning = "other computers on the network can copy the password hash while pxe serves: use a long, unique password"

func (answers Answers) ReadKey() (Answers, error) {
	if answers.SSHKeyFile == "" || answers.SSHKey != "" {
		return answers, nil
	}
	f, err := os.Open(answers.SSHKeyFile)
	if err != nil {
		return Answers{}, fmt.Errorf("read the SSH public key: %w", err)
	}
	defer func() { _ = f.Close() }()
	raw, err := io.ReadAll(io.LimitReader(f, 16<<10))
	if err != nil {
		return Answers{}, fmt.Errorf("read the SSH public key: %w", err)
	}
	if len(raw) == 0 {
		return Answers{}, fmt.Errorf("read the SSH public key: %s is empty", answers.SSHKeyFile)
	}
	answers.SSHKey = string(raw)
	return answers, nil
}

func Check(answers Answers) error {
	read, err := answers.ReadKey()
	if err != nil {
		return err
	}
	return preseed.Check(read.Options)
}

func Prefill(answers Answers) (preseed.Prefill, error) {
	read, err := answers.ReadKey()
	if err != nil {
		return preseed.Prefill{}, err
	}
	return preseed.New(read.Options)
}

type ServeOptions struct {
	Interface string
	Prefill   preseed.Prefill
}

type Session interface {
	Events() <-chan event.Event
	Address() netip.Addr
	Close()
}

type session struct {
	*boot.Server
	ip      netip.Addr
	release func()
}

func (s session) Close() {
	s.Server.Close()
	s.release()
}

func (s session) Address() netip.Addr { return s.ip }

func (a App) CheckPrefill(ref string, prefill preseed.Prefill) error {
	if prefill.Empty() {
		_, err := a.entry(ref)
		return err
	}
	return a.RequirePrefill(ref)
}

func (a App) RequirePrefill(ref string) error {
	entry, err := a.entry(ref)
	if err != nil {
		return err
	}
	if !entry.Prefill {
		return fmt.Errorf("prefill works only with Debian images: remove the prefill answers to serve %s", ref)
	}
	return nil
}

func (a App) Serve(_ context.Context, ref string, options ServeOptions) (Session, error) {
	if err := a.CheckPrefill(ref, options.Prefill); err != nil {
		return nil, err
	}
	entry, err := a.entry(ref)
	if err != nil {
		return nil, err
	}
	img, dirs, release, err := a.Cache.Use(ref)
	if err != nil {
		return nil, err
	}
	served := false
	defer func() {
		if !served {
			release()
		}
	}()
	layout := entry.Layout
	if img.Layout != nil {
		layout = *img.Layout
	}
	choose, listen := a.Choose, a.ListenIP
	if choose == nil {
		choose = netif.Choose
	}
	if !listen.IsValid() {
		listen = netip.IPv4Unspecified()
	}
	iface, err := choose(options.Interface)
	if err != nil {
		return nil, err
	}
	server, err := boot.Start(boot.Config{
		Dirs:     dirs,
		Layout:   layout,
		ServerIP: iface.IP,
		ListenIP: listen,
		OfferTo:  a.OfferTo,
		Device:   iface.Name,
		Ports:    a.Ports,
		Prefill:  options.Prefill,
	})
	if err != nil {
		return nil, err
	}
	served = true
	return session{Server: server, ip: iface.IP, release: release}, nil
}
