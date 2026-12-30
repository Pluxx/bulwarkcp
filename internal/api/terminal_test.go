package api

import (
	"bytes"
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
	"time"

	"golang.org/x/sys/unix"

	"bulwarkcp/internal/agent/proto"
	"bulwarkcp/internal/auth"
	"bulwarkcp/internal/features"
	"bulwarkcp/internal/store/db"
)

var terminalSize = map[string]int{"cols": 80, "rows": 24}

// openFakeTerminal opens a terminal without a shell and returns its path and the end that the shell would have.
func openFakeTerminal(t *testing.T, p *person, site int64) (string, *os.File) {
	t.Helper()
	path := fmt.Sprintf("/sites/%d/terminal", site)
	path += "/" + p.want(200, "", "POST", path, terminalSize)["id"].(string)
	p.api.shells.mu.Lock()
	defer p.api.shells.mu.Unlock()
	open := p.api.shells.open[path[strings.LastIndex(path, "/")+1:]]
	shell, err := os.OpenFile(fmt.Sprintf("/dev/pts/%d", open.number), os.O_RDWR|unix.O_NOCTTY, 0)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { shell.Close() })
	return path, shell
}

func newTerminalAPI(t *testing.T) (*testAPI, *systemAgent) {
	a, agent := newSystemAPI(t)
	if err := features.Set(t.Context(), a.Store, "terminal", true); err != nil {
		t.Fatal(err)
	}
	return a, agent
}

func TestTerminalAccess(t *testing.T) {
	a, agent := newTerminalAPI(t)
	mine, other := a.site("mine"), a.site("other")
	path := fmt.Sprintf("/sites/%d/terminal", mine.ID)
	dev, viewer, admin := a.as(auth.RoleDeveloper, mine.ID), a.as(auth.RoleViewer, mine.ID), a.as(auth.RoleAdmin)
	viewer.want(403, "", "POST", path, terminalSize)
	dev.want(404, "", "POST", fmt.Sprintf("/sites/%d/terminal", other.ID), terminalSize)
	dev.want(422, "", "POST", path, map[string]int{"cols": 0, "rows": 24})
	if openTerminals(a) != 0 || agent.calls["site.terminal"] != 0 {
		t.Fatal("a refused terminal stayed open")
	}

	id, _ := openFakeTerminal(t, dev, mine.ID)
	// An admin has access to every site, but not to the terminal of someone else, and a second session of the same person hasn't either.
	admin.want(404, "not_found", "POST", id, map[string]string{"data": "id\n"})
	token, session, err := a.Auth.StartSession(t.Context(), dev.user, auth.StateFull, auth.Client{IP: "127.0.0.1"}, nil)
	if err != nil {
		t.Fatal(err)
	}
	second := &person{api: a, user: dev.user, cookie: auth.Cookie(token, false), csrf: session.Csrf}
	second.want(404, "not_found", "POST", id, map[string]string{"data": "id\n"})
	dev.want(204, "", "POST", id, map[string]string{"data": "id\n"})

	for range maxTerminalsPerUser - 1 {
		openFakeTerminal(t, dev, mine.ID)
	}
	dev.want(429, "too_many", "POST", path, terminalSize)

	agent.output["site.terminal"] = &proto.Error{Code: "conflict", Message: "the site is suspended"}
	open := openTerminals(a)
	admin.want(409, "conflict", "POST", path, terminalSize)
	if openTerminals(a) != open {
		t.Error("a terminal without a shell stayed open")
	}
	if err := features.Set(t.Context(), a.Store, "terminal", false); err != nil {
		t.Fatal(err)
	}
	dev.want(403, "feature_off", "POST", id, map[string]string{"data": "id\n"})
}

func TestTerminalStream(t *testing.T) {
	a, _ := newTerminalAPI(t)
	site := a.site("mine")
	dev := a.as(auth.RoleDeveloper, site.ID)
	path, shell := openFakeTerminal(t, dev, site.ID)

	dev.want(204, "", "POST", path, map[string]any{"data": "typed\r", "size": map[string]int{"cols": 100, "rows": 40}})
	size, err := unix.IoctlGetWinsize(int(shell.Fd()), unix.TIOCGWINSZ)
	if err != nil || size.Col != 100 || size.Row != 40 {
		t.Fatalf("size %+v, %v", size, err)
	}
	line := make([]byte, 64)
	if n, err := shell.Read(line); err != nil || string(line[:n]) != "typed\n" {
		t.Fatalf("shell got %q, %v", line[:n], err)
	}

	done := make(chan *httptest.ResponseRecorder)
	go func() { done <- dev.do("GET", path, nil) }()
	if _, err := shell.WriteString("answer"); err != nil {
		t.Fatal(err)
	}
	for deadline := time.Now().Add(5 * time.Second); !terminalRead(a); time.Sleep(time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatal("nobody reads")
		}
	}
	shell.Close()
	w := <-done
	if w.Code != http.StatusOK || !strings.HasSuffix(w.Body.String(), "answer") || w.Header().Get("X-Accel-Buffering") != "no" {
		t.Fatalf("%d %q", w.Code, w.Body)
	}
	dev.want(404, "not_found", "POST", path, map[string]string{"data": "x"})
	entries, err := a.Store.ListAudit(t.Context(), db.ListAuditParams{})
	if err != nil {
		t.Fatal(err)
	}
	for _, e := range entries {
		if strings.Contains(fmt.Sprint(e), "typed") || strings.Contains(fmt.Sprint(e), "WriteTerminal") {
			t.Errorf("input is in the audit log: %+v", e)
		}
	}
}

