package fakemirror

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"crypto/sha256"
	"embed"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"regexp"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/eznix86/pxe/internal/source"
)

//go:embed testdata
var fixtures embed.FS

var hashPattern = regexp.MustCompile(`[0-9a-f]{64}`)

type listing struct {
	fixture string
	files   map[string]string
}

type Mirror struct {
	mu       sync.Mutex
	files    map[string][]byte
	served   map[string][]byte
	redirect map[string]string
	dropped  map[string]bool
	listings map[string]listing
	server   *httptest.Server
	Catalog  source.Catalog
	Client   *http.Client
}

func Entries() []string {
	var refs []string
	for _, e := range source.Official().Entries() {
		refs = append(refs, e.Ref)
	}
	return refs
}

const (
	DebianNetboot = "/debian/dists/trixie/main/installer-amd64/current/images/netboot/netboot.tar.gz"
	UbuntuNetboot = "/ubuntu/24.04/ubuntu-24.04.5-netboot-amd64.tar.gz"
	AlpineNetboot = "/alpine/latest-stable/releases/x86_64/alpine-netboot-3.25.1-x86_64.tar.gz"
)

func New(t testing.TB) *Mirror {
	t.Helper()
	m := &Mirror{
		files: map[string][]byte{}, served: map[string][]byte{}, redirect: map[string]string{},
		dropped: map[string]bool{}, listings: map[string]listing{},
	}
	m.server = httptest.NewTLSServer(http.HandlerFunc(m.serve))
	t.Cleanup(m.server.Close)
	m.Client = m.server.Client()
	m.publish()
	return m
}

func (m *Mirror) publish() {
	url := m.server.URL
	m.debian()
	m.ubuntu()
	m.alpine()
	m.alpineBranch("3.24", "3.24.4")
	debian := source.Debian{Mirror: url + "/debian"}
	loader := debian.Loader()
	family := func(f source.Family, fixture string, extra bool) source.RedHat {
		for _, v := range f.Versions {
			m.redHat("/"+f.Name+"/"+v, fixture, extra)
		}
		f.Base = url + "/" + f.Name + "/%s"
		return source.RedHat{Family: f, Loader: loader}
	}
	m.arch()
	m.openSUSE()
	m.Catalog = source.Catalog{
		debian,
		source.Ubuntu{Mirror: url + "/ubuntu"},
		source.Alpine{Mirror: url + "/alpine", ReleaseList: url + "/alpine/releases.json", Loader: loader},
		family(source.Fedora, "fedora-treeinfo", false),
		family(source.Rocky, "rocky-treeinfo", true),
		family(source.Alma, "alma-treeinfo", false),
		source.ArchLinux{Mirror: url + "/arch", Loader: loader},
		source.OpenSUSE{Mirror: url + "/opensuse", Loader: loader},
	}
}

func body(name string) []byte { return []byte(strings.Repeat(name+"\n", 40)) }

func (m *Mirror) add(prefix string, names ...string) map[string]string {
	files := map[string]string{}
	for _, name := range names {
		m.files[prefix+name] = body(prefix + name)
		files[name] = prefix + name
	}
	return files
}

type member struct{ name, body, link string }

func tarball(members []member) []byte {
	var buf bytes.Buffer
	zw := gzip.NewWriter(&buf)
	tw := tar.NewWriter(zw)
	for _, f := range members {
		h := &tar.Header{Name: f.name, Mode: 0o644, Size: int64(len(f.body)), Typeflag: tar.TypeReg}
		if f.link != "" {
			h.Typeflag, h.Linkname, h.Size = tar.TypeSymlink, f.link, 0
		}
		if err := tw.WriteHeader(h); err != nil {
			panic(err)
		}
		if _, err := tw.Write([]byte(f.body)); err != nil {
			panic(err)
		}
	}
	if err := tw.Close(); err != nil {
		panic(err)
	}
	if err := zw.Close(); err != nil {
		panic(err)
	}
	return buf.Bytes()
}

func members(prefix string, names ...string) []member {
	var out []member
	for _, name := range names {
		out = append(out, member{name: prefix + name, body: string(body(name))})
	}
	return out
}

func without(archive []byte, name string) []byte {
	zr, err := gzip.NewReader(bytes.NewReader(archive))
	if err != nil {
		panic(err)
	}
	var kept []member
	for tr := tar.NewReader(zr); ; {
		h, err := tr.Next()
		if errors.Is(err, io.EOF) {
			return tarball(kept)
		}
		if err != nil {
			panic(err)
		}
		content, err := io.ReadAll(tr)
		if err != nil {
			panic(err)
		}
		if h.Name != name {
			kept = append(kept, member{name: h.Name, body: string(content), link: h.Linkname})
		}
	}
}

