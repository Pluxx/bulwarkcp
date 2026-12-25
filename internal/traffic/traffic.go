// Package traffic counts requests from nginx's access log. Addresses are only used to estimate the number of visitors in
// memory and are never stored.
package traffic

import (
	"bytes"
	"hash/maphash"
	"iter"
	"maps"
	"math"
	"math/bits"
	"regexp"
	"strconv"
	"strings"
	"time"
)

// Entry is one line of the log format "bulwarkcp", see internal/render/templates/shared.tmpl.
type Entry struct {
	At      time.Time
	Path    string // without the query, "" when the request made no sense
	Status  int
	Bytes   int64
	Millis  int64
	Host    []byte
	Visitor []byte // address and browser
}

// Parse reads `addr - user [time] "GET /path HTTP/1.1" status bytes "referer" "agent" host seconds`. nginx writes quotes
// inside values as \x22, so the first quote is always the one before the request, whatever the user name contains.
func Parse(line []byte) (e Entry, ok bool) {
	parts := bytes.Split(line, []byte(`"`))
	if len(parts) != 7 {
		return e, false
	}
	head := parts[0]
	open, end := bytes.LastIndexByte(head, '['), bytes.LastIndexByte(head, ']')
	if open < 0 || end < open {
		return e, false
	}
	at, err := time.Parse(time.RFC3339, string(head[open+1:end]))
	if err != nil {
		return e, false
	}
	answer, tail := bytes.Fields(parts[2]), bytes.Fields(parts[6])
	if len(answer) != 2 || len(tail) != 2 {
		return e, false
	}
	status, err := strconv.Atoi(string(answer[0]))
	if err != nil || status < 100 || status > 599 {
		return e, false
	}
	size, err := strconv.ParseInt(string(answer[1]), 10, 64)
	if err != nil {
		return e, false
	}
	took, err := strconv.ParseFloat(string(tail[1]), 64)
	if err != nil || took < 0 || took > 1e6 {
		return e, false
	}
	if request := bytes.Fields(parts[1]); len(request) == 3 && request[1][0] == '/' {
		path, _, _ := bytes.Cut(request[1], []byte("?"))
		e.Path = cleanPath(string(path))
	}
	address, _, _ := bytes.Cut(head, []byte(" "))
	e.At, e.Status, e.Bytes, e.Millis, e.Host = at, status, size, int64(took*1000), tail[0]
	e.Visitor = append(append([]byte{}, address...), parts[5]...)
	return e, true
}

const maxPath = 200

var (
	longCode = regexp.MustCompile(`\A[A-Za-z0-9_=]{20,}\z`)
	uuid     = regexp.MustCompile(`\A[0-9a-fA-F]{8}(?:-[0-9a-fA-F]{4}){3}-[0-9a-fA-F]{12}\z`)
)

// cleanPath hides parts that look like an e-mail address or a personal code, for example of a password reset link.
func cleanPath(path string) string {
	parts := strings.Split(path, "/")
	for i, p := range parts {
		if strings.Contains(p, "@") || strings.Contains(p, "%40") || uuid.MatchString(p) || (longCode.MatchString(p) && strings.ContainsAny(p, "0123456789")) {
			parts[i] = "*"
		}
	}
	path = strings.ToValidUTF8(strings.Join(parts, "/"), "?")
	if len(path) > maxPath {
		path = strings.ToValidUTF8(path[:maxPath], "") + "…"
	}
	return path
}

var asset = regexp.MustCompile(`(?i)\.(?:css|js|mjs|map|png|jpe?g|gif|svg|webp|avif|ico|woff2?|ttf|eot|mp4|webm)\z`)

// Hour sums up the requests of one hour.
type Hour struct {
	Requests, Visitors, Bytes, Millis int64
	Status                            [6]int64 // by the first digit
}

type Path struct {
	Day    int64
	Path   string
	Count  int64
	Errors int64
}

// Steps of the requests by domain, in seconds. Fine ones are kept for FineFor.
const (
	Fine    = 300
	Coarse  = 3600
	FineFor = 48 * time.Hour
)

// Slot is a step in which a domain had requests.
type Slot struct {
	Step, At int64
	Domain   string // "" for a name the site doesn't list
}

