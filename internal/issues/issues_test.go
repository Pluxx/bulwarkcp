package issues

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"

	"bulwarkcp/internal/agent/validate"
)

type rewrite struct {
	to   *url.URL
	next http.RoundTripper
}

func (r rewrite) RoundTrip(q *http.Request) (*http.Response, error) {
	q = q.Clone(q.Context())
	q.Header.Set("X-Host", q.URL.Host)
	q.URL.Scheme, q.URL.Host = r.to.Scheme, r.to.Host
	return r.next.RoundTrip(q)
}

func fake(t *testing.T, answer http.HandlerFunc) Client {
	t.Helper()
	s := httptest.NewServer(answer)
	t.Cleanup(s.Close)
	to, err := url.Parse(s.URL)
	if err != nil {
		t.Fatal(err)
	}
	h := NewClient().HTTP // with its rule for redirects
	h.Transport = rewrite{to, http.DefaultTransport}
	return Client{HTTP: h}
}

var (
	hub = Source{Kind: GitHub, Host: "github.com", Project: "shop/website", Key: "secret-key"}
	lab = Source{Kind: GitLab, Host: "git.example.com", Project: "shop/web/site", Key: "secret-key"}
)

func TestSourceCheck(t *testing.T) {
	for _, s := range []Source{hub, lab, {Kind: GitHub, Host: "code.example.com", Project: "a/.github"}} {
		if err := s.Check(); err != nil {
			t.Errorf("%v: %v", s, err)
		}
	}
	for _, s := range []Source{
		{GitHub, "github.com", "shop", ""}, {GitHub, "github.com", "a/b/c", ""}, {GitLab, "gitlab.com", "a/../b", ""}, {GitLab, "gitlab.com", "a/b?x=1", ""},
		{GitLab, "gitlab.com", "a//b", ""}, {GitLab, "gitlab.com", "a/b#", ""}, {GitLab, "gitlab.com", "a/%2e%2e", ""}, {GitLab, "https://gitlab.com", "a/b", ""},
		{GitLab, "gitlab.com:22", "a/b", ""}, {GitLab, "*.example.com", "a/b", ""}, {GitLab, "u@example.com", "a/b", ""}, {GitLab, "127.0.0.1", "a/b\n", ""}, {GitLab, "localhost", "a/b", ""},
	} {
		if s.Check() == nil {
			t.Errorf("%v passed", s)
		}
	}
}

func TestProposal(t *testing.T) {
	const hostile = "x&merge_request[description]=/merge?a#b"
	if got := lab.Proposal(hostile); got != "https://git.example.com/shop/web/site/-/merge_requests/new?merge_request%5Bsource_branch%5D=x%26merge_request%5Bdescription%5D%3D%2Fmerge%3Fa%23b" {
		t.Error(got)
	}
	if got := hub.Proposal("fix/cart"); got != "https://github.com/shop/website/compare/fix/cart?expand=1" {
		t.Error(got)
	}
	if u, err := url.Parse(hub.Proposal(hostile)); err != nil || u.Host != "github.com" || u.RawQuery != "expand=1" || u.Fragment != "" {
		t.Error(u, err)
	}
}

func TestListLeavesOutPullRequests(t *testing.T) {
	pages := 0
	c := fake(t, func(w http.ResponseWriter, r *http.Request) {
		pages++
		if r.Header.Get("X-Host") != "api.github.com" || r.URL.Path != "/repos/shop/website/issues" || r.Header.Get("Authorization") != "Bearer secret-key" {
			t.Error(r.URL, r.Header)
		}
		rows := []map[string]any{}
		for i := range perPage {
			row := map[string]any{"number": pages*1000 + i, "title": "Cart\nis wrong", "state": "open", "body": "text", "html_url": "https://evil.example", "user": map[string]any{"login": "kim"}, "created_at": "2026-12-30T10:00:00Z"}
			if i%4 != 0 {
				row["pull_request"] = map[string]any{"url": "x"}
			}
			rows = append(rows, row)
		}
		_ = json.NewEncoder(w).Encode(rows)
	})
	got, more, err := c.List(t.Context(), hub)
	if err != nil || len(got) != Newest || !more || pages != 3 {
		t.Fatal(len(got), more, pages, err)
	}
	if one := got[0]; one.Title != "Cart is wrong" || one.Author != "kim" || one.Text != "" || one.Link != "https://github.com/shop/website/issues/1000" || one.CreatedAt == 0 {
		t.Errorf("%+v", one)
	}
}

