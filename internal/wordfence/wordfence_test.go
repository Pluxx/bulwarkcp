package wordfence

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"runtime"
	"strings"
	"testing"
	"time"
)

func hole(id, kind, slug, affected, more string) string {
	return fmt.Sprintf(`%q:{"id":%q,"title":"Shop <= 2.0 - SQL Injection\u0007","software":[{"type":%q,"slug":%q,"affected_versions":%s,"patched_versions":["3.0","2.1","1.0"]}]%s}`,
		id, id, kind, slug, affected, more)
}

const upTo2 = `{"* - 2.0":{"from_version":"*","from_inclusive":true,"to_version":"2.0","to_inclusive":true}}`

func TestMatch(t *testing.T) {
	feed := "{" + strings.Join([]string{
		hole("a1", Plugin, "shop", upTo2, `,"cvss":{"rating":"Critical"},"cve":"CVE-2026-1","references":["http://x.test/","https://other.test/1","https://www.wordfence.com/threat-intel/a1"]`),
		hole("a2", Theme, "shop", upTo2, `,"references":{"3":"javascript:alert(1)"},"cvss":null`),
		hole("a3", Core, "wordpress", `[{"from_version":"6.0","from_inclusive":false,"to_version":"7.0","to_inclusive":false}]`, ""),
		hole("a4", Plugin, "shop", "[]", ""),
		hole("a5", Plugin, "shop", upTo2, `,"informational":true`),
		hole("a6", Plugin, "elsewhere", upTo2, ""),
		`"bad":{"id":7}`, `"null":null`,
		hole("a7", Plugin, "unknown", upTo2, ""),
	}, ",") + "}"
	sites := map[int64][]Software{
		1: {{Core, "", "6.0"}, {Plugin, "shop", "2.0"}, {Plugin, "unknown", ""}},
		2: {{Core, "", "6.5"}, {Theme, "shop", "1.9"}, {Plugin, "shop", "2.0.1"}},
	}
	found, err := match(strings.NewReader(feed), sites)
	holes := found.Holes
	if err != nil || found.Unclear != 1 || len(holes[1]) != 2 || len(holes[2]) != 2 {
		t.Fatalf("%+v %v", found, err)
	}
	h := holes[1][0]
	if h.Package != "plugin/shop" || h.FixedIn != "2.1" || h.Severity != "critical" || h.CVE != "CVE-2026-1" || h.Link != "https://www.wordfence.com/threat-intel/a1" || strings.Contains(h.Title, "\a") {
		t.Errorf("%+v", h)
	}
	if holes[1][1].Package != "plugin/unknown" || holes[2][0].Package != "theme/shop" || holes[2][0].Link != "" || holes[2][0].Severity != "unknown" || holes[2][1].Package != "wordpress" {
		t.Errorf("%+v", holes)
	}
	for _, broken := range []string{"", "[]", "null", feed[:len(feed)-1], feed[:300], "{" + `"a":{"id":"` + strings.Repeat("x", 2*maxEntry) + `"}}`} {
		if _, err := match(strings.NewReader(broken), sites); err == nil {
			t.Errorf("takes %.40q", broken)
		}
	}
}

func TestNotices(t *testing.T) {
	defiant := `"defiant":{"notice":"Copyright A\nInc.","license":"Use it <b>.","license_url":"https://a.test/terms"}`
	many := `{"message":"This record is protected"`
	for i := range 9 {
		many += fmt.Sprintf(`,"h%d":{"notice":"%d%s","license":"%s","license_url":"javascript:alert(1)"}`, i, i, strings.Repeat("n", 600), strings.Repeat("l", 4000))
	}
	look := func(copyrights ...string) []Notice {
		var entries []string
		for i, c := range copyrights {
			entries = append(entries, hole(fmt.Sprint("a", i), Plugin, "shop", upTo2, `,"copyrights":`+c))
		}
		entries = append(entries, hole("other", Plugin, "elsewhere", upTo2, `,"copyrights":{"x":{"notice":"not ours"}}`))
		found, err := match(strings.NewReader("{"+strings.Join(entries, ",")+"}"), map[int64][]Software{1: {{Plugin, "shop", "1"}}})
		if err != nil || len(found.Holes[1]) != len(copyrights) || found.Unclear != 0 {
			t.Fatalf("%+v %v", found, err)
		}
		return found.Notices
	}
	if got := look("{"+defiant+`,"mitre":{"notice":"M"},"message":"x"}`, "{"+defiant+"}"); len(got) != 2 || got[0] != (Notice{"Copyright A Inc.", "Use it <b>.", "https://a.test/terms"}) || got[1].Notice != "M" {
		t.Errorf("%+v", got)
	}
	if got := look("null", "[]", `"text"`, "7", "{}", `{"a":{"notice":7},"b":{"license_url":"https://a.test/"}}`); len(got) != 0 {
		t.Errorf("%+v", got)
	}
	if got := look(many + "}"); len(got) != maxNotices || len([]rune(got[0].Notice)) != 500 || len([]rune(got[0].License)) != 3000 || got[0].Link != "" {
		t.Errorf("%d %+v", len(got), got)
	}
}

