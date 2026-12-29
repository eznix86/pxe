package cli

import (
	"net/netip"
	"strings"
	"testing"
	"time"

	"github.com/eznix86/pxe/internal/app"
	"github.com/eznix86/pxe/internal/cache"
	"github.com/eznix86/pxe/internal/event"
	"github.com/eznix86/pxe/internal/fakemirror"
)

func TestPlainOutputSendsTheUserToTheScreenOnlyWithoutPrefill(t *testing.T) {
	ip := netip.MustParseAddr("10.0.0.2")
	for _, prefilled := range []bool{false, true} {
		p := &printer{prefilled: prefilled, image: app.Image{InitrdName: "installer"}}
		p.line(event.TransferStarted{ID: 1, IP: ip, Path: "initrd.gz", Role: event.RoleInitrd, Total: 10, Started: time.Now()})
		line := p.line(event.TransferFinished{ID: 1, At: time.Now()})
		if strings.Contains(line, "look at the machine's screen") == prefilled {
			t.Errorf("prefilled=%v: %q", prefilled, line)
		}
	}
}

func TestServingGoesOnAfterOneClientFailsAndStopsWhenTheServerFails(t *testing.T) {
	events := make(chan event.Event, 3)
	events <- event.ClientFailed{MAC: "aa", Reason: "send the offer: refused"}
	events <- event.MachineSeen{MAC: "bb"}
	events <- event.ServerFailed{Reason: "listener closed"}
	var out strings.Builder
	err := follow(t.Context(), events, &printer{}, &out)
	if err == nil || err.Error() != "listener closed" || !strings.Contains(out.String(), "aa: send the offer: refused\nbb connected") {
		t.Fatalf("error %v, output:\n%s", err, out.String())
	}
}

func TestPullShowsTheImageDownloadAfterTheBorrowedLoader(t *testing.T) {
	m := fakemirror.New(t)
	var out strings.Builder
	a := app.App{Cache: cache.New(t.TempDir()), Sources: m.Catalog, Client: m.Client}
	if err := pullImage(t.Context(), a, "arch:latest", &out); err != nil {
		t.Fatal(err)
	}
	if got := strings.Count(out.String(), "100%"); got != 2 {
		t.Fatalf("%d downloads shown:\n%s", got, out.String())
	}
}
