package advisories

import (
	"cmp"
	"errors"
	"regexp"
	"slices"
	"strconv"
	"strings"
)

// version is one of Composer's: up to four numbers, then a stage such as RC2.
type version struct {
	numbers [4]int
	stage   int
	number  int
}

// The stages in their order. A release has none of its own, and a patch comes after it.
const (
	stageDev = iota
	stageAlpha
	stageBeta
	stageRC
	stageRelease
	stagePatch
)

var (
	versionText = regexp.MustCompile(`(?i)\Av?(\d{1,9})(?:\.(\d{1,9}))?(?:\.(\d{1,9}))?(?:\.(\d{1,9}))?(?:[._-]?(stable|alpha|a|beta|b|rc|patch|pl|p|dev)[.-]?(\d{1,9})?)?(?:\+[0-9A-Za-z.-]*)?\z`)
	stages      = map[string]int{"": stageRelease, "stable": stageRelease, "dev": stageDev, "alpha": stageAlpha, "a": stageAlpha, "beta": stageBeta, "b": stageBeta, "rc": stageRC, "patch": stagePatch, "pl": stagePatch, "p": stagePatch}

	errVersion = errors.New("not a version")
)

// parse also returns how many numbers were written and whether a stage was.
func parse(text string) (v version, written int, staged bool, err error) {
	m := versionText.FindStringSubmatch(text)
	if m == nil {
		return v, 0, false, errVersion
	}
	for i, number := range m[1:5] {
		if number != "" {
			v.numbers[i], _ = strconv.Atoi(number) // digits only, and few
			written = i + 1
		}
	}
	v.stage = stages[strings.ToLower(m[5])]
	v.number, _ = strconv.Atoi(m[6])
	return v, written, m[5] != "", nil
}

func (v version) compare(o version) int {
	return cmp.Or(slices.Compare(v.numbers[:], o.numbers[:]), cmp.Compare(v.stage, o.stage), cmp.Compare(v.number, o.number))
}

// next is the first version above all that start with the first n numbers.
func (v version) next(n int) version {
	out := version{stage: stageDev}
	copy(out.numbers[:n], v.numbers[:n])
	out.numbers[n-1]++
	return out
}

// bound is one comparison. text is the version as it was written, for people.
type bound struct {
	operator string
	version  version
	text     string
}

func (b bound) holds(v version) bool {
	c := v.compare(b.version)
	switch b.operator {
	case ">=":
		return c >= 0
	case ">":
		return c > 0
	case "<=":
		return c <= 0
	case "<":
		return c < 0
	case "!=":
		return c != 0
	}
	return c == 0
}

var (
	hyphen   = regexp.MustCompile(`\s+-\s+`)
	gap      = regexp.MustCompile(`([<>=!~^])\s+`)
	operator = regexp.MustCompile(`\A(>=|<=|==|!=|<>|<|>|=|\^|~)?(.+)\z`)
	wildcard = regexp.MustCompile(`\Av?(\d+(?:\.\d+)*)\.[*xX](?:\.[*xX])*\z`)
)

// affected tells whether a version is inside a constraint such as ">=6.4.0,<6.4.29|>=7.0.0,<7.4.1", and the first one after it that isn't,
// if the constraint names it.
func affected(installed version, constraint string) (hit bool, fixedIn string, err error) {
	for part := range strings.SplitSeq(constraint, "|") {
		if part = strings.TrimSpace(part); part == "" {
			continue // of "||"
		}
		bounds, err := boundsOf(part)
		if err != nil {
			return false, "", err
		}
		if slices.ContainsFunc(bounds, func(b bound) bool { return !b.holds(installed) }) {
			continue
		}
		for _, b := range bounds {
			if b.operator == "<" {
				fixedIn = b.text
			}
		}
		return true, fixedIn, nil
	}
	return false, "", nil
}

func boundsOf(part string) (out []bound, err error) {
	if ends := hyphen.Split(part, -1); len(ends) == 2 {
		low, err1 := one(">=" + ends[0])
		high, err2 := one("<=" + ends[1])
		return append(low, high...), errors.Join(err1, err2)
	}
	for _, word := range strings.FieldsFunc(gap.ReplaceAllString(part, "$1"), func(r rune) bool { return r == ',' || r == ' ' }) {
		more, err := one(word)
		if err != nil {
			return nil, err
		}
		out = append(out, more...)
	}
	return out, nil
}

func one(word string) ([]bound, error) {
	m := operator.FindStringSubmatch(word)
	if m == nil {
		return nil, errVersion
	}
	sign, text := m[1], m[2]
	if text == "*" {
		return nil, nil
	}
	if w := wildcard.FindStringSubmatch(text); w != nil {
		v, written, _, err := parse(w[1])
		v.stage = stageDev
		return []bound{{">=", v, ""}, {"<", v.next(written), ""}}, err
	}
	v, written, staged, err := parse(text)
	if err != nil {
		return nil, err
	}
	first := v
	if !staged { // Composer counts the stages before a release to it
		first.stage = stageDev
	}
	switch sign {
	case ">=":
		return []bound{{">=", first, ""}}, nil
	case "<":
		return []bound{{"<", first, strings.TrimPrefix(text, "v")}}, nil
	case "^":
		at := 0
		for at < written-1 && v.numbers[at] == 0 {
			at++
		}
		return []bound{{">=", first, ""}, {"<", v.next(at + 1), ""}}, nil
	case "~":
		return []bound{{">=", first, ""}, {"<", v.next(max(1, written-1)), ""}}, nil
	case "<>":
		sign = "!="
	case "", "==":
		sign = "="
	}
	return []bound{{sign, v, ""}}, nil
}
