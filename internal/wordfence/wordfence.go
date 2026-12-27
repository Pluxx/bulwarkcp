// Package wordfence finds known security holes in WordPress, its plugins and themes. The list is that of Wordfence Intelligence, which is
// always downloaded whole: nobody there learns what is installed here.
package wordfence

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"maps"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode"

	"bulwarkcp/internal/advisories"
)

const (
	address = "https://www.wordfence.com/api/intelligence/v3/vulnerabilities/production"
	// maxFeed and maxEntry bound the work and the memory. In 2025 the list had 117 MB, and an entry a few KB.
	maxFeed    = 1 << 30
	maxEntry   = 256 << 10
	maxHoles   = 200 // of a site
	maxNotices = 5
	maxVersion = 64 // bytes; nothing longer is a version
	timeout    = 20 * time.Minute
	pause      = 6 * time.Hour // after "too many requests" without a time
)

// Kinds of software, also in the names that the panel shows.
const (
	Core   = "core"
	Plugin = "plugin"
	Theme  = "theme"
)

// Software is installed on a site.
type Software struct{ Kind, Slug, Version string }

// Name is unique, because a plugin and a theme can have the same slug.
func (s Software) Name() string {
	if s.Kind == Core {
		return "wordpress"
	}
	return s.Kind + "/" + s.Slug
}

var (
	ErrKey       = errors.New("Wordfence refuses the key. Create a new one there and enter it under Security") //nolint:staticcheck,revive // a name
	ErrUnchanged = errors.New("the list is the same as last time")
)

// Busy says when Wordfence wants to be asked again.
type Busy struct{ Until time.Time }

func (b *Busy) Error() string {
	return "Wordfence gives the list only so often. The panel asks again after " + b.Until.UTC().Format("2006-01-02 15:04") + " UTC"
}

// Seen identifies a list, if Wordfence says so.
type Seen struct {
	ETag     string `json:"etag"`
	Modified string `json:"modified"`
}

// Client asks wordfence.com. The zero value is ready.
type Client struct {
	Address string // for tests
	HTTP    *http.Client
}

// Notice is what a copyright holder wants to see next to the entries. All of it is plain text of others.
type Notice struct {
	Notice  string `json:"notice"`
	License string `json:"license"`
	Link    string `json:"link"`
}

// Found is all that is kept of the list.
type Found struct {
	Holes   map[int64][]advisories.Hole // by site
	Notices []Notice                    // of the entries in Holes, each once
	Unclear int                         // entries that can't be read
}

type versionRange struct {
	From          string `json:"from_version"`
	FromInclusive bool   `json:"from_inclusive"`
	To            string `json:"to_version"`
	ToInclusive   bool   `json:"to_inclusive"`
}

type software struct {
	Type     string `json:"type"`
	Slug     string `json:"slug"`
	Affected ranges `json:"affected_versions"`
	Patched  texts  `json:"patched_versions"`
}

type entry struct {
	ID            string          `json:"id"`
	Title         string          `json:"title"`
	Software      []software      `json:"software"`
	Informational bool            `json:"informational"`
	References    texts           `json:"references"`
	CVE           string          `json:"cve"`
	Copyrights    json.RawMessage `json:"copyrights"` // only read when the entry matters
	CVSS          *struct {
		Rating string `json:"rating"`
	} `json:"cvss"`
}

// ranges and texts are written by PHP, where an empty object is a list, and a list with gaps an object.
type (
	ranges []versionRange
	texts  []string
)

func (r *ranges) UnmarshalJSON(raw []byte) error { return listOrObject(raw, (*[]versionRange)(r)) }
func (t *texts) UnmarshalJSON(raw []byte) error  { return listOrObject(raw, (*[]string)(t)) }

func listOrObject[T any](raw []byte, out *[]T) error {
	if len(raw) == 0 || raw[0] != '{' {
		return json.Unmarshal(raw, out)
	}
	var byName map[string]T
	if err := json.Unmarshal(raw, &byName); err != nil {
		return err
	}
	for _, one := range byName {
		*out = append(*out, one)
	}
	return nil
}

// Look downloads the list and compares it with the sites, which are the keys of sites. seen may be from the last time only if the sites are
// the same as then.
func (c Client) Look(ctx context.Context, key string, sites map[int64][]Software, seen Seen) (found Found, now Seen, err error) {
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	answer, err := c.ask(ctx, key, seen)
	if err != nil {
		return found, seen, err
	}
	defer answer.Body.Close()
	now = Seen{ETag: header(answer, "ETag"), Modified: header(answer, "Last-Modified")}
	found, err = match(answer.Body, sites)
	return found, now, err
}

