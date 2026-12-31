package coding

import (
	"strings"
	"unicode"
)

// Visible drops what a person can't see but a model would read, or what controls a terminal.
func Visible(s string) string {
	return strings.Map(func(r rune) rune {
		switch {
		case r == '\n' || r == '\t':
			return r
		case unicode.In(r, unicode.Zl, unicode.Zp):
			return ' '
		case r == unicode.ReplacementChar || unicode.In(r, unicode.Cc, unicode.Cf, unicode.Co, unicode.Cs, unicode.Variation_Selector, unicode.Other_Default_Ignorable_Code_Point):
			return -1
		}
		return r
	}, strings.ToValidUTF8(s, ""))
}

// PlainWords is what is visible, without tabs, and cut after most characters.
func PlainWords(s string, most int) string {
	s = strings.ReplaceAll(Visible(s), "\t", " ")
	if runes := []rune(s); len(runes) > most {
		s = string(runes[:most]) + "…"
	}
	return strings.TrimSpace(s)
}
