package preseed

import (
	"crypto/sha512"
	"fmt"
	"strings"
	"testing"
)

func repeated(block []byte, n int) []byte {
	out := make([]byte, 0, n+len(block))
	for len(out) < n {
		out = append(out, block...)
	}
	return out[:n]
}

func sum(parts ...[]byte) []byte {
	h := sha512.New()
	for _, p := range parts {
		h.Write(p)
	}
	return h.Sum(nil)
}

func sha512Crypt(password, salt string, rounds int) string {
	p, s := []byte(password), []byte(salt[:min(len(salt), 16)])
	alternate := sum(p, s, p)
	first := append(append(append([]byte{}, p...), s...), repeated(alternate, len(p))...)
	for n := len(p); n > 0; n >>= 1 {
		if n&1 != 0 {
			first = append(first, alternate...)
		} else {
			first = append(first, p...)
		}
	}
	a := sum(first)
	var allP, allS []byte
	for range p {
		allP = append(allP, p...)
	}
	for range 16 + int(a[0]) {
		allS = append(allS, s...)
	}
	dp, ds := repeated(sum(allP), len(p)), repeated(sum(allS), len(s))
	c := a
	for i := range rounds {
		var parts [][]byte
		if i&1 != 0 {
			parts = append(parts, dp)
		} else {
			parts = append(parts, c)
		}
		if i%3 != 0 {
			parts = append(parts, ds)
		}
		if i%7 != 0 {
			parts = append(parts, dp)
		}
		if i&1 != 0 {
			parts = append(parts, c)
		} else {
			parts = append(parts, dp)
		}
		c = sum(parts...)
	}
	const alphabet = "./0123456789ABCDEFGHIJKLMNOPQRSTUVWXYZabcdefghijklmnopqrstuvwxyz"
	var out strings.Builder
	encode := func(value, chars int) {
		for range chars {
			out.WriteByte(alphabet[value&63])
			value >>= 6
		}
	}
	for i := range 21 {
		group := [3]int{i, i + 21, i + 42}
		at := func(k int) int { return int(c[group[(i+k)%3]]) }
		encode(at(0)<<16|at(1)<<8|at(2), 4)
	}
	encode(int(c[63]), 2)
	return fmt.Sprintf("$6$rounds=%d$%s$%s", rounds, s, out.String())
}

func TestTheReferenceSHA512CryptGivesTheSpecificationVectors(t *testing.T) {
	for _, v := range []struct {
		password, salt string
		rounds         int
		want           string
	}{
		{"Hello world!", "saltstringsaltstring", 10000, "$6$rounds=10000$saltstringsaltst$OW1/O6BYHV6BcXZu8QVeXbDWra3Oeqh0sbHbbMCVNSnCM/UrjmM0Dp8vOuZeHBy/YTBmSK6H9qs/y3RnOaw5v."},
		{"This is just a test", "toolongsaltstring", 5000, "$6$rounds=5000$toolongsaltstrin$lQ8jolhgVRVhY4b5pZKaysCLi0QBxGoNeKQzQ3glMhwllF7oGDZxUhx1yxdYcz/e1JSbq3y6JMxxl8audkUEm0"},
		{"we have a short salt string but not a short password", "short", 77777, "$6$rounds=77777$short$WuQyW2YR.hBNpjjRhpYD/ifIw05xdfeEyQoMxIXbkvr0gge1a1x3yRULJ5CCaUeOxFmtlcGZelFl5CxtgfiAc0"},
	} {
		if got := sha512Crypt(v.password, v.salt, v.rounds); got != v.want {
			t.Errorf("%q: %s", v.password, got)
		}
	}
}
