package versions

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"sync"
	"time"

	"github.com/eznix86/pxe/internal/source"
)

const (
	MaxAge  = 24 * time.Hour
	maxFile = 1 << 20
)

var timeout = 5 * time.Second

type known struct {
	Checked time.Time      `json:"checked"`
	Offers  []source.Offer `json:"offers"`
}

type Store struct {
	Path string
	Now  func() time.Time
}

func (s Store) now() time.Time {
	if s.Now == nil {
		return time.Now()
	}
	return s.Now()
}

func (s Store) load() map[string]known {
	saved := map[string]known{}
	if s.Path == "" {
		return saved
	}
	f, err := os.Open(s.Path)
	if err != nil {
		return saved
	}
	defer func() { _ = f.Close() }()
	if json.NewDecoder(io.LimitReader(f, maxFile)).Decode(&saved) != nil || saved == nil {
		return map[string]known{}
	}
	return saved
}

func (s Store) save(saved map[string]known) error {
	if s.Path == "" {
		return nil
	}
	raw, err := json.MarshalIndent(saved, "", "  ")
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(s.Path), 0o755); err != nil {
		return err
	}
	f, err := os.CreateTemp(filepath.Dir(s.Path), ".versions-*")
	if err != nil {
		return err
	}
	defer func() { _ = os.Remove(f.Name()) }()
	_, err = f.Write(raw)
	if closing := f.Close(); err == nil {
		err = closing
	}
	if err != nil {
		return err
	}
	return os.Rename(f.Name(), s.Path)
}

func entries(src source.Source, k known) []source.Entry {
	var out []source.Entry
	for _, o := range k.Offers {
		if e, ok := source.Offered(src, o); ok {
			if o.Latest != "" {
				e.Latest = o.Latest
			}
			out = append(out, e)
		}
	}
	if len(out) == 0 {
		return source.Builtin(src)
	}
	return out
}

func (s Store) Entries(catalog source.Catalog) []source.Entry {
	saved := s.load()
	var all []source.Entry
	for _, src := range catalog {
		all = append(all, entries(src, saved[src.Name()])...)
	}
	return all
}

func (s Store) Refresh(ctx context.Context, client *http.Client, catalog source.Catalog, force bool) (int, []string, error) {
	saved, now := s.load(), s.now()
	found := make([][]source.Offer, len(catalog))
	problems := make([]error, len(catalog))
	var work sync.WaitGroup
	for i, src := range catalog {
		if age := now.Sub(saved[src.Name()].Checked); !force && age >= 0 && age < MaxAge {
			continue
		}
		work.Go(func() {
			bounded, cancel := context.WithTimeout(ctx, timeout)
			defer cancel()
			found[i], problems[i] = source.Discover(bounded, client, src)
		})
	}
	work.Wait()
	if err := ctx.Err(); err != nil {
		return 0, nil, err
	}
	var warnings []string
	added, changed := 0, false
	saved = s.load()
	for i, src := range catalog {
		switch {
		case problems[i] != nil:
			warnings = append(warnings, fmt.Sprintf("%s: could not check for new versions, showing the last known list", src.Title()))
		case found[i] != nil && !saved[src.Name()].Checked.After(now):
			before := entries(src, saved[src.Name()])
			saved[src.Name()] = known{Checked: now, Offers: found[i]}
			changed = true
			for _, e := range entries(src, saved[src.Name()]) {
				if !slices.ContainsFunc(before, func(b source.Entry) bool { return b.Ref == e.Ref }) {
					added++
				}
			}
		}
	}
	slices.Sort(warnings)
	if !changed {
		return added, warnings, nil
	}
	return added, warnings, s.save(saved)
}
