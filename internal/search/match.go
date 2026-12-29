package search

import (
	"slices"
	"strings"
	"unicode"
)

const (
	shortestTypo = 4
	longWord     = 6
)

func Filter[T any](items []T, query string, text func(T) string) []T {
	words := strings.Fields(strings.ToLower(query))
	having := func(has func(text, word string) bool) []T {
		var out []T
		for _, item := range items {
			in := strings.ToLower(text(item))
			if !slices.ContainsFunc(words, func(w string) bool { return !has(in, w) }) {
				out = append(out, item)
			}
		}
		return out
	}
	if exact := having(strings.Contains); len(exact) > 0 {
		return exact
	}
	return having(resembles)
}

func resembles(text, word string) bool {
	if strings.Contains(text, word) {
		return true
	}
	if len([]rune(word)) < shortestTypo || strings.ContainsFunc(word, unicode.IsDigit) {
		return false
	}
	known := strings.FieldsFunc(text, func(r rune) bool { return !unicode.IsLetter(r) && !unicode.IsDigit(r) })
	return slices.ContainsFunc(known, func(k string) bool { return isTypo([]rune(word), []rune(k)) })
}

func isTypo(word, known []rune) bool {
	if len(known) == 0 {
		return false
	}
	allowed := 1
	if len(word) >= longWord && word[0] == known[0] {
		allowed = 2
	}
	return min(edits(word, known), edits(word, known[:min(len(word), len(known))])) <= allowed
}

func edits(from, to []rune) int {
	var earlier []int
	last := make([]int, len(to)+1)
	for i := range last {
		last[i] = i
	}
	for row := 1; row <= len(from); row++ {
		next := []int{row}
		for column := 1; column <= len(to); column++ {
			cost := 1
			if from[row-1] == to[column-1] {
				cost = 0
			}
			best := min(last[column]+1, next[column-1]+1, last[column-1]+cost)
			if row > 1 && column > 1 && from[row-1] == to[column-2] && from[row-2] == to[column-1] {
				best = min(best, earlier[column-2]+1)
			}
			next = append(next, best)
		}
		earlier, last = last, next
	}
	return last[len(to)]
}
