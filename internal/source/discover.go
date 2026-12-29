package source

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"
)

func clock(now func() time.Time) time.Time {
	if now == nil {
		return time.Now()
	}
	return now()
}

func Discover(ctx context.Context, client *http.Client, s Source) ([]Offer, error) {
	candidates, err := s.Candidates(ctx, client)
	if err != nil {
		return nil, err
	}
	checked := make([]Offer, len(candidates))
	problems := make([]error, len(candidates))
	var work sync.WaitGroup
	for i, o := range candidates {
		work.Go(func() { checked[i], problems[i] = bootable(ctx, client, s, o) })
	}
	work.Wait()
	var offers []Offer
	for i, err := range problems {
		switch {
		case err == nil:
			offers = append(offers, checked[i])
		case !errors.Is(err, errUnusable):
			return nil, err
		}
	}
	slices.SortFunc(offers, func(a, b Offer) int { return CompareVersions(b.Version, a.Version) })
	if n := s.Window(); n > 0 && len(offers) > n {
		offers = offers[:n]
	}
	if len(offers) == 0 {
		return nil, fmt.Errorf("%s lists no version that can boot: %w", s.Name(), errors.Join(append(problems, errUnusable)...))
	}
	return offers, nil
}

func bootable(ctx context.Context, client *http.Client, s Source, o Offer) (Offer, error) {
	entry, ok := Offered(s, o)
	if !ok {
		return o, fmt.Errorf("%s version %q: %w", s.Name(), o.Version, errUnusable)
	}
	release, err := entry.Resolve(ctx, client)
	if err != nil {
		return o, err
	}
	for _, f := range release.Files {
		res, err := Do(ctx, client, http.MethodHead, f.URL, true)
		if err != nil {
			return o, err
		}
		_ = res.Body.Close()
	}
	if release.Version != "" && latestPattern.MatchString(release.Version) {
		o.Latest = release.Version
	}
	return o, nil
}

func CompareVersions(a, b string) int {
	as, bs := strings.Split(a, "."), strings.Split(b, ".")
	for i := range min(len(as), len(bs)) {
		x, errX := strconv.Atoi(as[i])
		y, errY := strconv.Atoi(bs[i])
		switch {
		case errX != nil && errY != nil:
			if c := strings.Compare(as[i], bs[i]); c != 0 {
				return c
			}
		case errX != nil:
			return 1
		case errY != nil:
			return -1
		case x != y:
			return x - y
		}
	}
	return len(as) - len(bs)
}
