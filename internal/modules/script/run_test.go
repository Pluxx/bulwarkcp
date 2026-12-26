package script

import (
	"bytes"
	"context"
	"crypto/tls"
	"encoding/json"
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"bulwarkcp/internal/modules"
)

const frame = `
def action(ctx, name, args):
    return change(title = name, env = {"MODS": args.get("mods", "")}, notes = json.encode({"n": 1}))
`

func page(body string) string {
	return "def page(ctx):\n    " + strings.ReplaceAll(strings.TrimSpace(body), "\n", "\n    ") + "\n" + frame
}

func run(t *testing.T, r Runner, call, script string) modules.Answer {
	t.Helper()
	req := modules.Request{
		Protocol: modules.Version, Call: call, Script: script, Hosts: []string{"api.example.com", "cdn.example.com"},
		Context: modules.Context{Language: "de", Stack: "mc", Fields: map[string]string{"version": "1.21"}},
	}
	if call == modules.CallAction {
		req.Action, req.Args = "add", map[string]string{"mods": "a,b"}
	}
	return r.Run(t.Context(), &req)
}

func wantFailure(t *testing.T, name string, a modules.Answer, code string, parts ...string) {
	t.Helper()
	if a.Failure == nil || a.Failure.Code != code {
		t.Errorf("%s: %+v, want a failure %q", name, a, code)
		return
	}
	for _, part := range parts {
		if !strings.Contains(a.Failure.Message, part) {
			t.Errorf("%s: %q doesn't say %q", name, a.Failure.Message, part)
		}
	}
}

func TestBlocks(t *testing.T) {
	a := run(t, Runner{}, modules.CallPage, page(`
b = button("Remove", "remove", args = {"id": "x"}, danger = True)
return [
    heading("Hi " + ctx.language),
    notice("careful", tone = "warning"),
    table("Mods", ["Name", "Version"], [row([cell("A", note = "n", url = "https://cdn.example.com/a", tone = "success"), ctx.fields["version"]], [b])], empty = "None"),
    form([field("q", "Search", type = "search"), field("v", "V", type = "select", value = "1", options = [("1", "One"), ("2", "Two")])], button("Go", "find", primary = True)),
    buttons([b]),
    text("bye"),
]`))
	if a.Failure != nil {
		t.Fatal(a.Failure)
	}
	raw, _ := json.Marshal(a.Blocks)
	want := `[{"kind":"heading","text":"Hi de"},{"kind":"notice","text":"careful","tone":"warning"},` +
		`{"kind":"table","caption":"Mods","columns":["Name","Version"],"rows":[{"cells":[{"text":"A","note":"n","url":"https://cdn.example.com/a","tone":"success"},{"text":"1.21"}],"buttons":[{"label":"Remove","action":"remove","args":{"id":"x"},"danger":true}]}],"empty":"None"},` +
		`{"kind":"form","fields":[{"name":"q","label":"Search","type":"search","value":""},{"name":"v","label":"V","type":"select","value":"1","options":[{"value":"1","label":"One"},{"value":"2","label":"Two"}]}],"buttons":[{"label":"Go","action":"find","args":{},"primary":true}]},` +
		`{"kind":"buttons","buttons":[{"label":"Remove","action":"remove","args":{"id":"x"},"danger":true}]},{"kind":"text","text":"bye"}]`
	if string(raw) != want {
		t.Errorf("got  %s\nwant %s", raw, want)
	}
	c := run(t, Runner{}, modules.CallAction, page("return []"))
	if c.Change == nil || c.Change.Env["MODS"] != "a,b" || c.Change.Notes != `{"n":1}` {
		t.Errorf("change %+v, %v", c.Change, c.Failure)
	}
}

