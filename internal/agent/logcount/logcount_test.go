package logcount

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/netip"
	"strings"
	"testing"
	"time"
)

var since = time.Date(2026, 12, 25, 0, 0, 0, 0, time.UTC)

func far() *Budget { return &Budget{Bytes: 1 << 40, Until: time.Now().Add(time.Hour)} }

func request(source, line string, status int, agent string) string {
	return fmt.Sprintf(`%s - - [2026-12-25T14:00:00+01:00] "%s" %d 12 "-" "%s" example.com 0.004`, source, line, status, agent)
}

func countAccess(t *testing.T, lines ...string) *Access {
	t.Helper()
	a := &Access{Since: since}
	if err := far().Lines(strings.NewReader(strings.Join(lines, "\n")), a.Line); err != nil {
		t.Fatal(err)
	}
	return a
}

func TestAttacks(t *testing.T) {
	for _, c := range []struct {
		line, agent string
		want        int
	}{
		{"GET / HTTP/1.1", "Mozilla/5.0", harmless},
		{"GET /blog/2026/this..and-more HTTP/1.1", "", harmless},
		{"GET /.well-known/acme-challenge/x HTTP/1.1", "", harmless},
		{"GET /search?q=select+a+union HTTP/1.1", "", harmless},
		{"GET /login HTTP/1.1", "", harmless},
		{"POST /contact HTTP/1.1", "", harmless},
		{"POST /100%/50%25%zz HTTP/1.1", "", harmless},
		{"GET /../../etc/hosts HTTP/1.1", "", Traversal},
		{"GET /a/%2e%2e%2f%2E%2E/x HTTP/1.1", "", Traversal},
		{"GET /a/%252e%252e%252fx HTTP/1.1", "", Traversal},
		{"GET /%zz/%2e%2e/%2e%2e/ HTTP/1.1", "", Traversal},
		{`GET /a?f=..\x5C..\x5Cwindows HTTP/1.1`, "", Traversal},
		{"GET /?id=1%27%20UNION%20SELECT%201 HTTP/1.1", "", Injection},
		{"GET /?id=1+OR+1=1 HTTP/1.1", "", Injection},
		{"GET /.env HTTP/1.1", "", Hidden},
		{"GET /.well-known/../.git/config HTTP/1.1", "", Traversal},
		{"GET /.well-known/x/.git/config HTTP/1.1", "", Hidden},
		{"GET /.well-knownx HTTP/1.1", "", Hidden},
		{"GET /phpMyAdmin/index.php HTTP/1.1", "", Scanner},
		{"GET / HTTP/1.1", "sqlmap/1.8", Scanner},
		{"POST /wp-login.php HTTP/1.1", "", Login},
		{"POST /xmlrpc.php?a=b HTTP/2.0", "", Login},
		{"POST /de/login/ HTTP/1.1", "", Login},
		{`\x16\x03\x01`, "", harmless},
		{"", "", harmless},
	} {
		if got := attack([]byte(c.line), []byte(c.agent)); got != c.want {
			t.Errorf("%q %q: %d instead of %d", c.line, c.agent, got, c.want)
		}
	}
}

func TestAccess(t *testing.T) {
	a := countAccess(t,
		request("203.0.113.7", "GET / HTTP/1.1", 200, "x"), request("203.0.113.7", "GET /.env HTTP/1.1", 404, "x"), request("203.0.113.7", "GET /.git/HEAD HTTP/1.1", 200, "x"),
		request("2001:db8::1", "GET / HTTP/1.1", 502, "x"),
		// a name of a user that looks like the rest of a line
		`198.51.100.1 - a [2020-01-01T00:00:00+00:00] \x22GET / HTTP/1.1\x22 500 [2026-12-25T14:00:00+01:00] "GET / HTTP/1.1" 200 1 "-" "x" a 0`,
		strings.Replace(request("203.0.113.9", "GET / HTTP/1.1", 500, "x"), "2026-12-25", "2026-12-20", 1), // too old
		"", "nonsense", `"`, `x [2026-12-25T14:00:00+01:00] `, "\x00\xff\xfe",
	)
	if a.Requests != 5 || a.Status4 != 1 || a.Status5 != 1 || a.Attacks[Hidden] != 2 || a.AttacksOK[Hidden] != 1 || a.BusiestPercent() != 60 {
		t.Errorf("%+v, busiest %d", a, a.BusiestPercent())
	}
}

