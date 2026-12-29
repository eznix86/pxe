package boot

import (
	"bytes"
	"strconv"
	"testing"
	"time"

	"github.com/eznix86/pxe/internal/preseed"
)

func TestTFTPDeliversTheWholeFile(t *testing.T) {
	previous := tftpTimeout
	tftpTimeout = 100 * time.Millisecond
	t.Cleanup(func() { tftpTimeout = previous })
	f := start(t, preseed.Options{})
	defer f.finish()
	cases := map[string]struct {
		file string
		plan transferPlan
	}{
		"with a lost block":                  {"di/linux", transferPlan{block: maxBlock, window: 1, drop: 3}},
		"with a lost block inside a window":  {"di/linux", transferPlan{block: maxBlock, window: 8, drop: 3}},
		"with a lost block ending a window":  {"di/linux", transferPlan{block: maxBlock, window: 8, drop: 8}},
		"in 1024 byte blocks":                {"di/linux", transferPlan{block: 1024, window: 4}},
		"past block number 65535":            {"di/initrd.gz", transferPlan{block: 8, window: maxWindow}},
		"past block 65535 with a lost block": {"di/initrd.gz", transferPlan{block: 8, window: maxWindow, drop: 65536}},
	}
	for name, c := range cases {
		t.Run(name, func(t *testing.T) {
			if blocks := len(f.files[c.file]) / c.plan.block; c.plan.block == 8 && blocks <= 65535 {
				t.Fatal("only " + strconv.Itoa(blocks) + " blocks: the numbers do not roll over")
			}
			if got := tftpFetch(t, f.server.TFTPAddr(), c.file, c.plan); !bytes.Equal(got.data, f.files[c.file]) {
				t.Fatalf("received %d of %d bytes", len(got.data), len(f.files[c.file]))
			}
		})
	}
}