func TestMistakes(t *testing.T) {
	for name, c := range map[string]struct {
		body  string
		parts []string
	}{
		"missing key":      {`return [text(ctx.fields["nope"])]`, []string{"Line 2", "nope"}},
		"deeper":           {"def f():\n    fail(\"broken\")\nf()", []string{"Line 3", "broken"}},
		"syntax":           {`return [`, []string{"Line "}},
		"unknown name":     {"\nreturn open('/etc/passwd')", []string{"Line 2", "open"}},
		"wrong type":       {"return [\"x\"]", []string{"string", "want blocks"}},
		"no list":          {"return 5", []string{"int"}},
		"nothing":          {"return []", []string{"page"}},
		"change on a page": {`return change("a")`, []string{"only an action"}},
		"foreign link":     {`return [table("T", ["a"], [row([cell("x", url = "https://evil.example/")])])]`, []string{"link"}},
		"cells":            {`return [table("T", ["a", "b"], [row(["x"])])]`, []string{"block 1", "row 1", "2 columns"}},
		"recursion":        {"def f(): return g()\ndef g(): return f()\nreturn f()", []string{"recursively"}},
		"while":            {"while True: pass", []string{"while"}},
		"big number":       {"return [text(str(1 << 10000000))]", []string{"Line 2"}},
		"huge string":      {`return [text("x" * (1 << 40))]`, []string{"Line 2"}},
		"deep JSON":        {`return [text(str(json.decode("[" * 100000)))]`, []string{"Line 2", "too many parts"}},
		"bad JSON":         {`return [text(json.decode("{,}"))]`, []string{"Line 2", "not valid JSON"}},
	} {
		wantFailure(t, name, run(t, Runner{}, modules.CallPage, page(c.body)), "script", c.parts...)
	}
	wantFailure(t, "refuse", run(t, Runner{}, modules.CallPage, page(`refuse("Not on this server")`)), "refused", "Not on this server")
}

func TestCheck(t *testing.T) {
	if a := run(t, Runner{}, modules.CallCheck, page("return 5")); a.Failure != nil || a.Blocks != nil {
		t.Errorf("%+v", a)
	}
	for name, c := range map[string][2]string{
		"no page":         {frame, "page(ctx)"},
		"no action":       {"def page(ctx): return []", "action(ctx, name, args)"},
		"page is a value": {"page = 1\n" + frame, "page(ctx)"},
		"parameters":      {"def page(): return []\n" + frame, "page(ctx)"},
		"load":            {`load("x.star", "y")` + "\n" + page("return []"), "load"},
		"network at once": {`x = http_get("https://api.example.com/")` + "\n" + page("return []"), "Line 1"},
		"empty":           {"", "page(ctx)"},
	} {
		wantFailure(t, name, run(t, Runner{}, modules.CallCheck, c[0]), "script", c[1])
	}
}

func TestLimits(t *testing.T) {
	wantFailure(t, "endless loop", run(t, Runner{}, modules.CallPage, page("for i in range(1 << 40): pass")), "limit", "steps")
	wantFailure(t, "loop at the top", run(t, Runner{}, modules.CallCheck, "x = [0 for i in range(1 << 40) if False]\n"+page("return []")), "limit", "steps")
	started := time.Now()
	wantFailure(t, "memory", run(t, Runner{}, modules.CallPage, page("l = []\nfor i in range(1 << 40): l.append('x' * 100000 + str(i))")), "limit", "memory")
	if d := time.Since(started); d > 5*time.Second {
		t.Errorf("memory: noticed after %s", d)
	}
	if a := run(t, Runner{}, modules.CallPage, page("print('x')\nreturn [text('ok')]")); a.Failure != nil {
		t.Errorf("print: %v", a.Failure)
	}
}

// A builtin that runs for long doesn't notice that it was canceled, but nobody waits for it.
func TestPanelLeaves(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 50*time.Millisecond)
	defer cancel()
	started := time.Now()
	Runner{}.Run(ctx, &modules.Request{Protocol: 1, Call: modules.CallPage, Script: page("return [text(str(max(range(400000000))))]")})
	if d := time.Since(started); d > farewell+2*time.Second {
		t.Errorf("went on for %s", d)
	}
}