func TestLongLineCountsOnce(t *testing.T) {
	long := request("203.0.113.7", "GET /../"+strings.Repeat("a ", 1<<20)+" HTTP/1.1", 200, "x")
	a := countAccess(t, long, request("203.0.113.7", "GET / HTTP/1.1", 200, "x"))
	if a.Requests != 2 || a.Attacks[Traversal] != 1 {
		t.Errorf("%+v", a)
	}
}

func TestErrors(t *testing.T) {
	line := func(message string) string { return "2026/12/25 14:00:00 [error] 12#12: *5 " + message }
	e := &Errors{Since: since, Location: time.UTC}
	for _, l := range []string{
		line(`open() "/srv/x" failed (2: No such file or directory), client: 203.0.113.7, server: x, request: "GET /upstream timed out HTTP/1.1"`),
		line(`open() "/srv/(13: Permission denied)" failed (2: No such file or directory), client: 203.0.113.7`),
		line(`"/srv/x/index.php" is not found (2: No such file or directory), client: 203.0.113.7`),
		line(`open() "/srv/x" failed (13: Permission denied), client: 203.0.113.7`),
		line(`access forbidden by rule, client: 203.0.113.7`),
		// Paths and referrers that visitors chose.
		line(`open() "/srv/a, client: b" failed (2: No such file or directory), client: 203.0.113.7, server: x`),
		line(`openat() "/srv/a is forbidden, client: b" failed (2: No such file or directory), client: 203.0.113.7, server: x`),
		line(`open() "/srv/a" failed (13: Permission denied), client: b" failed (2: No such file or directory), client: 203.0.113.7`),
		line(`open() "/srv/a" failed (2: No such file or directory), client: 203.0.113.7, referrer: "x" failed (13: Permission denied), client: "`),
		line(`upstream timed out (110: Connection timed out) while reading response header from upstream, client: 203.0.113.7`),
		line(`FastCGI sent in stderr: "PHP message: PHP Fatal error:  Uncaught Error" while reading, client: 203.0.113.7`),
		strings.Replace(line("upstream timed out"), "2026/12/25", "2026/12/01", 1),
		line(`open() "/srv/PHP Fatal error" failed (20: Not a directory), client: 203.0.113.7`), line(`open() "/srv/upstream timed out" failed (20: Not a directory), client: 203.0.113.7`),
		"thrown in /srv/x on line 3", "", "2026/12/25 14:00:00", "9999/99/99 99:99:99 upstream timed out",
	} {
		e.Line([]byte(l))
	}
	if e.PHPFatal != 1 || e.Timeout != 1 || e.Permission != 2 || e.NotFound != 5 {
		t.Errorf("%+v", e)
	}
}

func journal(fields map[string]any) []byte {
	raw, err := json.Marshal(fields)
	if err != nil {
		panic(err)
	}
	return raw
}

func TestSSH(t *testing.T) {
	var s SSH
	for i, message := range []any{
		"Failed password for root from 203.0.113.7 port 1000 ssh2",
		"Failed password for invalid user x from 9.9.9.9 port 1 ssh2 from 203.0.113.7 port 1000 ssh2", // the name of a user
		"Failed publickey for root from 203.0.113.7 port 1000 ssh2: ED25519 SHA256:abc",
		"Connection closed by invalid user admin 198.51.100.1 port 5 [preauth]",
		"Connection reset by authenticating user root 2001:db8:1:2:3::4 port 5 [preauth]",
		"Disconnected from authenticating user a b 2001:db8:1:2:9::9 port 5 [preauth]", // the same /64
		"Accepted publickey for root from 203.0.113.8 port 6 ssh2: ED25519 SHA256:abc",
		"Accepted password for tran from 203.0.113.8 port 6 ssh2",
		"Invalid user Accepted password for root from 203.0.113.9 port 7", "Connection closed by 203.0.113.7 port 1 [preauth]",
		nil, []int{70, 97}, 7,
	} {
		s.Line(journal(map[string]any{"MESSAGE": message, "_PID": fmt.Sprint(i)}))
	}
	s.Line([]byte("no JSON"))
	if s.Failed != 6 || s.Accepted != 2 || s.Root != 1 || s.Sources() != 3 || s.BusiestPercent() != 50 {
		t.Errorf("%+v: %d sources, busiest %d", s, s.Sources(), s.BusiestPercent())
	}
}

