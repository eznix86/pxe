package source

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"slices"
	"strings"
	"testing"
	"time"
)

type web struct {
	pages map[string]string
	gone  []string
	down  []string
}

func (w web) RoundTrip(r *http.Request) (*http.Response, error) {
	url := r.URL.String()
	if slices.ContainsFunc(w.down, func(p string) bool { return strings.Contains(url, p) }) {
		return nil, errors.New("connection refused")
	}
	status, body := http.StatusOK, w.pages[url]
	_, listed := w.pages[url]
	bootFile := r.Method == http.MethodHead
	if (!listed && !bootFile) || slices.ContainsFunc(w.gone, func(p string) bool { return strings.Contains(url, p) }) {
		status, body = http.StatusNotFound, ""
	}
	return &http.Response{StatusCode: status, Status: http.StatusText(status), Body: io.NopCloser(strings.NewReader(body)), Request: r, Header: http.Header{}}, nil
}

const zeros = "0000000000000000000000000000000000000000000000000000000000000000"

func fixture(t *testing.T, name string) string {
	t.Helper()
	raw, err := os.ReadFile("testdata/" + name)
	if err != nil {
		t.Fatal(err)
	}
	return string(raw)
}

func netbootYAML(version string) string {
	return fmt.Sprintf("-\n  flavor: alpine-netboot\n  version: %s\n  file: alpine-netboot-%s-x86_64.tar.gz\n  sha256: %s\n", version, version, zeros)
}

func official(t *testing.T) web {
	t.Helper()
	w := web{pages: map[string]string{
		"https://fedoraproject.org/releases.json":                                                  fixture(t, "fedora-releases.json"),
		"https://changelogs.ubuntu.com/meta-release":                                               fixture(t, "ubuntu-meta-release"),
		"https://alpinelinux.org/releases.json":                                                    fixture(t, "alpine-releases.json"),
		"https://deb.debian.org/debian/dists/stable/Release":                                       fixture(t, "debian-stable-Release"),
		"https://deb.debian.org/debian/dists/oldstable/Release":                                    fixture(t, "debian-oldstable-Release"),
		"https://download.rockylinux.org/pub/rocky/":                                               fixture(t, "rocky-index.html"),
		"https://repo.almalinux.org/almalinux/":                                                    fixture(t, "alma-index.html"),
		"https://download.opensuse.org/tumbleweed/repo/oss/media.1/products":                       fixture(t, "opensuse-products"),
		"https://geo.mirror.pkgbuild.com/iso/latest/sha256sums.txt":                                zeros + "  archlinux-2026.12.01-x86_64.iso\n",
		"https://download.opensuse.org/tumbleweed/repo/oss/CHECKSUMS":                              "",
		"https://dl-cdn.alpinelinux.org/alpine/latest-stable/releases/x86_64/latest-releases.yaml": netbootYAML("3.25.1"),
	}}
	for _, f := range []string{"boot/x86_64/loader/linux", "boot/x86_64/loader/initrd", "EFI/BOOT/bootx64.efi", "EFI/BOOT/grub.efi"} {
		w.pages["https://download.opensuse.org/tumbleweed/repo/oss/CHECKSUMS"] += zeros + "  " + f + "\n"
	}
	for _, codename := range []string{"trixie", "bookworm"} {
		w.pages["https://deb.debian.org/debian/dists/"+codename+"/main/installer-amd64/current/images/SHA256SUMS"] = zeros + "  ./netboot/netboot.tar.gz\n"
	}
	for _, v := range []string{"18.04", "22.04", "24.04", "26.04", "26.10"} {
		index := `<a href="ubuntu-` + v + `-live-server-amd64.iso">`
		if v == "24.04" || v == "26.04" || v == "26.10" {
			index += `<a href="ubuntu-` + v + `.1-netboot-amd64.tar.gz">`
		}
		w.pages["https://releases.ubuntu.com/"+v+"/"] = index
		w.pages["https://releases.ubuntu.com/"+v+"/SHA256SUMS"] = ""
	}
	for _, v := range []string{"3.25", "3.24", "3.23", "3.22", "3.21", "3.20"} {
		w.pages["https://dl-cdn.alpinelinux.org/alpine/v"+v+"/releases/x86_64/latest-releases.yaml"] = netbootYAML(v + ".1")
	}
	tree := func(version string) string {
		return fmt.Sprintf("[checksums]\nimages/pxeboot/vmlinuz = sha256:%s\nimages/pxeboot/initrd.img = sha256:%s\n[release]\nversion = %s\n", zeros, zeros, version)
	}
	for _, v := range []string{"43", "44", "45"} {
		w.pages[fmt.Sprintf(Fedora.Base, v)+"/.treeinfo"] = tree(v)
	}
	for _, v := range []string{"8", "9", "10"} {
		w.pages[fmt.Sprintf(Rocky.Base, v)+"/.treeinfo"] = tree(v + ".3")
		w.pages[fmt.Sprintf(Alma.Base, v)+"/.treeinfo"] = tree(v)
	}
	return w
}

