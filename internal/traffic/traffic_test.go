package traffic

import (
	"fmt"
	"hash/maphash"
	"strings"
	"testing"
	"time"
)

func line(second int, address, request string, status int) string {
	return fmt.Sprintf(`%s - - [2026-12-24T10:00:%02d+01:00] "%s" %d 100 "-" "Browser" example.com 0.250`, address, second, request, status)
}

func TestParse(t *testing.T) {
	e, ok := Parse([]byte(`203.0.113.9 - eve] [2030-01-01T00:00:00+00:00 [2026-12-24T10:00:00+01:00] "GET /a/b?token=x HTTP/2.0" 404 512 "https://x/" "Moz \x22 illa" example.com 0.012`))
	if !ok || e.Path != "/a/b" || e.Status != 404 || e.Bytes != 512 || e.Millis != 12 || e.At.UTC().Format(time.RFC3339) != "2026-12-24T09:00:00Z" {
		t.Fatalf("%+v %v", e, ok)
	}
	if e, ok := Parse([]byte(line(1, "::1", `\x16\x03\x01`, 400))); !ok || e.Path != "" {
		t.Fatalf("nonsense request: %+v %v", e, ok)
	}
	for _, bad := range []string{"", "x", `1.1.1.1 - - [yesterday] "GET / HTTP/1.1" 200 1 "-" "-" h 0`, line(1, "1.1.1.1", "GET / HTTP/1.1", 999), `a "b" "c" "d"`} {
		if _, ok := Parse([]byte(bad)); ok {
			t.Errorf("accepted %q", bad)
		}
	}
}

func TestCleanPath(t *testing.T) {
	for in, want := range map[string]string{
		"/blog/my-long-article-about-2026": "/blog/my-long-article-about-2026", "/reset/a8f5f167f44f4964e6c998dee827110c": "/reset/*",
		"/u/me@example.com": "/u/*", "/o/123e4567-e89b-12d3-a456-426614174000/x": "/o/*/x", "/": "/",
	} {
		if got := cleanPath(in); got != want {
			t.Errorf("%s: %s", in, got)
		}
	}
	if got := cleanPath("/" + strings.Repeat("ü", 300)); len(got) > maxPath+len("…") {
		t.Errorf("%d bytes", len(got))
	}
}

func total(b Batch) (n int64) {
	for _, h := range b.Hours {
		n += h.Requests
	}
	return n
}

func TestCounter(t *testing.T) {
	now := time.Date(2026, 12, 24, 9, 30, 0, 0, time.UTC)
	log := []string{line(1, "1.1.1.1", "GET / HTTP/1.1", 200), "damaged", line(1, "1.1.1.2", "GET /x HTTP/1.1", 500), line(2, "1.1.1.1", "GET /a.css HTTP/1.1", 200)}
	var c Counter
	b := c.Add([]byte(strings.Join(log, "\n")+"\n"), now)
	if total(b) != 3 || len(b.Hours) != 1 || len(b.paths) != 2 {
		t.Fatalf("%+v", b)
	}
	for _, h := range b.Hours {
		if h.Visitors != 2 || h.Status[5] != 1 || h.Bytes != 300 || h.Millis != 750 {
			t.Fatalf("%+v", h)
		}
	}
	b = c.Add([]byte(line(3, "1.1.1.3", "GET / HTTP/1.1", 200)), now) // the last line of a file may have no end
	if total(b) != 1 || b.Hours[now.Truncate(time.Hour).Unix()].Visitors != 3 {
		t.Fatalf("visitors of an hour add up over batches: %+v", b)
	}
	if b = c.Add(nil, now); total(b) != 0 {
		t.Fatal("empty log")
	}
}

func TestLimits(t *testing.T) {
	var c Counter
	var log []string
	for i := range 3000 {
		log = append(log, line(1, "1.1.1.1", fmt.Sprintf("GET /%d HTTP/1.1", i), 200))
	}
	b := c.Add([]byte(strings.Join(log, "\n")), time.Date(2026, 12, 24, 9, 30, 0, 0, time.UTC))
	if len(b.paths) != maxPaths || total(b) != 3000 {
		t.Fatalf("%d paths, %d requests", len(b.paths), total(b))
	}
}

func TestSketch(t *testing.T) {
	for _, n := range []int{1, 100, 5000, 200000} {
		var s sketch
		for range 2 {
			for i := range n {
				s.add(maphash.String(seed, fmt.Sprint(i)))
			}
		}
		if got := float64(s.estimate()); got < float64(n)*0.85 || got > float64(n)*1.15 {
			t.Errorf("%d different values, estimated %v", n, got)
		}
	}
}

func TestDomains(t *testing.T) {
	c := Counter{Domains: []string{"example.com", "*.example.com", "*.shop.example.com"}}
	for host, want := range map[string]string{
		"example.com": "example.com", "a.example.com": "*.example.com", "a.shop.example.com": "*.shop.example.com", "badexample.com": "", "1.2.3.4": "",
	} {
		if got := c.domain([]byte(host)); got != want {
			t.Errorf("%s: %q", host, got)
		}
	}
	now := time.Date(2026, 12, 24, 9, 30, 0, 0, time.UTC)
	log := []byte(line(1, "1.1.1.1", "GET / HTTP/1.1", 200) + "\n")
	if b := c.Add(log, now); len(b.Slots) != 2 || b.Slots[Slot{Fine, time.Date(2026, 12, 24, 9, 0, 0, 0, time.UTC).Unix(), "example.com"}] == nil {
		t.Errorf("slots: %v", b.Slots)
	}
	if b := c.Add(log, now.Add(3*24*time.Hour)); len(b.Slots) != 1 {
		t.Errorf("old requests are only counted by hour: %v", b.Slots)
	}
}

func BenchmarkAdd(b *testing.B) {
	var log strings.Builder
	for i := range 1000 {
		log.WriteString(line(i%60, fmt.Sprintf("1.1.%d.%d", i/250, i%250), fmt.Sprintf("GET /page/%d HTTP/1.1", i%50), 200) + "\n")
	}
	c := Counter{Domains: []string{"www.example.com", "example.com"}}
	now := time.Date(2026, 12, 24, 9, 30, 0, 0, time.UTC)
	for b.Loop() {
		c.Add([]byte(log.String()), now)
	}
}