func TestServe(t *testing.T) {
	panel, socket := net.Pipe()
	defer panel.Close()
	ended := make(chan error, 1)
	go func() { ended <- Runner{}.Serve(t.Context(), socket, socket) }()
	raw, _ := json.Marshal(modules.Request{Protocol: 1, Call: modules.CallCheck, Script: page("return []"), Hosts: []string{}})
	if _, err := panel.Write(append(raw, '\n')); err != nil {
		t.Fatal(err)
	}
	answer := make([]byte, 200)
	n, err := panel.Read(answer)
	if err != nil || string(answer[:n]) != "{\"protocol\":1}\n" {
		t.Errorf("%q, %v", answer[:n], err)
	}
	if err := <-ended; err != nil {
		t.Error(err)
	}
	var out bytes.Buffer
	if err := (Runner{}).Serve(t.Context(), strings.NewReader("{}\n"), &out); err == nil || !strings.Contains(out.String(), "failure") {
		t.Errorf("a broken request: %q, %v", out.String(), err)
	}
}

// web is a server on this machine that plays all hosts.
func web(t *testing.T, h http.HandlerFunc) Runner {
	t.Helper()
	s := httptest.NewTLSServer(h)
	t.Cleanup(s.Close)
	return Runner{Version: "9.9", transport: &http.Transport{
		DisableCompression: true,
		TLSClientConfig:    &tls.Config{InsecureSkipVerify: true}, //nolint:gosec // only here
		DialContext: func(ctx context.Context, network, _ string) (net.Conn, error) {
			return new(net.Dialer).DialContext(ctx, network, s.Listener.Addr().String())
		},
	}}
}

func TestHTTP(t *testing.T) {
	var asked []string
	r := web(t, func(w http.ResponseWriter, r *http.Request) {
		asked = append(asked, r.Host+r.URL.String())
		if r.UserAgent() != "bulwarkcp-script/9.9" || r.Referer() != "" || r.Header.Get("Cookie") != "" || r.Header.Get("Accept-Encoding") != "" {
			t.Errorf("headers %v", r.Header)
		}
		switch r.URL.Path {
		case "/a":
			http.SetCookie(w, &http.Cookie{Name: "a", Value: "b"})
			fmt.Fprint(w, `{"n":[1,2.5,null,true,"ä"],"big":123456789012345678901234567890}`)
		case "/moved":
			http.Redirect(w, r, "https://cdn.example.com/a", http.StatusFound)
		default:
			http.NotFound(w, r)
		}
	})
	a := run(t, r, modules.CallPage, page(`
v = http_get("https://api.example.com/a", {"ids": json.encode(["x", "y&z"]), "n": 5, "b": False})
moved = http_get("https://api.example.com/moved")
none = http_get("https://api.example.com/none", default = None)
return [text("%s %s %s" % (v["n"], moved["n"][0], none))]`))
	if a.Failure != nil || a.Blocks[0].Text != `[1, 2.5, None, True, "ä"] 1 None` {
		t.Errorf("%+v", a)
	}
	want := "api.example.com/a?b=false&ids=%5B%22x%22%2C%22y%26z%22%5D&n=5 api.example.com/moved cdn.example.com/a api.example.com/none"
	if got := strings.Join(asked, " "); got != want {
		t.Errorf("asked %s", got)
	}
	wantFailure(t, "404", run(t, r, modules.CallPage, page(`return [text(http_get("https://api.example.com/none"))]`)), "script", "Line 2", "404")
}

