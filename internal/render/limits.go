package render

import (
	"net/url"
	"regexp"
	"strings"
)

// visitorsPHP is far more than a browser asks for at once, also when it loads the pictures of a file list through PHP.
const visitorsPHP = 100

// VisitorPHP is how many PHP requests of one visitor may run or wait at the same time.
func (s SiteInput) VisitorPHP() int {
	if n := s.PHPPerVisitor; n > 0 {
		return n
	}
	return max(visitorsPHP, 2*s.PHP.MaxChildren)
}

// LimitsLogins: each visitor may send the sign-in forms only so often.
func (s SiteInput) LimitsLogins() bool { return s.LoginLimit > 0 && len(s.LoginPaths) > 0 }

// LoginPatterns match the method and the path as nginx sees it: decoded. Some frameworks read forms from PUT, too. Frameworks also take "/index.php/login" for "/login", and some don't care about the case.
func (s SiteInput) LoginPatterns() ([]string, error) {
	var out []string
	for _, p := range s.LoginPaths {
		decoded, err := url.PathUnescape(p)
		if err != nil {
			return nil, err
		}
		end := "(?:/|$)"
		if decoded = strings.TrimRight(decoded, "/"); decoded == "" { // only the start page: a prefix would take the whole site
			end = "/?$"
		}
		out = append(out, "~*^(?!GET:|HEAD:|OPTIONS:)[A-Z]+:(?:/[^/]+\\.php)?"+regexp.QuoteMeta(decoded)+end)
	}
	return out, nil
}
