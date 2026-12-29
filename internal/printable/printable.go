package printable

import (
	"io"
	"strings"
	"unicode"
)

func Text(s string) string {
	return strings.Map(func(r rune) rune {
		if unicode.IsControl(r) && r != '\n' && r != '\t' {
			return -1
		}
		return r
	}, s)
}

type writer struct{ to io.Writer }

func Writer(to io.Writer) io.Writer { return writer{to} }

func (w writer) Write(p []byte) (int, error) {
	if _, err := io.WriteString(w.to, Text(string(p))); err != nil {
		return 0, err
	}
	return len(p), nil
}
