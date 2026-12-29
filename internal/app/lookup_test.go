package app

import (
	"context"
	"errors"
	"path/filepath"
	"strings"
	"testing"

	"github.com/eznix86/pxe/internal/cache"
	"github.com/eznix86/pxe/internal/fakemirror"
	"github.com/eznix86/pxe/internal/versions"
)

func fresh(t *testing.T) App {
	t.Helper()
	m := fakemirror.New(t)
	dir := t.TempDir()
	return App{Cache: cache.New(dir), Sources: m.Catalog, Client: m.Client, Known: versions.Store{Path: filepath.Join(dir, "versions.json")}}
}

func TestPullingADiscoveredVersionNeedsNoSearchFirst(t *testing.T) {
	a := fresh(t)
	if _, err := a.Pull(t.Context(), "alpine:3.24", nil); err != nil {
		t.Fatal(err)
	}
	if image, err := a.Image("alpine:3.24"); err != nil || image.Version != "3.24" {
		t.Fatal(image, err)
	}
}

func TestAnUnknownVersionSaysWhatTheProviderOffers(t *testing.T) {
	err := fresh(t).Lookup(t.Context(), "alpine:9.9")
	if err == nil || !strings.Contains(err.Error(), `unknown image "alpine:9.9": Alpine Linux offers alpine:latest, alpine:3.24`) {
		t.Fatal(err)
	}
}

func TestACancelledPullLeavesNothingListed(t *testing.T) {
	a := fresh(t)
	ctx, cancel := context.WithCancel(t.Context())
	_, err := a.Pull(ctx, "debian:13", func(int64, int64) { cancel() })
	listing, listErr := a.Cache.List()
	if !errors.Is(err, context.Canceled) || listErr != nil || len(listing.Images) != 0 || len(listing.Warnings) != 0 {
		t.Fatal(err, listErr, listing)
	}
}
