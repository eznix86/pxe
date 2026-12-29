package app

import (
	"cmp"
	"slices"
	"strings"

	"github.com/eznix86/pxe/internal/search"
	"github.com/eznix86/pxe/internal/source"
)

func Grouped(images []Image) []Image {
	stored := map[string]bool{}
	for _, i := range images {
		if i.Cached {
			stored[i.Provider] = true
		}
	}
	rank := func(i Image) int {
		if stored[i.Provider] {
			return 0
		}
		return 1
	}
	out := slices.Clone(images)
	slices.SortStableFunc(out, func(a, b Image) int {
		return cmp.Or(
			rank(a)-rank(b),
			strings.Compare(strings.ToLower(a.Provider), strings.ToLower(b.Provider)),
			source.CompareVersions(b.Version, a.Version),
		)
	})
	return out
}

func (i Image) Label() string {
	if strings.Contains(i.Title, " LTS ") {
		return i.Version + " LTS"
	}
	return i.Version
}

func (i Image) searchable() string {
	words := []string{i.Provider, i.Label(), i.Ref, i.Title, i.Latest, strings.Join(i.Notes, " ")}
	if i.Cached {
		words = append(words, "cached")
	}
	return strings.Join(words, " ")
}

func Matching(images []Image, query string) []Image {
	return search.Filter(images, query, Image.searchable)
}