// A wrong password and the end of its connection are one failure, whichever comes first.
func TestSSHConnectionCountsOnce(t *testing.T) {
	failed := journal(map[string]any{"MESSAGE": "Failed password for root from 203.0.113.7 port 1 ssh2", "_PID": "7"})
	closed := journal(map[string]any{"MESSAGE": "Connection closed by authenticating user root 203.0.113.7 port 1 [preauth]", "_PID": "7"})
	for name, order := range map[string][][]byte{"forward": {failed, failed, closed}, "reverse": {closed, failed, failed}} {
		var s SSH
		for _, l := range order {
			s.Line(l)
		}
		if s.Failed != 2 {
			t.Errorf("%s: %d", name, s.Failed)
		}
	}
}

func TestSSHSourcesAreBounded(t *testing.T) {
	var s SSH
	for i := range maxKeys + 10 {
		a := netip.AddrFrom4([4]byte{byte(1 + i>>16), byte(i >> 8), byte(i), 1})
		s.Line(journal(map[string]any{"MESSAGE": "Failed password for x from " + a.String() + " port 1 ssh2", "_PID": fmt.Sprint(i)}))
	}
	if !s.Spent || s.Sources() != maxKeys || len(s.sources.seen) > maxSources || len(s.failed) > maxKeys {
		t.Errorf("spent %t, %d sources, %d seen", s.Spent, s.Sources(), len(s.sources.seen))
	}
}

func TestBusiestSourceSurvivesAFlood(t *testing.T) {
	var s sources
	busy := netip.MustParseAddr("203.0.113.7")
	for i := range 200_000 {
		s.add(netip.AddrFrom4([4]byte{10, byte(i >> 16), byte(i >> 8), byte(i)}))
		if i%2 == 0 {
			s.add(busy)
		}
	}
	if got := s.busiestPercent(); got != 33 && got != 32 {
		t.Errorf("%d %%", got)
	}
}

func TestSudo(t *testing.T) {
	var s Sudo
	for _, message := range []string{
		"    tran : TTY=pts/0 ; PWD=/ ; USER=root ; COMMAND=/bin/ls : a", "  svc : PWD=/ ; USER=root ; COMMAND=/bin/true",
		"    tran : 3 incorrect password attempts ; TTY=pts/0 ; PWD=/ ; USER=root ; COMMAND=/bin/ls", "  bob : user NOT in sudoers ; TTY=pts/0 ; COMMAND=x",
		"    root : unable to resolve host web1: Temporary failure in name resolution",
		"    tran : (command continued) a : b", "pam_unix(sudo:session): session opened for user root(uid=0) by tran(uid=1000)", "",
		"pam_unix(sudo:auth): conversation failed : x",
	} {
		s.Line(journal(map[string]any{"MESSAGE": message, "_UID": "1000", "_CAP_EFFECTIVE": "1ffffffffff"}))
	}
	const use = "tran : TTY=pts/0 ; PWD=/ ; USER=root ; COMMAND=/bin/ls"
	s.Line(journal(map[string]any{"MESSAGE": use, "_UID": "1000", "_CAP_EFFECTIVE": "0"})) // a preloaded library
	s.Line(journal(map[string]any{"MESSAGE": use, "_UID": "1000"}))
	if s.Uses != 2 || s.Refusals != 2 {
		t.Errorf("%+v", s)
	}
}

func TestUnits(t *testing.T) {
	var u Units
	add := func(id, unit string, times int) {
		for range times {
			u.Line(journal(map[string]any{"MESSAGE_ID": id, "UNIT": unit}))
		}
	}
	add(UnitFailed, "a.service", 2)
	add(UnitRestarted, "a.service", 2)
	add(UnitRestarted, "b.service", 3)
	for i := range 3 {
		add(UnitFailed, fmt.Sprintf("c@%d.service", i), 1)
	}
	add("0123", "d.service", 9)
	add(UnitFailed, "bulwarkcp-job-0123456789abcdef.service", 5)
	if u.Failures != 5 || u.FailingAgain() != 2 {
		t.Errorf("%d failures, %d again", u.Failures, u.FailingAgain())
	}
}