func header(answer *http.Response, name string) string {
	if v := answer.Header.Get(name); len(v) <= 200 {
		return v
	}
	return ""
}

func (c Client) ask(ctx context.Context, key string, seen Seen) (*http.Response, error) {
	request, err := http.NewRequestWithContext(ctx, http.MethodGet, cmp.Or(c.Address, address), nil)
	if err != nil {
		return nil, err
	}
	request.Header.Set("Authorization", "Bearer "+key)
	request.Header.Set("Accept", "application/json")
	request.Header.Set("User-Agent", "BulwarkCP")
	if seen.ETag != "" {
		request.Header.Set("If-None-Match", seen.ETag)
	}
	if seen.Modified != "" {
		request.Header.Set("If-Modified-Since", seen.Modified)
	}
	client := c.HTTP
	if client == nil {
		client = &http.Client{CheckRedirect: func(r *http.Request, via []*http.Request) error {
			if r.URL.Scheme != "https" || r.URL.Host != via[0].URL.Host || len(via) > 3 { // the key goes to nobody else
				return errors.New("wordfence.com leads elsewhere")
			}
			return nil
		}}
	}
	answer, err := client.Do(request)
	if err != nil {
		return nil, fmt.Errorf("wordfence.com did not answer: %w", err)
	}
	if answer.StatusCode == http.StatusOK {
		return answer, nil
	}
	_ = answer.Body.Close()
	switch answer.StatusCode {
	case http.StatusNotModified:
		return nil, ErrUnchanged
	case http.StatusUnauthorized, http.StatusForbidden:
		return nil, ErrKey
	case http.StatusTooManyRequests:
		return nil, &Busy{Until: retryAt(answer.Header.Get("Retry-After"), time.Now())}
	}
	return nil, fmt.Errorf("wordfence.com answered with status %d", answer.StatusCode)
}

// retryAt keeps within a day, whatever the answer says.
func retryAt(after string, now time.Time) time.Time {
	at := now.Add(pause)
	if seconds, err := strconv.ParseInt(after, 10, 32); err == nil {
		at = now.Add(time.Duration(seconds) * time.Second)
	} else if date, err := http.ParseTime(after); err == nil {
		at = date
	}
	if at.Before(now.Add(time.Minute)) {
		return now.Add(time.Minute)
	}
	if last := now.Add(24 * time.Hour); at.After(last) {
		return last
	}
	return at
}

// entryReader fails when one entry needs too much memory.
type entryReader struct {
	r           io.Reader
	total, left int64
}

func (e *entryReader) Read(p []byte) (int, error) {
	if e.total <= 0 || e.left <= 0 {
		return 0, errors.New("the list of Wordfence is too large")
	}
	n, err := e.r.Read(p[:min(int64(len(p)), e.left)])
	e.total -= int64(n)
	e.left -= int64(n)
	return n, err
}

type installedOn struct {
	site    int64
	version string
}

// match reads one entry after the other.
func match(r io.Reader, sites map[int64][]Software) (Found, error) {
	installed := map[string][]installedOn{}
	for site, list := range sites {
		for _, s := range list {
			installed[s.Name()] = append(installed[s.Name()], installedOn{site, s.Version})
		}
	}
	reader := &entryReader{r: r, total: maxFeed, left: maxEntry}
	d := json.NewDecoder(reader)
	invalid := errors.New("wordfence.com gave no valid list")
	if start, err := d.Token(); err != nil || start != json.Delim('{') {
		return Found{}, invalid
	}
	found := Found{Holes: map[int64][]advisories.Hole{}}
	for d.More() {
		reader.left = maxEntry
		if _, err := d.Token(); err != nil {
			return Found{}, fmt.Errorf("%w: %w", invalid, err)
		}
		var e entry
		if err := d.Decode(&e); errors.As(err, new(*json.UnmarshalTypeError)) {
			found.Unclear++
			continue
		} else if err != nil {
			return Found{}, fmt.Errorf("%w: %w", invalid, err)
		}
		if !e.Informational && e.addTo(found.Holes, installed) {
			found.addNotices(e.Copyrights)
		}
	}
	if _, err := d.Token(); err != nil { // cut off
		return Found{}, fmt.Errorf("%w: %w", invalid, err)
	}
	for _, holes := range found.Holes {
		slices.SortFunc(holes, func(a, b advisories.Hole) int {
			return cmp.Or(strings.Compare(a.Package, b.Package), strings.Compare(a.ID, b.ID))
		})
	}
	return found, nil
}