func (h *Hour) add(e *Entry) {
	h.Requests++
	h.Bytes += e.Bytes
	h.Millis += e.Millis
	h.Status[e.Status/100]++
}

// Batch is what new lines of one site add.
type Batch struct {
	Hours map[int64]*Hour
	Slots map[Slot]*Hour
	paths map[pathKey]*Path
}

type pathKey struct {
	day  int64
	path string
}

const (
	maxPaths = 1000 // different paths per batch; the rest still counts as requests
	maxHours = 72
)

func (b Batch) Paths() iter.Seq[*Path] { return maps.Values(b.paths) }

// Cursor is the position in the log: the file, by its inode, and what was read of it.
type Cursor struct {
	Inode  int64 `json:"inode"`
	Offset int64 `json:"offset"`
}

// Counter follows the log of one site.
type Counter struct {
	Cursor
	Domains  []string // of the site; can start with "*."
	hour     int64
	visitors sketch
}

var seed = maphash.MakeSeed() // new for each start, so visitors can't be recognized later

// Add counts whole lines of the log. The caller moves the cursor.
func (c *Counter) Add(log []byte, now time.Time) Batch {
	b := Batch{Hours: map[int64]*Hour{}, Slots: map[Slot]*Hour{}, paths: map[pathKey]*Path{}}
	for line := range bytes.Lines(log) {
		e, ok := Parse(bytes.TrimSuffix(line, []byte("\n")))
		if !ok || e.At.After(now.Add(time.Hour)) {
			continue
		}
		at := e.At.Unix()
		hour := at / 3600 * 3600
		h := b.Hours[hour]
		if h == nil {
			if len(b.Hours) >= maxHours {
				continue
			}
			h = &Hour{}
			b.Hours[hour] = h
		}
		h.add(&e)
		domain := c.domain(e.Host)
		b.slot(Slot{Coarse, hour, domain}).add(&e)
		if now.Sub(e.At) < FineFor {
			b.slot(Slot{Fine, at / Fine * Fine, domain}).add(&e)
		}
		if hour > c.hour {
			c.hour, c.visitors = hour, sketch{}
		}
		if hour == c.hour {
			c.visitors.add(maphash.Bytes(seed, e.Visitor))
			h.Visitors = c.visitors.estimate()
		}
		b.addPath(e, at/86400*86400)
	}
	return b
}

func (b *Batch) slot(key Slot) *Hour {
	h := b.Slots[key]
	if h == nil {
		h = &Hour{}
		b.Slots[key] = h
	}
	return h
}

// domain keeps the number of names small: with a wildcard, visitors can make up as many as they like.
func (c *Counter) domain(host []byte) string {
	wildcard := ""
	for _, d := range c.Domains {
		if string(host) == d {
			return d
		}
		if strings.HasPrefix(d, "*.") && len(d) > len(wildcard) && bytes.HasSuffix(host, []byte(d[1:])) {
			wildcard = d
		}
	}
	return wildcard
}

func (b *Batch) addPath(e Entry, day int64) {
	if e.Path == "" || (e.Status < 400 && asset.MatchString(e.Path)) {
		return
	}
	key := pathKey{day, e.Path}
	p := b.paths[key]
	if p == nil {
		if len(b.paths) >= maxPaths {
			return
		}
		p = &Path{Day: day, Path: e.Path}
		b.paths[key] = p
	}
	p.Count++
	if e.Status >= 400 {
		p.Errors++
	}
}

// sketch estimates how many different values it saw (HyperLogLog). It needs 1 KB whatever the number, is off by about
// 3 %, and the values can't be read back from it.
type sketch [1024]uint8

func (s *sketch) add(hash uint64) {
	i := hash >> 54
	s[i] = max(s[i], uint8(bits.LeadingZeros64(hash<<10|1<<9)+1))
}

func (s *sketch) estimate() int64 {
	sum, empty := 0.0, 0
	for _, v := range s {
		sum += 1 / float64(uint64(1)<<v)
		if v == 0 {
			empty++
		}
	}
	const m = float64(len(s))
	n := 0.7213 / (1 + 1.079/m) * m * m / sum
	if n <= 2.5*m && empty > 0 {
		n = m * math.Log(m/float64(empty))
	}
	return int64(math.Round(n))
}