func TestCompare(t *testing.T) { // the values come from PHP
	for _, c := range []struct {
		a, b string
		want int
	}{
		{"1.0", "1.0.0", -1}, {"1.0rc1", "1.0", -1}, {"1.0pl1", "1.0", 1}, {"1.0-beta2", "1.0-beta10", -1}, {"1.10", "1.9", 1}, {"01.0", "1.0", 0}, {"1.0-foo", "1.0dev", -1},
	} {
		if got := Compare(c.a, c.b); got != c.want {
			t.Errorf("%s %s: %d", c.a, c.b, got)
		}
	}
	start := time.Now()
	if long := strings.Repeat("1", 5_000_000); Compare(long+"2", long+"1") != 1 || time.Since(start) > 2*time.Second {
		t.Errorf("a long version takes %s", time.Since(start))
	}
	long := strings.Repeat("9", maxVersion+1)
	s := software{Affected: ranges{{From: "*", To: long}, {From: long, To: "*"}}, Patched: texts{long}}
	if s.affects("1.0") || s.fixedIn("1.0") != "" || !s.affects(long) {
		t.Error("compares versions that are none")
	}
}

func TestLookAnswers(t *testing.T) {
	status, header := 200, map[string]string{"ETag": `"v1"`}
	var asked http.Header
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		asked = r.Header.Clone()
		for k, v := range header {
			w.Header().Set(k, v)
		}
		w.WriteHeader(status)
		_, _ = io.WriteString(w, "{}")
	}))
	defer server.Close()
	look := func(seen Seen) (Seen, error) {
		_, now, err := Client{Address: server.URL}.Look(context.Background(), "secret-key", map[int64][]Software{1: {{Plugin, "private-slug", "1"}}}, seen)
		return now, err
	}
	seen, err := look(Seen{})
	if err != nil || seen.ETag != `"v1"` || asked.Get("Authorization") != "Bearer secret-key" || asked.Get("User-Agent") != "BulwarkCP" || strings.Contains(fmt.Sprint(asked), "private-slug") {
		t.Fatalf("%+v %v %v", seen, err, asked)
	}
	status = 304
	if _, err := look(seen); !errors.Is(err, ErrUnchanged) || asked.Get("If-None-Match") != `"v1"` {
		t.Error(err)
	}
	for status = range map[int]bool{401: true, 403: true} {
		if _, err := look(Seen{}); !errors.Is(err, ErrKey) || strings.Contains(err.Error(), "secret-key") {
			t.Error(err)
		}
	}
	status, header = 429, map[string]string{"Retry-After": "7200"}
	var busy *Busy
	if _, err := look(Seen{}); !errors.As(err, &busy) || time.Until(busy.Until).Round(time.Hour) != 2*time.Hour {
		t.Error(err)
	}
	status = 500
	if _, err := look(Seen{}); err == nil || !strings.Contains(err.Error(), "500") {
		t.Error(err)
	}
	now := time.Date(2026, 12, 27, 12, 0, 0, 0, time.UTC)
	for after, want := range map[string]time.Duration{"": pause, "nonsense": pause, "-5": time.Minute, "999999999": 24 * time.Hour, "Sun, 27 Dec 2026 15:00:00 GMT": 3 * time.Hour} {
		if got := retryAt(after, now).Sub(now); got != want {
			t.Errorf("%q: %s", after, got)
		}
	}
}

// feedOf makes up a long list without keeping it.
type feedOf struct {
	left int
	n    int
	rest string
}

func (f *feedOf) Read(p []byte) (int, error) {
	if f.rest == "" {
		switch {
		case f.left < 0:
			return 0, io.EOF
		case f.left == 0:
			f.rest = `"last":null}`
		default:
			f.rest = hole(fmt.Sprintf("id-%d", f.n), Plugin, fmt.Sprintf("plugin-%d", f.n%20000), upTo2, `,"description":"`+strings.Repeat("text ", 500)+`"`) + ","
			if f.n == 0 {
				f.rest = "{" + f.rest
			}
		}
		f.n++
		f.left = max(f.left-len(f.rest), 0)
		if strings.HasSuffix(f.rest, "null}") {
			f.left = -1
		}
	}
	n := copy(p, f.rest)
	f.rest = f.rest[n:]
	return n, nil
}

// The real list has more than 100 MB, and the smallest servers have 1 GB of memory.
func TestMatchKeepsMemoryLow(t *testing.T) {
	if testing.Short() {
		t.Skip()
	}
	var before, now runtime.MemStats
	runtime.GC()
	runtime.ReadMemStats(&before)
	peak, stop, done := uint64(0), make(chan struct{}), make(chan struct{})
	go func() {
		defer close(done)
		for {
			select {
			case <-stop:
				return
			case <-time.After(5 * time.Millisecond):
				runtime.ReadMemStats(&now)
				peak = max(peak, now.HeapAlloc)
			}
		}
	}()
	start := time.Now()
	found, err := match(&feedOf{left: 100 << 20}, map[int64][]Software{1: {{Plugin, "plugin-7", "1.0"}}})
	close(stop)
	<-done
	if err != nil || len(found.Holes[1]) != 2 {
		t.Fatalf("%d %v", len(found.Holes[1]), err)
	}
	runtime.ReadMemStats(&now)
	t.Logf("100 MB in %s, peak of the heap %.1f MB more, %.1f MB from the system", time.Since(start).Round(time.Millisecond), float64(peak-min(peak, before.HeapAlloc))/(1<<20), float64(now.Sys)/(1<<20))
	if peak > before.HeapAlloc+16<<20 {
		t.Errorf("needs %d MB", peak>>20)
	}
}