func (m *Mirror) debian() {
	const dir = "./debian-installer/amd64/"
	tree := members(dir, "bootnetx64.efi", "grubx64.efi", "pxelinux.0", "linux", "initrd.gz", "boot-screens/ldlinux.c32")
	tree = append(tree,
		member{name: dir + "grub/grub.cfg", body: "menuentry 'Install' {\n    linux    /debian-installer/amd64/linux --- quiet\n    initrd   /debian-installer/amd64/initrd.gz\n}\n"},
		member{name: "./pxelinux.0", link: "debian-installer/amd64/pxelinux.0"},
		member{name: "./ldlinux.c32", link: "debian-installer/amd64/boot-screens/ldlinux.c32"},
		member{name: "./pxelinux.cfg", link: "debian-installer/amd64/pxelinux.cfg"},
		member{name: dir + "pxelinux.cfg/default", body: "label install\n\tkernel debian-installer/amd64/linux\n\tappend initrd=debian-installer/amd64/initrd.gz --- quiet\n"},
	)
	archive := tarball(tree)
	for _, codename := range []string{"trixie", "bookworm"} {
		images := "/debian/dists/" + codename + "/main/installer-amd64/current/images"
		m.files[images+"/netboot/netboot.tar.gz"] = archive
		m.listings[images+"/SHA256SUMS"] = listing{"debian-SHA256SUMS", map[string]string{"./netboot/netboot.tar.gz": images + "/netboot/netboot.tar.gz"}}
	}
}

func (m *Mirror) ubuntu() {
	tree := members("./amd64/", "bootx64.efi", "grubx64.efi", "pxelinux.0", "ldlinux.c32", "linux", "initrd")
	tree = append(tree,
		member{name: "./amd64/grub/grub.cfg", body: "menuentry \"Install Ubuntu Server\" {\n\tset gfxpayload=keep\n\tlinux   linux iso-url=https://releases.ubuntu.com/26.04.1/ubuntu-26.04.1-live-server-amd64.iso ip=dhcp ---\n\tinitrd  initrd\n}\n"},
		member{name: "./amd64/pxelinux.cfg/default", body: "DEFAULT install\nLABEL install\n  KERNEL linux\n  INITRD initrd\n  APPEND root=/dev/ram0 ip=dhcp ---\n"},
	)
	archive := tarball(tree)
	for _, v := range [][2]string{{"24.04", "24.04.5"}, {"26.04", "26.04.1"}} {
		dir := "/ubuntu/" + v[0] + "/"
		name := "ubuntu-" + v[1] + "-netboot-amd64.tar.gz"
		m.files[dir+name] = archive
		index, err := fixtures.ReadFile("testdata/ubuntu-index.html")
		if err != nil {
			panic(err)
		}
		m.files[dir] = []byte(strings.ReplaceAll(string(index), "24.04", v[0]))
		if v[0] == "26.04" {
			m.files[dir] = []byte("<a href=\"" + name + "\">")
		}
		m.listings[dir+"SHA256SUMS"] = listing{fixture: "ubuntu-SHA256SUMS", files: map[string]string{name: dir + name}}
	}
}

func (m *Mirror) alpine() {
	m.files[AlpineNetboot] = tarball(members("boot/", "vmlinuz-lts", "initramfs-lts", "modloop-lts", "vmlinuz-virt", "modloop-virt"))
	m.listings["/alpine/latest-stable/releases/x86_64/latest-releases.yaml"] = listing{"alpine-latest-releases.yaml", map[string]string{"alpine-netboot-3.25.1-x86_64.tar.gz": AlpineNetboot}}
}

func (m *Mirror) alpineBranch(branch, version string) {
	m.files["/alpine/releases.json"] = fmt.Appendf(nil, `{"release_branches":[{"rel_branch":"v%s","eol_date":"2099-01-01"}]}`, branch)
	dir := "/alpine/v" + branch + "/releases/x86_64/"
	name := "alpine-netboot-" + version + "-x86_64.tar.gz"
	m.files[dir+name] = tarball(members("boot/", "vmlinuz-lts", "initramfs-lts", "modloop-lts"))
	m.files[dir+"latest-releases.yaml"] = fmt.Appendf(nil, "-\n  flavor: alpine-netboot\n  version: %s\n  file: %s\n  sha256: %x\n", version, name, sha256.Sum256(m.files[dir+name]))
}

func (m *Mirror) redHat(dir, fixture string, efiSums bool) {
	files := m.add(dir+"/", "images/pxeboot/vmlinuz", "images/pxeboot/initrd.img", "EFI/BOOT/BOOTX64.EFI", "EFI/BOOT/grubx64.efi")
	if !efiSums {
		delete(files, "EFI/BOOT/BOOTX64.EFI")
		delete(files, "EFI/BOOT/grubx64.efi")
	}
	m.listings[dir+"/.treeinfo"] = listing{fixture, files}
}

