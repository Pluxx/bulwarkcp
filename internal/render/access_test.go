package render

import (
	"regexp"
	"strings"
	"testing"

	"bulwarkcp/internal/agent/ops"
	"bulwarkcp/internal/siterules"
)

func TestFolderPattern(t *testing.T) {
	re := regexp.MustCompile("(?i)" + strings.TrimPrefix(folderPattern("/shop/ad.min"), "~*"))
	for path, want := range map[string]bool{
		"/shop/ad.min": true, "/shop/ad.min/": true, "/SHOP/Ad.Min/x.php": true, "/index.php/shop/ad.min": true, "/shop/index.php/ad.min/x": true, "/shop;a/ad.min;b=c/x": true,
		"/shop/ad.min.json": true, "/shop/ad.min /x": true, "/shop/ad.min\u00a0": true, "/shop/ad.min~": true,
		"/shop/ad.min-x": false, "/shop/ad.min_x": false, "/shop/ad.min2": false, "/shop/ad.miner": false, "/shop/adxmin": false, "/x/shop/ad.min": false, "/shop": false, "/": false,
	} {
		if got := re.MatchString(path); got != want {
			t.Errorf("%s: %v", path, got)
		}
	}
}

// The capture has to be there for every folder, and PCRE refuses names of more than 32 characters.
func TestStickyPatterns(t *testing.T) {
	name := strings.Repeat("a", 24)
	patterns := site("php", func(s *SiteInput) {
		s.Name, s.BasicAuth, s.ProtectedPaths = name, []ops.BasicAuth{{User: "me"}}, []string{"/admin", "/shop/x"}
	}).StickyPatterns()
	if len(patterns) != 2 || len("bcpp_"+name) > 32 {
		t.Fatal(patterns)
	}
	for _, pattern := range patterns {
		if !strings.HasPrefix(pattern, "~*^(?=(?<bcpp_"+name+">/))(?:/") {
			t.Error(pattern)
		}
	}
}

func TestSentPattern(t *testing.T) {
	compiled := func(folder string) *regexp.Regexp {
		return regexp.MustCompile("(?i)" + strings.TrimPrefix(sentPattern(folder), "~*"))
	}
	re := compiled("/shop/ad.min")
	if long := "/shop;" + strings.Repeat("%2f", 200); re.MatchString(long+"x") || !re.MatchString(long+"ad.min") {
		t.Error("many slashes as codes")
	}
	for address, want := range map[string]bool{
		"/shop/ad.min": true, "/shop/ad.min?a=1": true, "/SHOP//AD.min/x": true, "/%73hop%2Fa%64%2em%49n": true, "/%53hop/ad.min": true, "/index.php/shop/ad.min": true,
		"/index%2e%70hp//shop/ad.min": true, "/shop;a/ad.min;b": true, "/shop%3Ba/ad.min%3bb": true, "/shop/ad.min.json": true, "/shop/ad.min%20": true, "/shop/ad.min%C2%A0": true, "/shop/ad.min%2f": true,
		"/shop/ad.miner": false, "/shop/ad.min%65r": false, "/shop/ad.min%2dx": false, "/shop/ad.min-x": false, "/shop/adxmin": false, "/x/shop/ad.min": false, "/?/shop/ad.min": false, "/x?a=/shop/ad.min": false, "/": false,
	} {
		if got := re.MatchString(address); got != want {
			t.Errorf("%s: %v", address, got)
		}
	}
	if umlaut := compiled("/b\u00fcro"); !umlaut.MatchString("/b%C3%BCro/x") || umlaut.MatchString("/buro") {
		t.Error("a folder with an umlaut")
	}
}

// nginx refuses a word of 4096 characters or more.
func TestLongestFolders(t *testing.T) {
	for name, folder := range map[string]string{
		"parts":   strings.Repeat("/$$$$$$$", 15),
		"letters": strings.Repeat("/abcdefg", 15),
		"umlauts": strings.Repeat("/\u00fc\u00fcabc", 15),
		"one":     "/" + strings.Repeat("\\", 119),
	} {
		in := site("php", func(s *SiteInput) {
			s.PHPVersion, s.Limits.MemoryMB, s.BasicAuth = "8.4", 512, []ops.BasicAuth{{User: "me"}}
			s.ProtectedPaths = []string{strings.NewReplacer("$", "%24", "\\", "%5c").Replace(folder)}
		})
		if err := siterules.Check(in.Site); err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		for _, pattern := range append(in.SentPatterns(), in.StickyPatterns()...) {
			if quoted, err := nginxLiteral(pattern); err != nil || len(quoted) > 4000 {
				t.Errorf("%s: %d characters, %v", name, len(quoted), err)
			}
		}
	}
}

// Whatever browsers never send, and an app could read as another path than nginx, asks for the password.
func TestOddAddresses(t *testing.T) {
	vhost, err := Vhost(site("proxy", func(s *SiteInput) {
		s.Port, s.BasicAuth, s.ProtectedPaths = 9000, []ops.BasicAuth{{User: "me", Hash: "x"}}, []string{"/admin"}
	}))
	if err != nil {
		t.Fatal(err)
	}
	_, block, _ := strings.Cut(vhost.Content, "_sent {")
	block, _, _ = strings.Cut(block, "\n}")
	var patterns []*regexp.Regexp
	for _, m := range regexp.MustCompile(`"~\*(.*)" 1;`).FindAllStringSubmatch(block, -1) {
		patterns = append(patterns, regexp.MustCompile("(?i)"+strings.ReplaceAll(m[1], `\\`, `\`)))
	}
	for address, want := range map[string]bool{
		"//x/admin": true, "/%2Fx/admin": true, `/\x/admin`: true, "/x/../admin": true, "/x/%2E./admin": true, "/x%2f..%2fadmin": true, "/a/..;/admin": true, "/;x/admin": true,
		`/x\admin`: true, "/%5cadmin": true, "/%2561dmin": true, "/x#/../admin": true, "/..": true, "/..?x": true,
		"/": false, "/a.b/c..d/...": false, "/%61dmin": true, "/adminer": false, "/.well-known/x": false, "/x?a=/../b": false, "/x?//a": false, "/50%25-off": false, "/a;b": false, "/a//b": false,
	} {
		got := false
		for _, re := range patterns {
			got = got || re.MatchString(address)
		}
		if got != want {
			t.Errorf("%s: %v", address, got)
		}
	}
}

func TestErrorPagesOfPHP(t *testing.T) {
	render := func(change func(*SiteInput)) string {
		vhost, err := Vhost(site("php", func(s *SiteInput) {
			s.PHPVersion, s.ErrorPages = "8.4", []ops.ErrorPage{{Code: 404, Path: "/404.html"}, {Code: 500, Path: "/500.html"}}
			change(s)
		}))
		if err != nil {
			t.Fatal(err)
		}
		return vhost.Content
	}
	if got := render(func(*SiteInput) {}); !strings.Contains(got, "fastcgi_intercept_errors on;\n        error_page 500 /.bulwarkcp-error-500;\n        fastcgi_split") {
		t.Errorf("a crash of PHP shows no page, or a 404 of the app is replaced:\n%s", got)
	}
	for name, change := range map[string]func(*SiteInput){
		"errors on display": func(s *SiteInput) { s.PHP.DisplayErrors = true },
		"only 404":          func(s *SiteInput) { s.ErrorPages = s.ErrorPages[:1] },
	} {
		if got := render(change); strings.Contains(got, "intercept_errors") || !strings.Contains(got, "try_files $fastcgi_script_name =404;") {
			t.Errorf("%s: answers of PHP are replaced", name)
		}
	}
}
