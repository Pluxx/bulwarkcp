package wordfence

import (
	"cmp"
	"strings"
)

// Compare orders versions as version_compare of PHP does, which WordPress uses.
func Compare(a, b string) int {
	x, y := parts(a), parts(b)
	for i := range min(len(x), len(y)) {
		if c := comparePart(x[i], y[i]); c != 0 {
			return c
		}
	}
	switch {
	case len(x) > len(y):
		return compareRest(x[len(y)])
	case len(x) < len(y):
		return -compareRest(y[len(x)])
	}
	return 0
}

// compareRest: 1.0.1 and 1.0pl1 come after 1.0, but 1.0rc1 before it.
func compareRest(part string) int {
	if isNumber(part) {
		return 1
	}
	return cmp.Compare(rank(part), rankNumber)
}

// parts splits at anything but letters and digits, and between those two.
func parts(version string) (out []string) {
	const none, digit, letter = 0, 1, 2
	last, start := none, 0
	for i := range len(version) + 1 {
		kind := none
		if i < len(version) {
			switch c := version[i]; {
			case c >= '0' && c <= '9':
				kind = digit
			case c >= 'a' && c <= 'z', c >= 'A' && c <= 'Z':
				kind = letter
			}
		}
		if kind == last {
			continue
		}
		if last != none {
			out = append(out, version[start:i])
		}
		last, start = kind, i
	}
	return out
}

func isNumber(part string) bool { return part[0] >= '0' && part[0] <= '9' }

func comparePart(a, b string) int {
	if isNumber(a) && isNumber(b) {
		a, b = strings.TrimLeft(a, "0"), strings.TrimLeft(b, "0")
		return cmp.Or(cmp.Compare(len(a), len(b)), strings.Compare(a, b))
	}
	of := func(part string) int {
		if isNumber(part) {
			return rankNumber
		}
		return rank(part)
	}
	return cmp.Compare(of(a), of(b))
}

const rankNumber = 4

// rank knows the words of PHP, also shortened. Others come before all of them.
func rank(word string) int {
	for _, known := range []struct {
		word string
		rank int
	}{{"dev", 0}, {"alpha", 1}, {"a", 1}, {"beta", 2}, {"b", 2}, {"RC", 3}, {"rc", 3}, {"pl", 5}, {"p", 5}} {
		if strings.HasPrefix(word, known.word) {
			return known.rank
		}
	}
	return -1
}