func TestHTTPStaysWithItsHosts(t *testing.T) {
	foreign := false
	r := web(t, func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.Host != "api.example.com":
			foreign = true
		case r.URL.Path == "/away":
			http.Redirect(w, r, "https://evil.example/", http.StatusFound)
		case r.URL.Path == "/down":
			http.Redirect(w, r, "http://api.example.com/", http.StatusFound)
		case r.URL.Path == "/port":
			http.Redirect(w, r, "https://api.example.com:8443/", http.StatusFound)
		case r.URL.Path == "/inside":
			http.Redirect(w, r, "https://127.0.0.1/", http.StatusFound)
		case r.URL.Path == "/round":
			http.Redirect(w, r, "/round", http.StatusFound)
		}
	})
	get := func(address string) modules.Answer {
		return run(t, r, modules.CallPage, page(`return [text(str(http_get("`+address+`")))]`))
	}
	for _, address := range []string{
		"https://evil.example/", "http://api.example.com/", "https://api.example.com:443/", "https://api.example.com@evil.example/", "https://x:y@api.example.com/",
		"https://api.example.com.evil.example/", "https://API.example.com/", "file:///etc/passwd", "//api.example.com/", "https:api.example.com", "",
		"https://127.0.0.1/", "https://api.example.com/away", "https://api.example.com/down", "https://api.example.com/port", "https://api.example.com/inside",
	} {
		wantFailure(t, address, get(address), "script", "Line 2", "header")
	}
	wantFailure(t, "endless redirect", get("https://api.example.com/round"), "limit", "requests")
	if foreign {
		t.Error("another host was asked")
	}
	if a := (Runner{}).newFetcher(t.Context(), nil); a.client.Jar != nil || a.client.Transport.(*http.Transport).Proxy != nil {
		t.Error("cookies or a proxy")
	}
	for _, address := range []string{"127.0.0.1:443", "10.0.0.1:443", "192.168.1.1:443", "169.254.169.254:443", "[::1]:443", "[::ffff:127.0.0.1]:443", "[fd00::1]:443", "0.0.0.0:443", "x"} {
		if publicOnly("tcp", address, nil) == nil {
			t.Errorf("%s is no address on the internet", address)
		}
	}
	if err := publicOnly("tcp", "93.184.216.34:443", nil); err != nil {
		t.Error(err)
	}
}

func TestHTTPLimits(t *testing.T) {
	requests := 0
	r := web(t, func(w http.ResponseWriter, r *http.Request) {
		requests++
		switch r.URL.Path {
		case "/large":
			fmt.Fprint(w, `["`+strings.Repeat("x", maxBody)+`"]`)
		case "/parts":
			fmt.Fprint(w, "["+strings.Repeat("0,", maxValues)+"0]")
		case "/zip":
			w.Header().Set("Content-Encoding", "gzip")
			fmt.Fprint(w, `[]`)
		case "/html":
			fmt.Fprint(w, `<html>`)
		case "/short":
			w.Header().Set("Content-Length", "100")
			fmt.Fprint(w, `[1`)
		case "/busy":
			w.Header().Set("Retry-After", "7")
			w.WriteHeader(http.StatusTooManyRequests)
		case "/broken":
			w.WriteHeader(http.StatusBadGateway)
		case "/wrong":
			w.WriteHeader(http.StatusBadRequest)
		default:
			fmt.Fprint(w, `[]`)
		}
	})
	for _, c := range []struct{ path, code, part string }{
		{"/large", "limit", "too large"}, {"/parts", "limit", "too large"}, {"/zip", "network", "form"}, {"/html", "network", "no JSON"},
		{"/short", "network", "api.example.com"}, {"/busy", "network", "in 7 seconds"}, {"/broken", "network", "502"}, {"/wrong", "script", "400"},
	} {
		a := run(t, r, modules.CallPage, page(`return [text(str(len(http_get("https://api.example.com`+c.path+`"))))]`))
		wantFailure(t, c.path, a, c.code, c.part)
	}
	requests = 0
	wantFailure(t, "too many", run(t, r, modules.CallPage, page(`
for i in range(100): http_get("https://api.example.com/")`)), "limit", "requests")
	if requests != maxRequests {
		t.Errorf("%d requests", requests)
	}
	dead := Runner{transport: &http.Transport{DialContext: func(context.Context, string, string) (net.Conn, error) {
		return nil, &net.DNSError{Err: "no such host", Name: "secret", Server: "10.0.0.2:53", IsNotFound: true}
	}}}
	a := run(t, dead, modules.CallPage, page(`return [text(http_get("https://api.example.com/"))]`))
	wantFailure(t, "no DNS", a, "network", "api.example.com was not found")
}

