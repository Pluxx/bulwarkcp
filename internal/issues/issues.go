// Package issues reads the issues of one repository at GitHub, GitLab or a server of one's own, or the cards of a Trello board. It never
// writes there, see ADR 050.
package issues

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"regexp"
	"slices"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"bulwarkcp/internal/agent/validate"
	"bulwarkcp/internal/coding"
	"bulwarkcp/internal/netguard"
)

const (
	GitHub = "github"
	GitLab = "gitlab"

	Newest = 50 // that a list shows

	perPage    = 100
	maxPages   = 3 // GitHub puts pull requests among the issues
	pageTime   = 20 * time.Second
	maxPage    = 16 << 20
	maxIssue   = 4 << 20
	maxTitle   = 200    // characters
	maxText    = 19_000 // bytes; title and link of the task also have to fit into validate.LongText
	keptByLine = 1000   // bytes that are given up at most to end at a whole line
)

// Source is a repository or a Trello board. Host and Project went through Check, so they are safe in an address.
type Source struct{ Kind, Host, Project, Key string }

// Issue holds text from strangers, without what nobody sees.
type Issue struct {
	Number        int64
	Title, Author string
	Text          string // only from One
	Link          string
	CreatedAt     int64
	Hidden        bool // it has parts that its own page doesn't show
	Cut           bool
}

var (
	projectPart = regexp.MustCompile(`^[A-Za-z0-9_.][A-Za-z0-9_.-]{0,99}$`)

	ErrKey      = errors.New("the key was refused. It may have expired; connect the repository again with a new one")
	ErrNotFound = errors.New("there is no such repository or issue, or the key may not read its issues")
	ErrMoved    = errors.New("the address leads elsewhere, so the repository may have a new name. Connect it again")
	ErrLimit    = errors.New("the server answers no more requests for now. Try again later, or connect with a key, which allows more")
	ErrAnswer   = errors.New("the answer isn't what this kind of server gives. Check the address and the kind")
	ErrNoIssue  = errors.New("this is no open issue that can be read here")
)

// Check allows only what can stand in the address of a repository.
func (s Source) Check() error {
	if s.Kind == Trello {
		return s.checkBoard()
	}
	if strings.HasPrefix(s.Host, "*") || validate.Domain(s.Host) != nil {
		return errors.New("enter only the name of the server, such as gitlab.example.com")
	}
	parts := strings.Split(s.Project, "/")
	if len(parts) < 2 || len(parts) > 10 || s.Kind == GitHub && len(parts) != 2 ||
		slices.ContainsFunc(parts, func(p string) bool { return !projectPart.MatchString(p) || strings.Trim(p, ".") == "" }) {
		return errors.New("enter the repository as in its address, such as shop/website")
	}
	return nil
}

func (s Source) page() string { return "https://" + s.Host + "/" + s.Project }

func (s Source) link(number int64) string {
	if s.Kind == GitLab {
		return fmt.Sprintf("%s/-/issues/%d", s.page(), number)
	}
	return fmt.Sprintf("%s/issues/%d", s.page(), number)
}

// Has reports whether a link of an issue belongs to this repository.
func (s Source) Has(link string) bool {
	if s.Kind == Trello {
		return strings.HasPrefix(link, trelloCardPage)
	}
	return strings.HasPrefix(link, s.page()+"/issues/") || strings.HasPrefix(link, s.page()+"/-/issues/")
}

// Proposal is the page where a person opens a pull request; "": there is none at Trello. The branch comes from the workspace, which
// could try to add parameters.
func (s Source) Proposal(branch string) string {
	if s.Kind == Trello {
		return ""
	}
	if s.Kind == GitLab {
		return s.page() + "/-/merge_requests/new?" + url.Values{"merge_request[source_branch]": {branch}}.Encode()
	}
	return s.page() + "/compare/" + strings.ReplaceAll(url.PathEscape(branch), "%2F", "/") + "?expand=1"
}

func (s Source) api() string {
	switch {
	case s.Kind == GitLab:
		return "https://" + s.Host + "/api/v4/projects/" + url.PathEscape(s.Project) + "/issues"
	case s.Host == "github.com":
		return "https://api.github.com/repos/" + s.Project + "/issues"
	}
	return "https://" + s.Host + "/api/v3/repos/" + s.Project + "/issues"
}

