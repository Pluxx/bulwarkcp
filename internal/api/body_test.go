package api

import (
	"errors"
	"io"
	"maps"
	"net/http"
	"net/http/httptest"
	"runtime"
	"slices"
	"strings"
	"testing"

	"bulwarkcp/internal/api/apigen"
	"bulwarkcp/internal/auth"
)

type routeList struct {
	*http.ServeMux
	routes []string
}

func (l *routeList) HandleFunc(pattern string, _ func(http.ResponseWriter, *http.Request)) {
	l.routes = append(l.routes, pattern)
}

func TestEveryRouteHasPermission(t *testing.T) {
	served := &routeList{ServeMux: http.NewServeMux()}
	apigen.HandlerWithOptions(nil, apigen.StdHTTPServerOptions{BaseRouter: served})
	listed := []string{}
	for name, p := range permissions {
		listed = append(listed, p.Route)
		if p.MaxBody > smallBody && p.Body == nil && !p.RawBody {
			t.Errorf("%s: a limit for a body it doesn't have", name)
		}
		if p.Body != nil && p.MaxBody > 13<<20 {
			t.Errorf("%s: decodes up to %d bytes", name, p.MaxBody)
		}
	}
	slices.Sort(served.routes)
	slices.Sort(listed)
	if !slices.Equal(served.routes, listed) {
		t.Fatalf("served: %v\nin the permission table: %v", served.routes, listed)
	}
}

// send is do for a body that isn't made from a value.
func (p *person) send(method, path string, body io.Reader) *httptest.ResponseRecorder {
	r := httptest.NewRequest(method, "http://localhost:8443/api"+path, body)
	r.Header.Set("Content-Type", "application/json")
	if p.cookie != nil {
		r.AddCookie(p.cookie)
	}
	maps.Copy(r.Header, p.header)
	r.Header.Set("X-CSRF-Token", p.csrf)
	w := httptest.NewRecorder()
	p.api.h.ServeHTTP(w, r)
	return w
}

type unread struct{ t *testing.T }

func (u unread) Read([]byte) (int, error) {
	u.t.Error("the body was read")
	return 0, errors.New("not for you")
}

func TestRefusedWithoutReadingTheBody(t *testing.T) {
	a := newTestAPI(t)
	mine, other := a.site("mine"), a.site("other")
	admin, viewer, dev := a.as(auth.RoleAdmin), a.as(auth.RoleViewer), a.as(auth.RoleDeveloper, mine.ID)
	_, token, err := a.Auth.NewAPIToken(t.Context(), admin.user.ID, nil, "ci", true, 1<<40)
	if err != nil {
		t.Fatal(err)
	}
	reader := &person{api: a, header: http.Header{"Authorization": {"Bearer " + token}}}
	otherSite := "/sites/" + itoa(int(other.ID))
	for name, c := range map[string]struct {
		p      *person
		path   string
		status int
	}{
		"nobody":       {&person{api: a}, "/sites", 401},
		"role":         {viewer, "/sites", 403},
		"feature":      {admin, "/stacks", 403},
		"read only":    {reader, "/sites", 403},
		"foreign site": {dev, otherSite + "/preview", 404},
	} {
		if w := c.p.send("POST", c.path, unread{t}); w.Code != c.status {
			t.Errorf("%s: %d %s, want %d", name, w.Code, w.Body, c.status)
		}
	}
	if _, err := a.Store.DB.ExecContext(t.Context(), "UPDATE sessions SET reauth_at = 1"); err != nil {
		t.Fatal(err)
	}
	if w := admin.send("POST", "/channels", unread{t}); w.Code != 403 || !strings.Contains(w.Body.String(), "reauth_required") {
		t.Errorf("without a fresh confirmation: %d %s", w.Code, w.Body)
	}
}

