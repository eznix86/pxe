package app

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/eznix86/pxe/internal/cache"
	"github.com/eznix86/pxe/internal/fakemirror"
	"github.com/eznix86/pxe/internal/source"
)

func TestSSHKeyFileIsReadAndAPrivateKeyIsRefusedWithoutEchoingIt(t *testing.T) {
	path := filepath.Join(t.TempDir(), "key")
	answers := Answers{User: "ann", SSHKeyFile: path}
	if err := os.WriteFile(path, []byte("ssh-ed25519 AAAAC3NzaC1lZDI1NTE5AAAAIGx5 ann@mac\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	p, err := Prefill(answers)
	if err != nil || !strings.Contains(string(p.Render()), "ssh-ed25519 AAAAC3") {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte("-----BEGIN KEY-----\nTOPSECRET\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := Prefill(answers); err == nil || strings.Contains(err.Error(), "TOPSECRET") {
		t.Fatalf("got %v", err)
	}
}

func TestListingImagesNeedsNoNetworkAndPrefillIsRefusedOutsideDebian(t *testing.T) {
	a := App{Cache: cache.New(t.TempDir()), Sources: source.Official()}
	got, err := a.Images(t.Context())
	if err != nil || len(got.Images) != len(source.Official().Entries()) {
		t.Fatalf("listed %+v, %v", got, err)
	}
	prefill, err := Prefill(Answers{Hostname: "box"})
	if err != nil {
		t.Fatal(err)
	}
	for _, image := range got.Images {
		_, err := a.Serve(t.Context(), image.Ref, ServeOptions{Prefill: prefill})
		refused := err != nil && strings.Contains(err.Error(), "prefill works only with Debian")
		if refused == strings.HasPrefix(image.Ref, "debian:") {
			t.Errorf("%s: %v", image.Ref, err)
		}
	}
}

func TestPullSaysWhichFilesHaveNoPublishedChecksum(t *testing.T) {
	m := fakemirror.New(t)
	a := App{Cache: cache.New(t.TempDir()), Sources: m.Catalog, Client: m.Client}
	got, err := a.Pull(t.Context(), "ubuntu:26.04", nil)
	if err != nil || len(got.Notices) != 1 || !strings.HasPrefix(got.Notices[0], "no checksum is published for ubuntu-26.04.1-netboot-amd64.tar.gz") {
		t.Fatalf("got %+v, %v", got, err)
	}
}