// Client asks one server at a time. HTTP is replaced in tests.
type Client struct{ HTTP *http.Client }

// NewClient follows no redirect: the header with the key would go along.
func NewClient() Client {
	return Client{HTTP: netguard.Client(netguard.Dialer{Timeout: pageTime, Ports: []uint16{443}}, 0)}
}

type answer struct {
	// GitHub
	Number      int64           `json:"number"`
	Body        string          `json:"body"`
	PullRequest json.RawMessage `json:"pull_request"`
	User        struct {
		Login string `json:"login"`
	} `json:"user"`
	// GitLab
	IID          int64  `json:"iid"`
	Description  string `json:"description"`
	Confidential bool   `json:"confidential"`
	Author       struct {
		Username string `json:"username"`
	} `json:"author"`
	// both
	Title     string    `json:"title"`
	State     string    `json:"state"`
	CreatedAt time.Time `json:"created_at"`
}

// issue is false for pull requests and what only members of the project should see.
func (a answer) issue(s Source) (Issue, bool) {
	number, author := a.Number, a.User.Login
	if s.Kind == GitLab {
		number, author = a.IID, a.Author.Username
	}
	if number < 1 || a.Confidential || len(a.PullRequest) > 0 && string(a.PullRequest) != "null" || a.State != "open" && a.State != "opened" {
		return Issue{}, false
	}
	out := Issue{Number: number, Title: oneLine(a.Title, maxTitle), Author: oneLine(author, 60), Link: s.link(number), CreatedAt: a.CreatedAt.Unix()}
	if out.Title == "" {
		out.Title = fmt.Sprintf("#%d", number)
	}
	return out, true
}

// readText is apart from issue, so that a list doesn't work through texts that nobody sees.
func (i *Issue) readText(a answer, s Source) {
	text := a.Body
	if s.Kind == GitLab {
		text = a.Description
	}
	i.setText(a.Title, text)
}

func (i *Issue) setText(title, text string) {
	i.Hidden = hides(title) || hides(text)
	text, long := clip(text, 4*maxText) // before it is worked on, which takes several times its memory
	text = strings.ReplaceAll(text, "\t", "    ")
	i.Text, i.Cut = clip(coding.PlainWords(text, len(text)), maxText)
	i.Cut = i.Cut || long
}

func oneLine(s string, most int) string {
	s, _ = clip(s, 8*most)
	return strings.Join(strings.Fields(coding.PlainWords(s, most-1)), " ")
}

var (
	// What a page of an issue leaves out: definitions of links, comments and the like, tags with more than a name, titles, long descriptions of pictures.
	notShown = regexp.MustCompile(`(?m)^ {0,3}\[[^\]\n]+\]:|<[!?]|<[A-Za-z][^<>]*\s[^<>]*>|\]\([^()\s]+\s+["'(]|!\[(?:[^\]\s]*\s+){3}[^\]]*\]`)
	// GitHub writes this for each picture that somebody pastes. Without a space in it, there is no room for an order.
	pastedPicture = regexp.MustCompile(`<img(?:\s+(?:width|height|src|alt)="[^"\s]*")*\s*/?>`)
)

// hides: markup without a visible trace, or signs without a shape that can carry a message. Emoji use the joiner.
func hides(s string) bool {
	return notShown.MatchString(pastedPicture.ReplaceAllString(s, "")) || strings.ContainsFunc(s, func(r rune) bool {
		return unicode.Is(unicode.Cf, r) && r != '\u200d' && r != '\ufeff' || r >= 0xE0100 && r <= 0xE01EF
	})
}

func clip(s string, most int) (string, bool) {
	if len(s) <= most {
		return s, false
	}
	for most > 0 && !utf8.RuneStart(s[most]) {
		most--
	}
	s = s[:most]
	if i := strings.LastIndexByte(s, '\n'); i > most-keptByLine && i > 0 {
		s = s[:i]
	}
	return strings.TrimSpace(s), true
}