func TestBodyShape(t *testing.T) {
	list := func(item string, n int) string { return "[" + strings.Repeat(item+",", n-1) + item + "]" }
	for name, c := range map[string]struct {
		shape *shape
		body  string
		field string // "" when the body is fine
	}{
		"fine":              {shapeStackInput, ` { "name" : "x" , "ports" : [ {"port":1} , { } ] , "env" : [ ] , "fields" : { } , "nope" : [ 1e3 , null , "\"" ] } `, ""},
		"list":              {shapeStackInput, `{"ports":` + list("{}", 5000) + `}`, "ports"},
		"other case":        {shapeStackInput, `{"PORTS":` + list("{}", 5000) + `}`, "ports"},
		"escaped name":      {shapeStackInput, `{"\u0070orts":` + list("{}", 5000) + `}`, "ports"},
		"other letter":      {shapeStackInput, `{"portſ":` + list("{}", 5000) + `}`, "ports"},
		"second time":       {shapeStackInput, `{"ports":[],"ports":` + list("{}", 5000) + `}`, "ports"},
		"free object":       {shapeStackInput, `{"fields":{"a":` + list("{}", 5000) + `}}`, "fields"},
		"in a list":         {shapeSitePatch, `{"config":{"redirects":[{},{"from":"` + strings.Repeat("a", 501) + `"}]}}`, "redirects.1.from"},
		"enum":              {shapeSitePatch, `{"config":{"kind":"root"}}`, "kind"},
		"escaped enum":      {shapeSitePatch, `{"config":{"kind":"\u0070hp"}}`, ""},
		"empty enum":        {shapeSitePatch, `{"config":{"kind":""}}`, ""},
		"number":            {shapeFirewallRuleInput, `{"port":70000}`, "port"},
		"negative number":   {shapeFirewallRuleInput, `{"port":-1}`, "port"},
		"characters":        {shapeCodeInput, `{"code":"` + strings.Repeat(`ü\n\u00fc`, 13) + `"}`, ""},
		"many characters":   {shapeCodeInput, `{"code":"` + strings.Repeat(`ü\n\u00fc`, 14) + `"}`, "code"},
		"wrong types":       {shapeStackInput, `{"ports":{"a":{}},"name":[],"env":1}`, ""},
		"nested":            {shapeStackInput, `{"x":` + strings.Repeat("[", 100) + strings.Repeat("]", 100) + `}`, ""},
		"escaped emoji":     {shapeCodeInput, `{"code":"` + strings.Repeat(`\ud83d\uDE00`, 40) + `"}`, ""},
		"half emoji":        {shapeCodeInput, `{"code":"` + strings.Repeat(`\ude00`, 41) + `"}`, "code"},
		"invalid bytes":     {shapeCodeInput, `{"code":"` + strings.Repeat("\x80", 41) + `"}`, "code"},
		"not an object":     {shapeStackInput, `7`, ""},
		"escaped backslash": {shapeCodeInput, `{"code":"\\"}`, ""},
	} {
		err := checkBody(httptest.NewRequest(http.MethodPost, "/", strings.NewReader(c.body)), c.shape)
		var p *Problem
		if errors.As(err, &p); (err == nil) != (c.field == "") || (err != nil && (p == nil || p.Status != 422 || p.Field != c.field)) {
			t.Errorf("%s: %v (%+v), want field %q", name, err, p, c.field)
		}
	}
	for _, body := range []string{" ", "{", `{"a":}`, `{} {}`, strings.Repeat("[", 20000) + strings.Repeat("]", 20000)} {
		var p *Problem
		if err := checkBody(httptest.NewRequest(http.MethodPost, "/", strings.NewReader(body)), shapeStackInput); !errors.As(err, &p) || p.Status != 400 {
			t.Errorf("%.10q: %v", body, err)
		}
	}
}

// Only an operation whose body is optional goes on without one.
func TestMissingBody(t *testing.T) {
	a := newTestAPI(t)
	admin := a.as(auth.RoleAdmin)
	site := a.site("shop")
	for _, path := range []string{"/sites", sitePathOf(site, "/clone")} {
		admin.want(400, "invalid", "POST", path, nil)
	}
	admin.want(400, "invalid", "PUT", sitePathOf(site, ""), nil)
}

func TestBodyMemory(t *testing.T) {
	a := newTestAPI(t)
	site := a.site("mine")
	dev := a.as(auth.RoleDeveloper, site.ID)
	address := "/sites/" + itoa(int(site.ID))
	dev.want(413, "too_large", "PUT", address, map[string]string{"x": strings.Repeat("a", 256<<10)})
	dev.want(413, "too_large", "POST", address+"/cron", map[string]string{"x": strings.Repeat("a", 64<<10)})
	chunked := struct{ io.Reader }{strings.NewReader(`{"x":"` + strings.Repeat("a", 256<<10) + `"}`)} // without a length
	if w := dev.send("PUT", address, chunked); w.Code != 413 {
		t.Fatalf("too large without a length: %d", w.Code)
	}
	body := `{"config":{"redirects":[` + strings.Repeat("{},", 80000) + `{}]}}`
	var before, after runtime.MemStats
	runtime.ReadMemStats(&before)
	w := dev.send("PUT", address, strings.NewReader(body))
	runtime.ReadMemStats(&after)
	if used := after.TotalAlloc - before.TotalAlloc; w.Code != 422 || used > 1<<20 {
		t.Fatalf("%d for %d bytes, allocated %d", w.Code, len(body), used)
	}
	if n := len(a.slots.json); n != 0 {
		t.Fatalf("%d slots are still taken", n)
	}
}

func TestDeepBodyIsRefused(t *testing.T) {
	body := `{"x":` + strings.Repeat("[", 9000) + strings.Repeat("]", 9000) + `}`
	if err := checkBody(httptest.NewRequest(http.MethodPost, "/", strings.NewReader(body)), shapeStackInput); err == nil {
		t.Error("9000 levels pass")
	}
}