func terminalRead(a *testAPI) bool {
	a.shells.mu.Lock()
	defer a.shells.mu.Unlock()
	for _, t := range a.shells.open {
		return t.read.Load()
	}
	return false
}

func TestKeptTerminal(t *testing.T) {
	a, _ := newTerminalAPI(t)
	site := a.site("mine")
	dev, other := a.as(auth.RoleDeveloper, site.ID), a.as(auth.RoleAdmin)
	path, shell := openFakeTerminal(t, dev, site.ID)
	listed := func(p *person) int { return len(p.list("/terminals")) }
	if listed(dev) != 0 {
		t.Error("a terminal that nobody put aside is listed")
	}
	dev.want(204, "", "POST", path, map[string]any{"keep": true})
	if listed(dev) != 1 || listed(other) != 0 {
		t.Error("only its own session sees a kept terminal")
	}
	dev.want(409, "conflict", "POST", path, map[string]string{"data": "id\n"})
	dev.want(409, "conflict", "POST", path, map[string]any{"data": "id\n", "keep": false}) // taking it back needs a confirmed identity
	if listed(dev) != 1 {
		t.Error("the terminal was taken back without a confirmation")
	}

	read := func(ctx context.Context) chan *httptest.ResponseRecorder {
		done := make(chan *httptest.ResponseRecorder, 1)
		r := httptest.NewRequestWithContext(ctx, "GET", "http://localhost:8443/api"+path, nil)
		r.AddCookie(dev.cookie)
		w := httptest.NewRecorder()
		go func() { a.h.ServeHTTP(w, r); done <- w }()
		return done
	}
	reader := func() int {
		a.shells.mu.Lock()
		defer a.shells.mu.Unlock()
		for _, open := range a.shells.open {
			open.output.mu.Lock()
			defer open.output.mu.Unlock()
			return open.output.reader
		}
		return -1
	}
	ctx, leave := context.WithCancel(t.Context())
	first := read(ctx)
	eventually(t, func() bool { return reader() == 1 })
	if listed(dev) != 0 {
		t.Error("a terminal that a page shows is still put aside")
	}
	dev.want(204, "", "POST", path, map[string]any{"keep": true})
	leave()
	<-first
	if _, err := shell.WriteString("while away"); err != nil {
		t.Fatal(err)
	}
	second := read(t.Context())
	eventually(t, func() bool { return reader() == 2 })
	third := read(t.Context()) // takes over, as after a reload that the server didn't notice
	<-second
	eventually(t, func() bool { return reader() == 3 })
	eventually(t, func() bool { // what the shell wrote arrives on its own time
		a.shells.mu.Lock()
		defer a.shells.mu.Unlock()
		for _, open := range a.shells.open {
			open.output.mu.Lock()
			defer open.output.mu.Unlock()
			return strings.Contains(string(open.output.tail), "while away")
		}
		return false
	})
	dev.want(204, "", "DELETE", path, nil)
	if w := <-third; !strings.Contains(w.Body.String(), "while away") || w.Header().Get("X-Replay") == "" {
		t.Errorf("%q", w.Body)
	}
	if listed(dev) != 0 {
		t.Error("an ended terminal is still listed")
	}
}

func eventually(t *testing.T, done func() bool) {
	t.Helper()
	for deadline := time.Now().Add(5 * time.Second); !done(); time.Sleep(time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatal("it didn't happen")
		}
	}
}

func TestTerminalOutput(t *testing.T) {
	o := newTerminalOutput()
	o.write([]byte("start\n"))
	o.write(bytes.Repeat([]byte("x"), terminalTail)) // more than it remembers, and nobody has to read it
	o.write([]byte("\nend"))
	reader, old := o.attach()
	buffer := make([]byte, terminalTail)
	if n := o.next(reader, buffer); n != old || string(buffer[:n]) != "end" {
		t.Errorf("%d old bytes, got %d", old, n)
	}
	written := make(chan struct{})
	go func() {
		o.write(make([]byte, terminalTail))
		o.write([]byte("!")) // waits for the reader
		close(written)
	}()
	total := 0
	for total < terminalTail+1 {
		total += o.next(reader, buffer[:1000])
	}
	<-written
	o.write(make([]byte, terminalTail))
	go func() { time.Sleep(10 * time.Millisecond); o.close() }()
	o.write([]byte("too late")) // waits until the terminal closes
	if n := o.next(reader, buffer); n != terminalTail {
		t.Errorf("%d bytes left at the end", n)
	}
	if o.next(reader, buffer) != 0 || !o.detach(reader) || o.detach(reader) {
		t.Error("the end isn't told")
	}
}

func openTerminals(a *testAPI) int {
	a.shells.mu.Lock()
	defer a.shells.mu.Unlock()
	return len(a.shells.open)
}