func (e entry) addTo(holes map[int64][]advisories.Hole, installed map[string][]installedOn) (added bool) {
	for _, s := range e.Software {
		name := Software{Kind: s.Type, Slug: s.Slug}.Name()
		for _, on := range installed[name] {
			if len(holes[on.site]) == maxHoles || !s.affects(on.version) || slices.ContainsFunc(holes[on.site], func(h advisories.Hole) bool { return h.Package == name && h.ID == e.ID }) {
				continue
			}
			holes[on.site] = append(holes[on.site], advisories.Hole{
				Package: name, Version: clean(on.version, 40), FixedIn: clean(s.fixedIn(on.version), 40), ID: clean(e.ID, 60), Title: clean(e.Title, 200),
				CVE: clean(e.CVE, 30), Link: e.link(), Severity: e.severity(),
			})
			added = true
		}
	}
	return added
}

// addNotices takes them as they come. The list has one object for each holder, next to a sentence as "message".
func (f *Found) addNotices(raw json.RawMessage) {
	var holders map[string]json.RawMessage
	if json.Unmarshal(raw, &holders) != nil {
		return
	}
	for _, name := range slices.Sorted(maps.Keys(holders)) {
		var c struct {
			Notice  string `json:"notice"`
			License string `json:"license"`
			Link    string `json:"license_url"`
		}
		if json.Unmarshal(holders[name], &c) != nil {
			continue
		}
		n := Notice{Notice: clean(c.Notice, 500), License: clean(c.License, 3000)}
		if u := secure(c.Link); u != nil {
			n.Link = u.String()
		}
		if n.Notice+n.License != "" && len(f.Notices) < maxNotices && !slices.Contains(f.Notices, n) {
			f.Notices = append(f.Notices, n)
		}
	}
}

func (s software) affects(version string) bool {
	if version == "" || len(version) > maxVersion { // nobody can tell, so better a hole too many
		return len(s.Affected) > 0
	}
	return slices.ContainsFunc(s.Affected, func(r versionRange) bool {
		if len(r.From) > maxVersion || len(r.To) > maxVersion {
			return false
		}
		from, to := Compare(version, r.From), Compare(version, r.To)
		return (r.From == "*" || from > 0 || r.FromInclusive && from == 0) && (r.To == "*" || to < 0 || r.ToInclusive && to == 0)
	})
}

// fixedIn is the next version without the hole.
func (s software) fixedIn(version string) (next string) {
	if len(version) > maxVersion {
		return ""
	}
	for _, v := range s.Patched {
		if len(v) <= maxVersion && Compare(v, version) > 0 && (next == "" || Compare(v, next) < 0) {
			next = v
		}
	}
	return next
}

func (e entry) severity() string {
	if e.CVSS != nil {
		if s := strings.ToLower(e.CVSS.Rating); slices.Contains([]string{"critical", "high", "medium", "low"}, s) {
			return s
		}
	}
	return "unknown"
}

// link prefers the page of Wordfence about the hole: whoever shows an entry has to link there.
func (e entry) link() (first string) {
	for _, link := range e.References {
		u := secure(link)
		if u == nil {
			continue
		}
		if u.Host == "www.wordfence.com" {
			return u.String()
		}
		first = cmp.Or(first, u.String())
	}
	return first
}

// secure returns nil for anything but a plain https address.
func secure(link string) *url.URL {
	u, err := url.Parse(link)
	if err != nil || u.Scheme != "https" || u.Host == "" || u.User != nil || len(link) > 500 {
		return nil
	}
	return u
}

// clean keeps the text of others short, on one line and free of control characters.
func clean(s string, most int) string {
	s = strings.Map(func(r rune) rune {
		switch {
		case unicode.IsPrint(r):
			return r
		case unicode.IsSpace(r):
			return ' '
		}
		return -1
	}, strings.ToValidUTF8(s, ""))
	if runes := []rune(s); len(runes) > most {
		return string(runes[:most-1]) + "…"
	}
	return s
}