func TestConsoleAndTick(t *testing.T) {
	const script = `
def page(ctx):
    if not ctx.console:
        return ask(["list"], "found", {"a": "b"})
    return [text(ctx.console[0].command + ctx.console[0].lines[0] + str(ctx.console[0].ok))]

def action(ctx, name, args):
    return change("T", commands = ["say hi"], background = not ctx.background)

def tick(ctx):
    if ctx.memo:
        return None
    if ctx.today == "ask":
        return ask(["list"])
    if ctx.today == "http":
        return http_get("https://api.example.com/")
    if ctx.today == "page":
        return [text("x")]
    return keep(memo = json.encode([ctx.now, ctx.today, ctx.zone]), commands = ["say hi"])
`
	req := modules.Request{Protocol: modules.Version, Script: script, Hosts: []string{"api.example.com"}, Background: true}
	call := func(name string) modules.Answer {
		req.Call = name
		req.Action, req.Context.Clock = "", nil
		if name == modules.CallAction {
			req.Action = "go"
		}
		return web(t, func(w http.ResponseWriter, _ *http.Request) { t.Error("a tick reached the network") }).Run(t.Context(), &req)
	}
	tick := func(today string) modules.Answer {
		req.Call, req.Context.Clock = modules.CallTick, &modules.Clock{Now: 5, Today: today, Zone: "UTC"}
		return web(t, func(http.ResponseWriter, *http.Request) { t.Error("a tick reached the network") }).Run(t.Context(), &req)
	}
	if a := call(modules.CallCheck); a.Failure != nil {
		t.Fatal(a.Failure)
	}
	if a := call(modules.CallPage); a.Ask == nil || a.Ask.Commands[0] != "list" || a.Ask.Action != "found" || a.Ask.Args["a"] != "b" {
		t.Errorf("ask: %+v", a)
	}
	if a := call(modules.CallAction); a.Change == nil || a.Change.Commands[0] != "say hi" || a.Change.Background == nil || !*a.Change.Background || a.Change.Sets() {
		t.Errorf("change: %+v", a)
	}
	if a := tick("2026-12-26"); a.Keep == nil || *a.Keep.Memo != `[5,"2026-12-26","UTC"]` || a.Keep.Commands[0] != "say hi" {
		t.Errorf("tick: %+v", a)
	}
	if a := tick("ask"); a.Ask == nil {
		t.Errorf("ask in a tick: %+v", a)
	}
	wantFailure(t, "network in a tick", tick("http"), "script", "only page and action can use the network")
	wantFailure(t, "page in a tick", tick("page"), "script")
	req.Context.Console = []modules.Console{{Command: "list", Lines: []string{" none "}, OK: true}}
	if a := call(modules.CallPage); a.Blocks == nil || a.Blocks[0].Text != "list none True" {
		t.Errorf("console: %+v", a)
	}
	req.Context.Memo = "1"
	if a := tick("x"); a.Keep == nil || a.Keep.Memo != nil || len(a.Keep.Commands) != 0 {
		t.Errorf("None: %+v", a)
	}
	req.Context.Memo = ""

	req.Background = false
	wantFailure(t, "a tick that the header hides", call(modules.CallCheck), "script", "background: yes")
	req.Background, req.Script = true, page("return []")
	wantFailure(t, "a header without a tick", call(modules.CallCheck), "script", "tick(ctx)")
	req.Script = page(`return [text(str(ctx.now))]`)
	wantFailure(t, "time on a page", call(modules.CallPage), "script", "now")
}
