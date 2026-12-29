package cli

import (
	"io"
	"os"
	"testing"

	"github.com/eznix86/pxe/internal/app"
)

func TestControlCharactersNeverReachTheTerminalFromACommand(t *testing.T) {
	read, write, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	stdout, stderr := os.Stdout, os.Stderr
	os.Stdout, os.Stderr = write, write
	root := Root(app.App{}, "")
	os.Stdout, os.Stderr = stdout, stderr
	for _, out := range []io.Writer{root.OutOrStdout(), root.ErrOrStderr()} {
		if _, err := io.WriteString(out, "a\x1b]0;x\x07\rb\tc\n"); err != nil {
			t.Fatal(err)
		}
	}
	_ = write.Close()
	got, err := io.ReadAll(read)
	if err != nil || string(got) != "a]0;xb\tc\na]0;xb\tc\n" {
		t.Fatalf("%q, %v", got, err)
	}
}
