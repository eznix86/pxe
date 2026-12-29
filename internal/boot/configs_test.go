package boot

import (
	"net/netip"
	"os"
	"slices"
	"strings"
	"testing"

	"github.com/eznix86/pxe/internal/preseed"
)

var served = netip.MustParseAddrPort("192.168.1.5:8080")

func debianFile(t *testing.T, name string) string {
	t.Helper()
	raw, err := os.ReadFile("testdata/debian13-" + name)
	if err != nil {
		t.Fatal(err)
	}
	return string(raw)
}

func linesStarting(text, word string) [][]string {
	var out [][]string
	for line := range strings.SplitSeq(text, "\n") {
		if fields := strings.Fields(line); len(fields) > 0 && fields[0] == word {
			out = append(out, fields[1:])
		}
	}
	return out
}

func rewrite(t *testing.T, name, content string) string {
	t.Helper()
	p, err := preseed.New(preseed.Options{Hostname: "box"})
	if err != nil {
		t.Fatal(err)
	}
	layout := testLayout
	layout.GrubConfig = "grub.cfg"
	edit, ok := rewriter(layout, served, p)(name)
	if !ok {
		t.Fatalf("%s is not rewritten", name)
	}
	return string(edit([]byte(content)))
}

func TestEveryEntryOfDebiansGrubMenuLoadsOverHTTPAndFallsBackToTFTP(t *testing.T) {
	original := debianFile(t, "grub.cfg")
	out := rewrite(t, "grub.cfg", original)
	kernels := linesStarting(original, "linux")
	if len(kernels) != 26 {
		t.Fatalf("the menu has %d kernel lines", len(kernels))
	}
	local := linesStarting(out, "linux")
	var remote []string
	for line := range strings.SplitSeq(out, "\n") {
		if rest, ok := strings.CutPrefix(strings.TrimSpace(line), "if linux (http,192.168.1.5:8080)"); ok {
			remote = append(remote, strings.TrimSuffix(rest, "; then"))
		}
	}
	if len(local) != len(kernels) || len(remote) != len(kernels) {
		t.Fatalf("%d fallback and %d HTTP entries for %d kernels", len(local), len(remote), len(kernels))
	}
	for i, kernel := range kernels {
		checkGrubEntry(t, i, kernel, local[i], remote[i])
	}
	if opened, closed := len(linesStarting(out, "if")), strings.Count(out, "fi\n"); opened > closed {
		t.Errorf("%d if and %d fi", opened, closed)
	}
}

func checkGrubEntry(t *testing.T, i int, kernel, local []string, remote string) {
	t.Helper()
	if strings.Join(local, " ") != remote {
		t.Errorf("entry %d differs between HTTP and TFTP: %q, %v", i, remote, local)
	}
	cut := slices.Index(local, "---")
	if cut < 0 || !slices.Equal(local[cut:], kernel[slices.Index(kernel, "---"):]) {
		t.Errorf("entry %d changed what follows ---: %v", i, local)
		return
	}
	if !slices.Contains(local[:cut], "preseed/url=http://192.168.1.5:8080/preseed.cfg/${net_default_mac}") {
		t.Errorf("entry %d has no preseed address: %v", i, local)
	}
	for _, arg := range kernel[:slices.Index(kernel, "---")] {
		if !strings.HasPrefix(arg, "priority=") && !slices.Contains(local, arg) {
			t.Errorf("entry %d lost %q", i, arg)
		}
	}
}

func TestEveryKernelLineOfDebiansPxelinuxMenuGetsThePrefillArguments(t *testing.T) {
	for _, name := range []string{"txt.cfg", "adtxt.cfg"} {
		original := debianFile(t, name)
		out := rewrite(t, name, original)
		before, after := linesStarting(original, "append"), linesStarting(out, "append")
		if len(before) == 0 || len(before) != len(after) {
			t.Fatalf("%s: %d and %d append lines", name, len(before), len(after))
		}
		for i, args := range after {
			cut := slices.Index(args, "---")
			if cut < 0 || !slices.Contains(args[:cut], "preseed/url=http://192.168.1.5:8080/preseed.cfg") ||
				!slices.ContainsFunc(args, func(a string) bool { return strings.HasPrefix(a, "initrd=") }) ||
				!slices.Equal(args[cut:], before[i][slices.Index(before[i], "---"):]) {
				t.Errorf("%s line %d: %v", name, i, args)
			}
		}
	}
}
