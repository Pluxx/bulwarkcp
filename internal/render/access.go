package render

import (
	"fmt"
	"regexp"
	"slices"
	"strings"

	"bulwarkcp/internal/agent/ops"
	"bulwarkcp/internal/siterules"
)

// FolderPatterns match the paths that ask for the password. It is empty when the whole site asks, or nothing.
func (s SiteInput) FolderPatterns() []string {
	var out []string
	for _, folder := range siterules.Folders(s.Site) {
		out = append(out, folderPattern(folder))
	}
	return out
}

// StickyPatterns are the same and also set $bcpp_<site>. nginx never empties what a pattern has captured, so the request asks for the
// password from then on, also after an error page has led it elsewhere. A name may have 32 characters, a site has up to 24.
func (s SiteInput) StickyPatterns() []string {
	out := s.FolderPatterns()
	for i, pattern := range out {
		out[i] = "~*^(?=(?<bcpp_" + s.Name + ">/))" + strings.TrimPrefix(pattern, "~*^")
	}
	return out
}

// folderPattern matches in any case, because some apps don't care about it. In front of every part there may be a script, which frameworks
// cut off, and after it the ";…" that Java programs cut off. The last part may have an ending: for some apps /admin.json and "/admin " are
// /admin as well.
func folderPattern(folder string) string {
	var out strings.Builder
	out.WriteString("~*^")
	for part := range strings.SplitSeq(strings.TrimPrefix(folder, "/"), "/") {
		out.WriteString(`(?:/[^/]+\.php)?/` + regexp.QuoteMeta(part) + `(?:;[^/]*)?`)
	}
	return out.String() + `(?:[^/A-Za-z0-9_-][^/]*)?(?:/|$)`
}

// SentPatterns match the same folders in the address as the visitor sent it, which is what apps get. Unlike $uri it is there from the start:
// for a broken request nginx goes to the error page of a snippet before it has looked at the path.
func (s SiteInput) SentPatterns() []string {
	var out []string
	for _, folder := range siterules.Folders(s.Site) {
		out = append(out, sentPattern(folder))
	}
	return out
}

// sentPattern is folderPattern for an address in which every character may be a code. The end is anything but a letter, digit, "_" or "-".
func sentPattern(folder string) string {
	// A character never takes the code of a slash. If both could, a long run of %2f would take nginx so long that it gives up and asks nobody.
	const slash, character = `(?:/|%2f)+`, `(?:[^/?%]|%[^2/?]|%2[^f/?])`
	var out strings.Builder
	out.WriteString("~*^")
	for i, part := range strings.Split(strings.TrimPrefix(folder, "/"), "/") {
		if i > 0 {
			out.WriteString(`(?:(?:;|%3b)` + character + `*)?`)
		}
		out.WriteString(`(?:` + slash + character + `+` + anyCode(".php") + `)?` + slash + anyCode(part))
	}
	return out.String() + `(?:$|[^A-Za-z0-9_%-]|%(?:[0189a-f]|2[^d]|3[a-f]|[46]0|5[b-e]|7[b-f]))`
}

// anyCode matches the text with and without codes, in any case.
func anyCode(text string) string {
	var out strings.Builder
	for _, c := range []byte(text) {
		plain, code := regexp.QuoteMeta(string(rune(c))), fmt.Sprintf("%02x", c)
		if c >= 0x80 {
			plain = `\x` + code
		}
		if lower := c | 0x20; lower >= 'a' && lower <= 'z' {
			code = fmt.Sprintf("[%x%x]%x", lower>>4-2, lower>>4, lower&15)
		}
		out.WriteString("(?:" + plain + "|%" + code + ")")
	}
	return out.String()
}

// TakesErrors: a page for an error of the server replaces what PHP answers with this code, which is an empty page after a crash. With
// errors on display people want to read them.
func (s SiteInput) TakesErrors() bool {
	serverError := func(p ops.ErrorPage) bool { return p.Code >= 500 }
	return s.Kind == "php" && !s.PHP.DisplayErrors && slices.ContainsFunc(s.ErrorPages, serverError)
}

// MissingPHP is where nginx goes without the script. The place of PHP can't have a page for 404 then: it would also replace those of the app.
func (s SiteInput) MissingPHP() string {
	if s.TakesErrors() && slices.ContainsFunc(s.ErrorPages, func(p ops.ErrorPage) bool { return p.Code == 404 }) {
		return "/.bulwarkcp-missing"
	}
	return "=404"
}