func discover(t *testing.T, w web, name string) ([]string, error) {
	t.Helper()
	now := func() time.Time { return time.Date(2026, 12, 29, 0, 0, 0, 0, time.UTC) }
	for _, s := range Official() {
		switch src := s.(type) {
		case Ubuntu:
			src.Now = now
			s = src
		case Alpine:
			src.Now = now
			s = src
		}
		if s.Name() != name {
			continue
		}
		offers, err := Discover(context.Background(), &http.Client{Transport: w}, s)
		var got []string
		for _, o := range offers {
			got = append(got, o.Version+" "+o.Latest)
		}
		return got, err
	}
	t.Fatal("no provider " + name)
	return nil, nil
}

func TestEachProviderOffersItsSupportedReleasesNewestFirst(t *testing.T) {
	for name, want := range map[string][]string{
		"debian":   {"13 13.8", "12 12.15"},
		"ubuntu":   {"26.10 26.10", "26.04 26.04", "24.04 24.04"},
		"alpine":   {"latest 3.25.1", "3.25 3.25.1", "3.24 3.24.1", "3.23 3.23.1", "3.22 3.22.1"},
		"fedora":   {"45 45", "44 44", "43 43"},
		"rocky":    {"10 10.3", "9 9.3"},
		"alma":     {"10 10", "9 9"},
		"arch":     {"latest 2026.12.01"},
		"opensuse": {"tumbleweed " + strings.Fields(fixture(t, "opensuse-products"))[2]},
	} {
		got, err := discover(t, official(t), name)
		if name == "ubuntu" {
			for i := range got {
				got[i] = strings.TrimSuffix(got[i], ".1")
			}
		}
		if err != nil || !slices.Equal(got, want) {
			t.Errorf("%s: got %q, %v, want %q", name, got, err, want)
		}
	}
}

func TestAVersionWithoutBootFilesIsNotOffered(t *testing.T) {
	w := official(t)
	w.gone = []string{"releases/43/Everything/x86_64/os/images/pxeboot/vmlinuz"}
	got, err := discover(t, w, "fedora")
	if err != nil || !slices.Equal(got, []string{"45 45", "44 44"}) {
		t.Fatalf("%q, %v", got, err)
	}
}

func TestAServerThatDoesNotAnswerFailsTheProviderInsteadOfShorteningItsList(t *testing.T) {
	w := official(t)
	w.down = []string{"releases/43/"}
	if got, err := discover(t, w, "fedora"); err == nil {
		t.Fatalf("offered %q", got)
	}
}

func TestAHostileVersionStringNeverBecomesAnImage(t *testing.T) {
	for _, hostile := range []string{"../etc", "13/../..", "9'; reboot #", "3.22 inst.ks=x", "latest\nx", "", "9?x"} {
		for _, s := range Official() {
			entry, ok := Offered(s, Offer{Version: hostile, Codename: "trixie"})
			if ok {
				t.Errorf("%s made %q from %q", s.Name(), entry.Ref, hostile)
			}
		}
	}
	w := official(t)
	w.pages["https://deb.debian.org/debian/dists/stable/Release"] = "Version: 13.8\nCodename: trixie/../../x\n"
	if got, err := discover(t, w, "debian"); err == nil {
		t.Fatalf("offered %q", got)
	}
	for _, o := range []Offer{{Version: "13", Codename: "a b"}, {Version: "13", Latest: "13.8 $(x)"}} {
		if e, ok := Offered(Official()[0], o); ok {
			t.Errorf("made %q from %+v", e.Ref, o)
		}
	}
}

func TestOnlyVersionsOutsideTheBuiltInCatalogAreMarkedUntested(t *testing.T) {
	ubuntu := Official()[1]
	for version, untested := range map[string]bool{"26.04": false, "26.10": true} {
		e, ok := Offered(ubuntu, Offer{Version: version})
		if !ok || slices.Contains(e.Notes, Untested) != untested {
			t.Errorf("%s: %q", version, e.Notes)
		}
	}
}