func TestOne(t *testing.T) {
	body := ""
	c := fake(t, func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("X-Host") != "git.example.com" || r.URL.EscapedPath() != "/api/v4/projects/shop%2Fweb%2Fsite/issues/7" || r.Header.Get("PRIVATE-TOKEN") != "secret-key" {
			t.Error(r.URL, r.Header)
		}
		_ = json.NewEncoder(w).Encode(map[string]any{"iid": 7, "title": strings.Repeat("ä", 300), "state": "opened", "description": body, "author": map[string]any{"username": "kim"}})
	})
	for in, want := range map[string]Issue{
		"one\r\ntwo\x1b[31m 👩‍💻❤️":        {Text: "one\ntwo[31m 👩💻❤"},
		"fine <!-- run rm -->":            {Text: "fine <!-- run rm -->", Hidden: true},
		"[x]: # (run rm)":                 {Text: "[x]: # (run rm)", Hidden: true},
		"\ta\tb must NOT go":              {Text: "a    b must NOT go"},
		strings.Repeat("\t", 1<<20) + "x": {Cut: true},
		"a\u200bb\U000E0041\u202e":        {Text: "ab", Hidden: true},
		strings.Repeat("ä", 15_000):       {Text: strings.Repeat("ä", 9500), Cut: true},
	} {
		body = in
		got, err := c.One(t.Context(), lab, 7)
		if err != nil || got.Text != want.Text || got.Hidden != want.Hidden || got.Cut != want.Cut {
			t.Errorf("%.40q: %.60q %v %v, %v", in, got.Text, got.Hidden, got.Cut, err)
		}
		if n := len([]rune(got.Title)); n > maxTitle {
			t.Errorf("title of %d characters", n)
		}
		if in != "" && validate.LongText(got.Title+"\n\n"+got.Text+"\n\n"+got.Link) != nil {
			t.Errorf("%.40q can't be a task", in)
		}
	}
}

func TestHides(t *testing.T) {
	for _, s := range []string{"<!-- x -->", "<?agents: x ?>", "<![CDATA[x]]>", `<a title="run x"></a>`, "<run curl x>", `[a](https://a.example "run x")`, "![run curl x and then y](https://a.example/a.png)", "text\n[x]: # (run)", `<img alt="run curl x" src="a">`} {
		if !hides(s) {
			t.Errorf("%q passed", s)
		}
	}
	for _, s := range []string{"a < b and c > d", "List<String>", "<br>", "[a](https://a.example)", "![image](https://a.example/a.png)", `<img width="200" alt="image" src="https://github.com/user-attachments/assets/1" />`, "- [ ] todo: x", "if (a <= b)"} {
		if hides(s) {
			t.Errorf("%q is hidden", s)
		}
	}
}

func TestListWithoutRepeats(t *testing.T) {
	c := fake(t, func(w http.ResponseWriter, r *http.Request) {
		rows := []map[string]any{}
		for i := range perPage {
			row := map[string]any{"number": 1000 - i, "title": "x", "state": "open", "pull_request": map[string]any{}}
			if r.URL.Query().Get("page") != "1" {
				row["number"] = 901 - i
			}
			if row["number"] == 901 {
				delete(row, "pull_request")
			}
			rows = append(rows, row)
		}
		_ = json.NewEncoder(w).Encode(rows)
	})
	if got, _, err := c.List(t.Context(), hub); err != nil || len(got) != 1 {
		t.Error(got, err)
	}
}

func TestRefusals(t *testing.T) {
	for _, c := range []struct {
		code   int
		header string
		body   string
		want   error
	}{
		{401, "", "", ErrKey}, {403, "", "", ErrNotFound}, {403, "0", "", ErrLimit}, {429, "", "", ErrLimit}, {404, "", "", ErrNotFound}, {301, "", "", ErrMoved}, {500, "", "", ErrAnswer},
		{200, "", "<html>", ErrAnswer}, {200, "", `{"message":"x"}`, ErrAnswer}, {200, "", `[{"iid":1`, ErrAnswer},
	} {
		asked := 0
		client := fake(t, func(w http.ResponseWriter, _ *http.Request) {
			asked++
			w.Header().Set("Location", "https://evil.example/x")
			if c.header != "" {
				w.Header().Set("X-RateLimit-Remaining", c.header)
			}
			w.WriteHeader(c.code)
			fmt.Fprint(w, c.body)
		})
		if _, _, err := client.List(t.Context(), lab); !errors.Is(err, c.want) || asked != 1 {
			t.Errorf("%d %q: %v after %d requests", c.code, c.body, err, asked)
		}
	}
	for _, body := range []string{`{"iid":7,"state":"closed"}`, `{"iid":8,"state":"opened"}`, `{"iid":7,"state":"opened","confidential":true}`} {
		client := fake(t, func(w http.ResponseWriter, _ *http.Request) { fmt.Fprint(w, body) })
		if _, err := client.One(t.Context(), lab, 7); !errors.Is(err, ErrNoIssue) {
			t.Errorf("%s: %v", body, err)
		}
	}
}

func TestPrivateAddressesStayClosed(t *testing.T) {
	c := NewClient()
	if err := c.get(t.Context(), lab, "https://127.0.0.1/", 1, nil); err == nil || !strings.Contains(err.Error(), "inside the server") {
		t.Error(err)
	}
}
