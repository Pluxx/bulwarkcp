// Package advisories finds known security holes in Composer packages. The list is that of packagist.org, which "composer audit" uses, too.
package advisories

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"time"
	"unicode"
)

const (
	address    = "https://packagist.org/api/security-advisories/"
	perRequest = 200
	maxAnswer  = 16 << 20
	maxProject = 1000 // packages
	maxEntries = 5000 // in its list
	maxHoles   = 200  // of a project
)

// Package is an installed one.
type Package struct{ Name, Version string }

// Hole is known to be in an installed package. The names in JSON are stored in the database.
type Hole struct {
	Package  string `json:"package"`
	Version  string `json:"version"`
	FixedIn  string `json:"fixed_in"`
	ID       string `json:"id"`
	Title    string `json:"title"`
	CVE      string `json:"cve"`
	Link     string `json:"link"`
	Severity string `json:"severity"`
}

// Advisory as packagist.org gives it.
type Advisory struct {
	ID       string `json:"advisoryId"`
	Package  string `json:"packageName"`
	Title    string `json:"title"`
	CVE      string `json:"cve"`
	Link     string `json:"link"`
	Affected string `json:"affectedVersions"`
	Severity string `json:"severity"`
}

var packageName = regexp.MustCompile(`\A[a-z0-9][a-z0-9_.-]{0,99}/[a-z0-9][a-z0-9_.-]{0,99}\z`)

type project struct {
	Name         string `json:"name"`
	Version      string `json:"version"`
	Notification string `json:"notification-url"`
}

// Packages reads vendor/composer/installed.json or composer.lock. It leaves out what doesn't come from packagist.org, because the names of
// private packages are nobody's business there, and branches, which have no version to compare.
func Packages(raw []byte) ([]Package, error) {
	list, err := projects(raw)
	if err != nil {
		return nil, errors.New("the list of packages is not valid")
	}
	var out []Package
	seen := map[string]bool{}
	for _, p := range list {
		from, err := url.Parse(p.Notification)
		if err != nil || from.Hostname() != "packagist.org" && !strings.HasSuffix(from.Hostname(), ".packagist.org") {
			continue
		}
		name := strings.ToLower(p.Name)
		if _, _, _, err := parse(p.Version); err != nil || !packageName.MatchString(name) || seen[name] {
			continue
		}
		if seen[name] = true; len(seen) > maxProject {
			break
		}
		out = append(out, Package{Name: name, Version: p.Version})
	}
	return out, nil
}

// projects reads one entry after the other: the file is the site's, and millions of empty ones would fill the memory.
func projects(raw []byte) (out []project, err error) {
	d := json.NewDecoder(bytes.NewReader(raw))
	start, err := d.Token()
	if err != nil {
		return nil, err
	}
	if start == json.Delim('{') { // of Composer 2, or composer.lock
		if found, err := enter(d, "packages"); !found || err != nil {
			return nil, err
		}
		if start, err = d.Token(); err != nil {
			return nil, err
		}
	}
	if start != json.Delim('[') {
		return nil, errors.New("no list")
	}
	for d.More() && len(out) < maxEntries {
		var p project
		if err := d.Decode(&p); err != nil {
			return nil, err
		}
		out = append(out, p)
	}
	return out, nil
}

// enter goes to the value of a key in the object that was just opened.
func enter(d *json.Decoder, key string) (bool, error) {
	for d.More() {
		name, err := d.Token()
		if err != nil {
			return false, err
		}
		if name == key {
			return true, nil
		}
		var skipped json.RawMessage
		if err := d.Decode(&skipped); err != nil {
			return false, err
		}
	}
	_, err := d.Token()
	return false, err
}

// Client asks packagist.org. The zero value is ready.
type Client struct {
	Address string // for tests
	HTTP    *http.Client
}

// Ask returns the advisories about packages by their name.
func (c Client) Ask(ctx context.Context, names []string) (map[string][]Advisory, error) {
	out := map[string][]Advisory{}
	for len(names) > 0 {
		n := min(len(names), perRequest)
		if err := c.ask(ctx, names[:n], out); err != nil {
			return nil, err
		}
		names = names[n:]
	}
	return out, nil
}

func (c Client) ask(ctx context.Context, names []string, out map[string][]Advisory) error {
	target, client := c.Address, c.HTTP
	if target == "" {
		target = address
	}
	if client == nil {
		client = &http.Client{Timeout: time.Minute}
	}
	request, err := http.NewRequestWithContext(ctx, http.MethodPost, target, strings.NewReader(url.Values{"packages[]": names}.Encode()))
	if err != nil {
		return err
	}
	request.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	request.Header.Set("User-Agent", "BulwarkCP")
	answer, err := client.Do(request)
	if err != nil {
		return fmt.Errorf("packagist.org did not answer: %w", err)
	}
	defer answer.Body.Close()
	if answer.StatusCode != http.StatusOK {
		return fmt.Errorf("packagist.org answered with status %d", answer.StatusCode)
	}
	raw, err := io.ReadAll(io.LimitReader(answer.Body, maxAnswer+1))
	if err != nil {
		return fmt.Errorf("read the answer of packagist.org: %w", err)
	}
	if len(raw) > maxAnswer {
		return errors.New("the answer of packagist.org is too large")
	}
	return read(raw, out)
}

func read(raw []byte, out map[string][]Advisory) error {
	var reply struct {
		Advisories json.RawMessage `json:"advisories"`
	}
	if err := json.Unmarshal(raw, &reply); err != nil || len(reply.Advisories) == 0 {
		return errors.New("packagist.org gave no valid answer")
	}
	if bytes.HasPrefix(reply.Advisories, []byte("[")) { // PHP writes an empty object like this
		return nil
	}
	var byName map[string][]Advisory
	if err := json.Unmarshal(reply.Advisories, &byName); err != nil {
		return errors.New("packagist.org gave no valid answer")
	}
	for name, list := range byName {
		out[name] = append(out[name], list...)
	}
	return nil
}

// Match returns the holes of the installed packages, at most maxHoles, and how many advisories couldn't be compared.
func Match(installed []Package, known map[string][]Advisory) (holes []Hole, unclear int) {
	for _, p := range installed {
		v, _, _, err := parse(p.Version)
		if err != nil {
			continue
		}
		for _, a := range known[p.Name] {
			hit, fixedIn, err := affected(v, a.Affected)
			if err != nil {
				unclear++
				continue
			}
			if hit {
				if len(holes) == maxHoles {
					return holes, unclear
				}
				holes = append(holes, Hole{
					Package: p.Name, Version: clean(p.Version, 40), FixedIn: clean(fixedIn, 40), ID: clean(a.ID, 60), Title: clean(a.Title, 200), CVE: clean(a.CVE, 30),
					Link: secure(a.Link), Severity: severity(a.Severity),
				})
			}
		}
	}
	return holes, unclear
}

func severity(s string) string {
	switch s = strings.ToLower(s); s {
	case "critical", "high", "medium", "low":
		return s
	}
	return "unknown"
}

// clean keeps the text of others short and free of control characters.
func clean(s string, most int) string {
	s = strings.Map(func(r rune) rune {
		if !unicode.IsPrint(r) {
			return -1
		}
		return r
	}, strings.ToValidUTF8(s, ""))
	if runes := []rune(s); len(runes) > most {
		return string(runes[:most-1]) + "…"
	}
	return s
}

func secure(link string) string {
	u, err := url.Parse(link)
	if err != nil || u.Scheme != "https" || u.Host == "" || u.User != nil || len(link) > 500 {
		return ""
	}
	return u.String()
}
