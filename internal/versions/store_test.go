package versions

import (
	"context"
	"errors"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/eznix86/pxe/internal/source"
)

type fake struct {
	name   string
	offers []string
	err    error
	asked  *atomic.Int32
	block  bool
}

func (f fake) Name() string            { return f.name }
func (f fake) Title() string           { return f.name }
func (f fake) Window() int             { return 0 }
func (f fake) Builtin() []source.Offer { return []source.Offer{{Version: "1"}} }

func (f fake) Entry(o source.Offer) (source.Entry, bool) {
	ok := o.Version != "" && !strings.ContainsAny(o.Version, "./ ")
	return source.Entry{
		Ref: f.name + ":" + o.Version,
		Resolve: func(context.Context, *http.Client) (source.Release, error) {
			return source.Release{}, nil
		},
	}, ok
}

func (f fake) Candidates(ctx context.Context, _ *http.Client) ([]source.Offer, error) {
	f.asked.Add(1)
	if f.block {
		<-ctx.Done()
		return nil, ctx.Err()
	}
	var out []source.Offer
	for _, v := range f.offers {
		out = append(out, source.Offer{Version: v})
	}
	return out, f.err
}

func refs(s Store, c source.Catalog) []string {
	var out []string
	for _, e := range s.Entries(c) {
		out = append(out, e.Ref)
	}
	return out
}

func refresh(t *testing.T, s Store, c source.Catalog, force bool) []string {
	t.Helper()
	_, warnings, err := s.Refresh(t.Context(), http.DefaultClient, c, force)
	if err != nil {
		t.Fatal(err)
	}
	return warnings
}

func TestWithoutASavedListTheBuiltInCatalogIsShown(t *testing.T) {
	var asked atomic.Int32
	got := refs(Store{Path: filepath.Join(t.TempDir(), "v.json")}, source.Catalog{fake{name: "a", asked: &asked}})
	if !slices.Equal(got, []string{"a:1"}) || asked.Load() != 0 {
		t.Fatal(got, asked.Load())
	}
}

func TestOneProviderFailingKeepsItsLastListAndLetsTheOthersUpdate(t *testing.T) {
	var asked atomic.Int32
	s := Store{Path: filepath.Join(t.TempDir(), "v.json")}
	refresh(t, s, source.Catalog{fake{name: "a", offers: []string{"2"}, asked: &asked}, fake{name: "b", offers: []string{"2"}, asked: &asked}}, true)
	warnings := refresh(t, s, source.Catalog{fake{name: "a", err: errors.New("down"), asked: &asked}, fake{name: "b", offers: []string{"3"}, asked: &asked}}, true)
	got := refs(s, source.Catalog{fake{name: "a"}, fake{name: "b"}})
	if !slices.Equal(got, []string{"a:2", "b:3"}) || len(warnings) != 1 || !strings.HasPrefix(warnings[0], "a: ") {
		t.Fatal(got, warnings)
	}
}

func TestASlowProviderGivesUpAfterTheTimeout(t *testing.T) {
	previous := timeout
	timeout = 20 * time.Millisecond
	t.Cleanup(func() { timeout = previous })
	var asked atomic.Int32
	warnings := refresh(t, Store{}, source.Catalog{fake{name: "a", block: true, asked: &asked}}, true)
	if len(warnings) != 1 {
		t.Fatal(warnings)
	}
}

func TestASavedListIsAskedAgainOnlyWhenItIsADayOldOrForced(t *testing.T) {
	now := time.Date(2026, 12, 29, 12, 0, 0, 0, time.UTC)
	path := filepath.Join(t.TempDir(), "v.json")
	at := func(age time.Duration) Store {
		return Store{Path: path, Now: func() time.Time { return now.Add(age) }}
	}
	var asked atomic.Int32
	c := source.Catalog{fake{name: "a", offers: []string{"2"}, asked: &asked}}
	for _, step := range []struct {
		age   time.Duration
		force bool
		asked int32
	}{{0, false, 1}, {23 * time.Hour, false, 1}, {23 * time.Hour, true, 2}, {48 * time.Hour, false, 3}} {
		refresh(t, at(step.age), c, step.force)
		if asked.Load() != step.asked {
			t.Fatalf("%+v: asked %d times", step, asked.Load())
		}
	}
}

func TestASavedFileWithBadVersionsOrBadJSONFallsBackToTheBuiltInCatalog(t *testing.T) {
	path := filepath.Join(t.TempDir(), "v.json")
	for _, saved := range []string{"{", `{"a":{"offers":[{"version":"../x"}]}}`} {
		if err := os.WriteFile(path, []byte(saved), 0o644); err != nil {
			t.Fatal(err)
		}
		if got := refs(Store{Path: path}, source.Catalog{fake{name: "a"}}); !slices.Equal(got, []string{"a:1"}) {
			t.Errorf("%s: %q", saved, got)
		}
	}
}

func TestARefreshCountsTheVersionsThatWereNotListedBefore(t *testing.T) {
	s := Store{Path: filepath.Join(t.TempDir(), "v.json")}
	var asked atomic.Int32
	for _, want := range []int{2, 0} {
		added, _, err := s.Refresh(t.Context(), http.DefaultClient, source.Catalog{fake{name: "a", offers: []string{"1", "2", "3"}, asked: &asked}}, true)
		if err != nil || added != want {
			t.Fatal(added, err, want)
		}
	}
}

func TestASavedFileThatSaysNullIsIgnored(t *testing.T) {
	path := filepath.Join(t.TempDir(), "v.json")
	if err := os.WriteFile(path, []byte("null"), 0o644); err != nil {
		t.Fatal(err)
	}
	var asked atomic.Int32
	refresh(t, Store{Path: path}, source.Catalog{fake{name: "a", offers: []string{"2"}, asked: &asked}}, true)
}

func TestNothingIsSavedWhenNothingWasFound(t *testing.T) {
	path := filepath.Join(t.TempDir(), "v.json")
	var asked atomic.Int32
	refresh(t, Store{Path: path}, source.Catalog{fake{name: "a", err: errors.New("down"), asked: &asked}}, true)
	if _, err := os.Stat(path); !errors.Is(err, os.ErrNotExist) {
		t.Fatal(err)
	}
}

func TestANewerListFromAnotherProcessIsKept(t *testing.T) {
	path := filepath.Join(t.TempDir(), "v.json")
	now := time.Date(2026, 12, 29, 12, 0, 0, 0, time.UTC)
	at := func(age time.Duration) Store {
		return Store{Path: path, Now: func() time.Time { return now.Add(age) }}
	}
	var asked atomic.Int32
	c := func(version string) source.Catalog {
		return source.Catalog{fake{name: "a", offers: []string{version}, asked: &asked}}
	}
	refresh(t, at(time.Hour), c("3"), true)
	refresh(t, at(0), c("2"), true)
	if got := refs(at(0), c("1")); !slices.Equal(got, []string{"a:3"}) {
		t.Fatal(got)
	}
}
