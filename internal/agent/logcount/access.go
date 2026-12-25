package logcount

import (
	"bytes"
	"net/netip"
	"net/url"
	"slices"
	"strings"
	"time"
)

// Access counts the requests in an access log of nginx, in the format "bulwarkcp" of internal/render.
type Access struct {
	Since                      time.Time
	Requests, Status4, Status5 int64
	Attacks, AttacksOK         [attackKinds]int64
	sources                    sources
}

// Kinds of requests that look like an attack. Each request counts once, as the first that fits.
const (
	Traversal = iota
	Injection
	Hidden
	Scanner
	Login
	attackKinds
	harmless = -1
)

func (a *Access) BusiestPercent() int64 { return a.sources.busiestPercent() }

// Line takes 203.0.113.7 - user [2026-12-25T14:00:00+01:00] "GET /x HTTP/1.1" 200 12 "referer" "agent" example.com 0.004
// nginx writes quotes and control characters in all of its values as \xXX, so the first quote begins the request.
func (a *Access) Line(line []byte) {
	head, rest, ok := bytes.Cut(line, []byte(`"`))
	const stamp = len("[2026-12-25T14:00:00+01:00] ")
	if !ok || len(head) < stamp {
		return
	}
	at, err := time.Parse("["+time.RFC3339+"] ", string(head[len(head)-stamp:]))
	if err != nil || at.Before(a.Since) {
		return
	}
	a.Requests++
	source, _, _ := bytes.Cut(head, []byte(" "))
	if address, err := netip.ParseAddr(string(source)); err == nil {
		a.sources.add(address)
	}
	request, rest, _ := bytes.Cut(rest, []byte(`"`))
	status := 0
	if len(rest) > 4 && rest[0] == ' ' && rest[4] == ' ' {
		status = digits(rest[1:4])
	}
	switch status / 100 {
	case 4:
		a.Status4++
	case 5:
		a.Status5++
	}
	var agent []byte
	if parts := bytes.SplitN(rest, []byte(`"`), 5); len(parts) == 5 { // size, referer, a space, agent, host and time
		agent = parts[3]
	}
	kind := attack(request, agent)
	if kind == harmless {
		return
	}
	a.Attacks[kind]++
	if status == 200 {
		a.AttacksOK[kind]++
	}
}

func digits(b []byte) (n int) {
	for _, c := range b {
		if c < '0' || c > '9' {
			return 0
		}
		n = n*10 + int(c-'0')
	}
	return n
}

// maxRequest is what is looked at. Attacks show themselves early, and a decoded copy is made of it.
const maxRequest = 4 << 10

var (
	traversalMarks = []string{"../", `..\`, "/etc/passwd", "/etc/shadow", "/proc/self/", "php://", "file://"}
	injectionMarks = []string{
		"union select", "union all select", "information_schema", "' or '", "' or 1", "\" or \"", " or 1=1", "sleep(", "benchmark(", "waitfor delay",
		"extractvalue(", "updatexml(", "load_file(", "' and '", "' and 1", " and 1=1",
	}
	scannerPaths = []string{
		"/phpmyadmin", "/pma/", "/myadmin", "/cgi-bin/", "/boaform", "/vendor/phpunit", "/manager/html", "/hnap1", "/solr/admin", "/_ignition/",
		"/autodiscover/", "/owa/", "/wp-config", "/phpinfo", "/shell.php", "/eval-stdin",
	}
	scannerAgents = []string{
		"sqlmap", "nikto", "nmap", "masscan", "zgrab", "wpscan", "nuclei", "dirbuster", "gobuster", "ffuf", "acunetix", "nessus", "openvas", "feroxbuster",
		"wfuzz", "whatweb", "joomscan",
	}
	loginPages = []string{"wp-login", "xmlrpc", "login", "signin", "sign-in", "log-in", "sign_in", "administrator"}
)

func attack(request, agent []byte) int {
	method, target, _ := strings.Cut(string(request[:min(len(request), maxRequest)]), " ")
	if at := strings.LastIndex(target, " HTTP/"); at >= 0 {
		target = target[:at]
	}
	target = plain(target)
	path, _, _ := strings.Cut(target, "?")
	switch {
	case containsAny(target, traversalMarks):
		return Traversal
	case containsAny(target, injectionMarks):
		return Injection
	case hiddenFile(path):
		return Hidden
	case containsAny(path, scannerPaths), containsAny(strings.ToLower(string(agent[:min(len(agent), maxRequest)])), scannerAgents):
		return Scanner
	case method == "POST" && loginPage(path):
		return Login
	}
	return harmless
}

// plain undoes what hides an attack: nginx's own notation, percent signs up to two times, plus signs and capitals.
func plain(target string) string {
	target = strings.ReplaceAll(target, `\x`, "%")
	for range 2 {
		target = unescape(target)
	}
	return strings.ToLower(strings.ReplaceAll(target, "+", " "))
}

// unescape keeps what is no valid escape, unlike net/url, which gives up.
func unescape(s string) string {
	if !strings.Contains(s, "%") {
		return s
	}
	if whole, err := url.PathUnescape(s); err == nil {
		return whole
	}
	var out strings.Builder
	for i := 0; i < len(s); i++ {
		if s[i] == '%' && i+2 < len(s) {
			if c, err := url.PathUnescape(s[i : i+3]); err == nil {
				out.WriteString(c)
				i += 2
				continue
			}
		}
		out.WriteByte(s[i])
	}
	return out.String()
}

func containsAny(s string, marks []string) bool {
	return slices.ContainsFunc(marks, func(m string) bool { return strings.Contains(s, m) })
}

// hiddenFile leaves out /.well-known/, which is there to be asked for.
func hiddenFile(path string) bool {
	for {
		_, rest, found := strings.Cut(path, "/.")
		if !found {
			return false
		}
		if rest != "well-known" && !strings.HasPrefix(rest, "well-known/") {
			return true
		}
		path = rest
	}
}

func loginPage(path string) bool {
	path = strings.TrimSuffix(strings.TrimSuffix(path, "/"), ".php")
	return slices.Contains(loginPages, path[strings.LastIndexByte(path, '/')+1:])
}