func (m *Mirror) arch() {
	m.add("/arch/2026.12.01/arch/boot/x86_64/", "vmlinuz-linux", "initramfs-linux.img")
	m.listings["/arch/latest/sha256sums.txt"] = listing{fixture: "arch-sha256sums.txt"}
}

func (m *Mirror) openSUSE() {
	files := m.add("/opensuse/", "boot/x86_64/loader/linux", "boot/x86_64/loader/initrd", "EFI/BOOT/bootx64.efi", "EFI/BOOT/grub.efi")
	m.listings["/opensuse/CHECKSUMS"] = listing{"opensuse-CHECKSUMS", files}
}

func (m *Mirror) render(l listing) []byte {
	raw, err := fixtures.ReadFile("testdata/" + l.fixture)
	if err != nil {
		panic(err)
	}
	var out []string
	for line := range strings.SplitSeq(string(raw), "\n") {
		if line, keep := m.rewrite(line, l); keep {
			out = append(out, line)
		}
	}
	text := strings.Join(out, "\n")
	if l.fixture == "alpine-latest-releases.yaml" {
		text = m.alpineSums(text, l)
	}
	for name, path := range l.files {
		if l.fixture == "ubuntu-SHA256SUMS" && m.published(name) {
			text += fmt.Sprintf("\n%x *%s\n", sha256.Sum256(m.files[path]), name)
		}
	}
	return []byte(text)
}

func (m *Mirror) rewrite(line string, l listing) (string, bool) {
	keep := true
	for name, path := range l.files {
		if names(line, name) {
			keep = !m.dropped[name]
			line = hashPattern.ReplaceAllString(line, fmt.Sprintf("%x", sha256.Sum256(m.files[path])))
		}
	}
	return line, keep
}

func names(line, name string) bool {
	fields := strings.Fields(line)
	return len(fields) > 0 && (strings.TrimPrefix(fields[len(fields)-1], "*") == name && len(fields) == 2 && fields[0] != "file:" || fields[0] == name)
}

func (m *Mirror) alpineSums(text string, l listing) string {
	for name, path := range l.files {
		sum := fmt.Sprintf("sha256: %x", sha256.Sum256(m.files[path]))
		blocks := strings.Split(text, "\n-\n")
		i := slices.IndexFunc(blocks, func(b string) bool { return strings.Contains(b, "file: "+name) })
		if m.dropped[name] {
			sum = ""
		}
		blocks[i] = regexp.MustCompile(`sha256: [0-9a-f]+`).ReplaceAllString(blocks[i], sum)
		text = strings.Join(blocks, "\n-\n")
	}
	return text
}

func (m *Mirror) published(name string) bool { return m.dropped["publish "+name] }

func (m *Mirror) serve(w http.ResponseWriter, r *http.Request) {
	m.mu.Lock()
	to, redirected := m.redirect[r.URL.Path]
	content, ok := m.served[r.URL.Path]
	if !ok {
		content, ok = m.files[r.URL.Path]
	}
	if l, isListing := m.listings[r.URL.Path]; isListing {
		content, ok = m.render(l), true
	}
	m.mu.Unlock()
	switch {
	case redirected:
		http.Redirect(w, r, to, http.StatusFound)
	case !ok:
		http.NotFound(w, r)
	default:
		w.Header().Set("ETag", fmt.Sprintf(`"%x"`, sha256.Sum256(content)))
		http.ServeContent(w, r, "file", time.Time{}, bytes.NewReader(content))
	}
}

func (m *Mirror) change(f func()) {
	m.mu.Lock()
	defer m.mu.Unlock()
	f()
}

func (m *Mirror) Content(path string) []byte {
	m.mu.Lock()
	defer m.mu.Unlock()
	return slices.Clone(m.files[path])
}

func (m *Mirror) Replace(path string, content []byte) { m.change(func() { m.files[path] = content }) }

func (m *Mirror) Remove(archive, member string) {
	m.change(func() { m.files[archive] = without(m.files[archive], member) })
}

func (m *Mirror) Corrupt(path string) { m.change(func() { m.served[path] = []byte("corrupted") }) }

func (m *Mirror) Unpublish(name string) { m.change(func() { m.dropped[name] = true }) }

func (m *Mirror) PublishUbuntu(name string) { m.change(func() { m.dropped["publish "+name] = true }) }

func (m *Mirror) Redirect(path, to string) { m.change(func() { m.redirect[path] = to }) }