// List returns the newest open issues without their texts. More is true if there are or may be older ones.
func (c Client) List(ctx context.Context, s Source) (out []Issue, more bool, err error) {
	if s.Kind == Trello {
		return c.boardCards(ctx, s)
	}
	query := url.Values{"per_page": {fmt.Sprint(perPage)}, "state": {"open"}}
	if s.Kind == GitLab {
		query = url.Values{"per_page": {fmt.Sprint(perPage)}, "state": {"opened"}, "confidential": {"false"}}
	}
	out = []Issue{}
	for page := 1; page <= maxPages; page++ {
		query.Set("page", fmt.Sprint(page))
		seen := 0
		err := c.get(ctx, s, s.api()+"?"+query.Encode(), maxPage, func(d *json.Decoder) error {
			if t, err := d.Token(); err != nil || t != json.Delim('[') {
				return ErrAnswer
			}
			for d.More() { // one by one, so that only one text is in memory
				var a answer
				if err := d.Decode(&a); err != nil {
					return err
				}
				seen++
				if one, ok := a.issue(s); ok && len(out) <= Newest && !slices.ContainsFunc(out, func(i Issue) bool { return i.Number == one.Number }) { // a new one moves the last of a page to the next
					out = append(out, one)
				}
			}
			return nil
		})
		if err != nil {
			return nil, false, err
		}
		if len(out) > Newest {
			return out[:Newest], true, nil
		}
		if seen < perPage {
			return out, false, nil
		}
	}
	return out, true, nil
}

// One returns an open issue with its text.
func (c Client) One(ctx context.Context, s Source, number int64) (Issue, error) {
	if s.Kind == Trello {
		return c.boardCard(ctx, s, number)
	}
	var a answer
	if err := c.get(ctx, s, fmt.Sprintf("%s/%d", s.api(), number), maxIssue, func(d *json.Decoder) error { return d.Decode(&a) }); err != nil {
		return Issue{}, err
	}
	out, ok := a.issue(s)
	if !ok || out.Number != number {
		return Issue{}, ErrNoIssue
	}
	out.readText(a, s)
	return out, nil
}

func (c Client) get(ctx context.Context, s Source, address string, most int64, read func(*json.Decoder) error) error {
	ctx, cancel := context.WithTimeout(ctx, pageTime)
	defer cancel()
	r, err := http.NewRequestWithContext(ctx, http.MethodGet, address, nil)
	if err != nil {
		return ErrAnswer
	}
	r.Header.Set("Accept", "application/json")
	r.Header.Set("User-Agent", "BulwarkCP") // GitHub wants one
	switch {
	case s.Kind == Trello:
		if !trelloKey.MatchString(s.Key) {
			return ErrKey
		}
		r.Header.Set("Authorization", trelloAuthorization(s.Key))
	case s.Key == "":
	case s.Kind == GitLab:
		r.Header.Set("PRIVATE-TOKEN", s.Key)
	default:
		r.Header.Set("Authorization", "Bearer "+s.Key)
	}
	res, err := c.HTTP.Do(r)
	if err != nil {
		return errors.New(netguard.Explain(err))
	}
	defer res.Body.Close()
	if s.Kind == Trello && trelloRefusesKey(res) {
		return ErrKey
	}
	if err := refusal(res); err != nil {
		return err
	}
	err = read(json.NewDecoder(io.LimitReader(res.Body, most)))
	if err != nil && ctx.Err() != nil {
		return errors.New(netguard.Explain(ctx.Err()))
	}
	if err != nil {
		return ErrAnswer
	}
	return nil
}

func refusal(res *http.Response) error {
	limit := res.Header.Get("X-RateLimit-Remaining") == "0" || res.Header.Get("Retry-After") != ""
	switch code := res.StatusCode; {
	case code == http.StatusOK:
		return nil
	case code == http.StatusTooManyRequests, code == http.StatusForbidden && limit:
		return ErrLimit
	case code == http.StatusUnauthorized:
		return ErrKey
	case code == http.StatusForbidden, code == http.StatusNotFound, code == http.StatusGone:
		return ErrNotFound
	case code >= 300 && code < 400:
		return ErrMoved
	}
	return ErrAnswer
}
