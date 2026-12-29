package source

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestAScrapedValueThatIsNotAPlainVersionNeverReachesAMenu(t *testing.T) {
	const sum = "0000000000000000000000000000000000000000000000000000000000000000"
	for _, hostile := range []string{"9'; reboot #", "9 inst.ks=x", "", "9.x"} {
		srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if strings.HasSuffix(r.URL.Path, ".treeinfo") {
				_, _ = fmt.Fprintf(w, "[checksums]\nimages/pxeboot/vmlinuz = sha256:%s\nimages/pxeboot/initrd.img = sha256:%s\n[release]\nversion = %s\n", sum, sum, hostile)
				return
			}
			_, _ = fmt.Fprintf(w, "-\n  flavor: alpine-netboot\n  version: %s.1\n  file: alpine-netboot-%s.1-x86_64.tar.gz\n  sha256: %s\n", hostile, hostile, sum)
		}))
		for name, release := range map[string]func() (Release, error){
			"redhat": func() (Release, error) {
				return RedHat{Family: Family{Base: srv.URL + "/%s"}}.release(t.Context(), srv.Client(), "9")
			},
			"alpine": func() (Release, error) {
				return Alpine{Mirror: srv.URL}.release(t.Context(), srv.Client(), "latest-stable")
			},
		} {
			if got, err := release(); err == nil {
				t.Errorf("%s accepted %q: %+v", name, hostile, got.Layout.Menu)
			}
		}
		srv.Close()
	}
}