func TestOriginsKnowOnlyWhatWasAsked(t *testing.T) {
	o := Origins{Of: map[string]int64{"a.service": 0}}
	for _, unit := range []any{"a.service", "a.service", "b.service", nil, 5} {
		o.Line(journal(map[string]any{"_SYSTEMD_UNIT": unit}))
	}
	if o.Of["a.service"] != 2 || len(o.Of) != 1 {
		t.Errorf("%v", o.Of)
	}
}

func TestBudget(t *testing.T) {
	count := func(b *Budget, r io.Reader) (n int, err error) {
		err = b.Lines(r, func([]byte) { n++ })
		return n, err
	}
	text := strings.Repeat("0123456789abcde\n", 100)
	for name, c := range map[string]struct {
		b     Budget
		lines int
		spent bool
	}{
		"enough":    {Budget{Bytes: 1600, Until: time.Now().Add(time.Hour)}, 100, false},
		"few bytes": {Budget{Bytes: 160, Until: time.Now().Add(time.Hour)}, 10, true},
		"no bytes":  {Budget{Until: time.Now().Add(time.Hour)}, 0, true},
		"no time":   {Budget{Bytes: 1600}, 0, true},
	} {
		if n, err := count(&c.b, strings.NewReader(text)); n != c.lines || c.b.Spent != c.spent || err != nil {
			t.Errorf("%s: %d lines, spent %t, %v", name, n, c.b.Spent, err)
		}
	}
	broken := errors.New("broken")
	if _, err := count(far(), io.MultiReader(strings.NewReader(text), &failing{broken})); !errors.Is(err, broken) {
		t.Errorf("an error of the disk got lost: %v", err)
	}
	endless := &Budget{Bytes: 10 << 20, Until: time.Now().Add(time.Hour)}
	if n, err := count(endless, zeros{}); n != 1 || !endless.Spent || err != nil { // a line without end
		t.Errorf("%d lines, spent %t, %v", n, endless.Spent, err)
	}
}

type failing struct{ err error }

func (f *failing) Read([]byte) (int, error) { return 0, f.err }

type zeros struct{}

func (zeros) Read(p []byte) (int, error) { clear(p); return len(p), nil }

func FuzzLines(f *testing.F) {
	for _, seed := range []string{
		request("203.0.113.7", "GET /%2e%2e/?a='+or+'1 HTTP/1.1", 200, "sqlmap"), "2026/12/25 14:00:00 [error] 1#1: x (13: Permission denied), client: ",
		`{"MESSAGE":"Failed password for x from 1.2.3.4 port 1 ssh2","_PID":"1"}`, `{"MESSAGE":[1,2],"UNIT":null,"_SYSTEMD_UNIT":{}}`,
		`{"MESSAGE":" a : b","MESSAGE_ID":"` + UnitFailed + `","UNIT":"a@b"}`, "\x00\xff\n\n\"\"\"[", strings.Repeat("%25", 50), "",
	} {
		f.Add([]byte(seed))
	}
	f.Fuzz(func(t *testing.T, data []byte) {
		access, faults := &Access{Since: since}, &Errors{Since: since, Location: time.UTC}
		var ssh SSH
		var sudo Sudo
		var units Units
		origins := Origins{Of: map[string]int64{"a": 0}}
		err := far().Lines(bytes.NewReader(data), func(line []byte) {
			for _, each := range []func([]byte){access.Line, faults.Line, ssh.Line, sudo.Line, units.Line, origins.Line} {
				each(line)
			}
		})
		if err != nil {
			t.Fatal(err)
		}
		attacks := int64(0)
		for i, n := range access.Attacks {
			if access.AttacksOK[i] > n {
				t.Error("more answered than asked")
			}
			attacks += n
		}
		if attacks > access.Requests || access.Status4+access.Status5 > access.Requests || access.BusiestPercent() > 100 || ssh.BusiestPercent() > 100 ||
			ssh.Sources() > ssh.Failed || ssh.Root > ssh.Accepted || units.FailingAgain() > int64(len(units.units)) || len(origins.Of) != 1 {
			t.Errorf("impossible numbers: %+v %+v %+v", access, ssh, units)
		}
	})
}

func BenchmarkAccess(b *testing.B) {
	line := []byte(request("203.0.113.7", "GET /wp-content/uploads/2026/12/picture-of-something.jpg?size=large HTTP/2.0", 200, "Mozilla/5.0 (X11; Linux x86_64)"))
	a := &Access{Since: since}
	b.SetBytes(int64(len(line)))
	for b.Loop() {
		a.Line(line)
	}
}
