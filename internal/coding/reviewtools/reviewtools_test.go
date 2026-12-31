package reviewtools

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"golang.org/x/sys/unix"
)

func ask(t *testing.T, folder string, saved *string, calls ...string) (out []string) {
	t.Helper()
	var in, said bytes.Buffer
	for i, c := range calls {
		fmt.Fprintf(&in, `{"jsonrpc":"2.0","id":%d,"method":"tools/call","params":%s}`+"\n", i, c)
	}
	if err := Serve(&in, &said, folder, Meter(t.TempDir()), func(f json.RawMessage) error { *saved = string(f); return nil }); err != nil {
		t.Fatal(err)
	}
	for line := range strings.Lines(said.String()) {
		out = append(out, line)
	}
	if len(out) != len(calls) {
		t.Fatalf("%d answers for %d calls", len(out), len(calls))
	}
	return out
}

func TestOnlyTheCopy(t *testing.T) {
	top := t.TempDir()
	work := filepath.Join(top, "work")
	for name, text := range map[string]string{"secret": "HIDDEN", "work/changes.txt": "+a\n", "work/src/a.go": "one\ntwo needle\nthree\n"} {
		if err := os.MkdirAll(filepath.Dir(filepath.Join(top, name)), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(top, name), []byte(text), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	for name, to := range map[string]string{"out": top + "/secret", "up": "../secret", "all": "/"} {
		if err := os.Symlink(to, filepath.Join(work, name)); err != nil {
			t.Fatal(err)
		}
	}
	var saved string
	got := ask(t, work, &saved,
		`{"name":"read_file","arguments":{"path":"src/a.go","from_line":2,"lines":1}}`,
		`{"name":"search","arguments":{"pattern":"need(le"}}`,
		`{"name":"search","arguments":{"pattern":"need.e"}}`,
		`{"name":"list_files"}`,
		`{"name":"report","arguments":{"findings":[]}}`,
		`{"name":"report","arguments":{"findings":null}}`,
	)
	for i, want := range []string{`2\ttwo needle\n"`, "Nothing found", "src/a.go:2: two needle", "changes.txt (3 bytes)", `"isError":false`, `"isError":true`} {
		if !strings.Contains(got[i], want) {
			t.Errorf("%d: %s", i, got[i])
		}
	}
	if saved != "[]" {
		t.Errorf("saved %q", saved)
	}
	var calls []string
	for _, name := range []string{"../secret", "/../secret", top + "/secret", "/etc/passwd", "out", "up", "all/etc/passwd", "src", "", "src/../../secret", "/proc/self/environ"} {
		calls = append(calls, fmt.Sprintf(`{"name":"read_file","arguments":{"path":%q}}`, name))
	}
	calls = append(calls, `{"name":"search","arguments":{"pattern":"HIDDEN","folder":"all"}}`, `{"name":"search","arguments":{"pattern":"HIDDEN"}}`, `{"name":"write_file","arguments":{"path":"x"}}`)
	for i, answer := range ask(t, work, &saved, calls...) {
		if strings.Contains(answer, "HIDDEN") || strings.Contains(answer, "root:") || !strings.Contains(answer, `"isError":true`) && !strings.Contains(answer, "Nothing found") {
			t.Errorf("%s: %s", calls[i], answer)
		}
	}
}

func TestLimitStillLetsItReport(t *testing.T) {
	calls := make([]string, maxCalls+1, maxCalls+2)
	for i := range calls {
		calls[i] = `{"name":"list_files","arguments":{}}`
	}
	var saved string
	got := ask(t, t.TempDir(), &saved, append(calls, `{"name":"report","arguments":{"findings":[{"file":"a"}]}}`)...)
	if !strings.Contains(got[maxCalls], "limit") || strings.Contains(got[maxCalls-1], "limit") || saved == "" {
		t.Error(got[maxCalls], saved)
	}
}

func TestHandshake(t *testing.T) {
	var out bytes.Buffer
	in := `{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"protocolVersion":"2025-06-18"}}
{"jsonrpc":"2.0","method":"notifications/initialized"}
not json
{"jsonrpc":"2.0","id":"x","method":"tools/list"}
{"jsonrpc":"2.0","id":3,"method":"resources/list"}
`
	if err := Serve(strings.NewReader(in), &out, t.TempDir(), Meter(t.TempDir()), nil); err != nil {
		t.Fatal(err)
	}
	if n := strings.Count(out.String(), "\n"); n != 3 || !strings.Contains(out.String(), `"protocolVersion":"2025-06-18"`) || !strings.Contains(out.String(), "-32601") {
		t.Error(out.String())
	}
}

// A hostile project makes the model go on, also with a new process after a line that is too long.
func TestTheLimitCountsForAllProcesses(t *testing.T) {
	meter, over := Meter(filepath.Join(t.TempDir(), "meter")), make(chan struct{})
	stop, err := meter.Watch(func() { close(over) })
	if err != nil {
		t.Fatal(err)
	}
	defer stop()
	saved := 0
	call := func(name string) string {
		var out bytes.Buffer
		in := fmt.Sprintf(`{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"name":%q,"arguments":{"findings":[]}}}`, name)
		if err := Serve(strings.NewReader(in), &out, t.TempDir(), meter, func(json.RawMessage) error { saved++; return nil }); err != nil {
			t.Fatal(err)
		}
		return out.String()
	}
	long := strings.Repeat("x", maxRequest+1)
	for range maxCalls - 1 {
		if Serve(strings.NewReader(long), io.Discard, t.TempDir(), meter, nil) == nil {
			t.Fatal("a line without end was read")
		}
	}
	if got := call("list_files"); strings.Contains(got, "limit") {
		t.Error("refused too early:", got)
	}
	for i := range patience {
		if got := call([]string{"list_files", "nothing"}[i%2]); !strings.Contains(got, "limit") {
			t.Error(i, got)
		}
	}
	select {
	case <-over:
		t.Error("ended while it could still report")
	default:
	}
	if call("report"); saved != 0 {
		t.Error("the function report has no end")
	}
	select {
	case <-over:
	case <-time.After(5 * time.Second):
		t.Fatal("nobody is told")
	}
	call("list_files") // rings again, and nobody listens
}

func TestTheLimitCountsWhatWasGiven(t *testing.T) {
	meter, folder := Meter(t.TempDir()), t.TempDir()
	if err := os.WriteFile(filepath.Join(folder, "big"), []byte(strings.Repeat("0123456789\n", 10_000)), 0o600); err != nil {
		t.Fatal(err)
	}
	in := strings.Repeat(`{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"name":"read_file","arguments":{"path":"big"}}}`+"\n", 100)
	var out bytes.Buffer
	if err := Serve(strings.NewReader(in), &out, folder, meter, nil); err != nil {
		t.Fatal(err)
	}
	if n := out.Len(); n < maxOutput || n > maxOutput*3/2 || !strings.Contains(out.String(), "limit") {
		t.Errorf("%d bytes", n)
	}
}

// A project is no copy that somebody cleaned: what a review leaves out doesn't exist here.
func TestClosedFoldersDontEndTheSearch(t *testing.T) {
	folder, saved := t.TempDir(), ""
	if err := errors.Join(os.Mkdir(filepath.Join(folder, "cache"), 0), os.WriteFile(filepath.Join(folder, "shop.py"), []byte("NEEDLE\n"), 0o600)); err != nil {
		t.Fatal(err)
	}
	got := ask(t, folder, &saved, `{"name":"search","arguments":{"pattern":"NEEDLE"}}`, `{"name":"list_files"}`, `{"name":"list_files","arguments":{"folder":"none"}}`)
	for i, want := range []string{"shop.py:1", "shop.py (7 bytes)", `"isError":true`} {
		if !strings.Contains(got[i], want) {
			t.Errorf("%d: %s", i, got[i])
		}
	}
}

func TestProjectHidesSecrets(t *testing.T) {
	folder := t.TempDir()
	for _, name := range []string{"shop.py", ".env", "sub/.env.local", ".claude/settings.json", "id_rsa", "node_modules/a/index.js", ".git/config", ".git/refs/heads/secret-name"} {
		if err := os.MkdirAll(filepath.Dir(filepath.Join(folder, name)), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(folder, name), []byte("NEEDLE\n"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	for name, to := range map[string]string{"harmless.txt": ".env", "settings": ".claude", "again.py": "shop.py", "vcs": ".git", "same": "sub", "here": "."} {
		if err := os.Symlink(to, filepath.Join(folder, name)); err != nil {
			t.Fatal(err)
		}
	}
	if err := unix.Mkfifo(filepath.Join(folder, "pipe.txt"), 0o600); err != nil {
		t.Fatal(err)
	}
	call := func(name, with string) string {
		var out bytes.Buffer
		in := fmt.Sprintf(`{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"name":%q,"arguments":%s}}`, name, with)
		if err := ServeProject(strings.NewReader(in), &out, folder, Meter(t.TempDir())); err != nil {
			t.Fatal(err)
		}
		return out.String()
	}
	for _, name := range []string{".env", "./.env", "sub/../.env", "sub/.env.local", ".claude/settings.json", "settings/settings.json", "harmless.txt", "id_rsa", "pipe.txt"} {
		if got := call("read_file", fmt.Sprintf(`{"path":%q}`, name)); strings.Contains(got, "NEEDLE") || !strings.Contains(got, `"isError":true`) {
			t.Errorf("%s: %s", name, got)
		}
	}
	for _, name := range []string{"shop.py", "again.py"} {
		if got := call("read_file", fmt.Sprintf(`{"path":%q}`, name)); !strings.Contains(got, "NEEDLE") {
			t.Errorf("%s: %s", name, got)
		}
	}
	if got := call("search", `{"pattern":"NEEDLE"}`); strings.Count(got, "NEEDLE") != 1 || !strings.Contains(got, "shop.py:1") {
		t.Error(got)
	}
	if got := call("list_files", `{}`); strings.Contains(got, "env") || strings.Contains(got, "rsa") || strings.Contains(got, "node_modules") || strings.Contains(got, "settings.json") {
		t.Error(got)
	}
	if got := call("search", `{"pattern":"NEEDLE","folder":".claude"}`); strings.Contains(got, "NEEDLE\"") || strings.Contains(got, "settings.json") {
		t.Error(got)
	}
	for _, name := range []string{"vcs", "./vcs/", "vcs/refs", "sub/../vcs", "settings", ".git", "here/.git", "here/vcs", "missing"} {
		for _, with := range []string{`{"folder":%q}`, `{"folder":%q,"pattern":"NEEDLE"}`} {
			function := map[bool]string{true: "search", false: "list_files"}[strings.Contains(with, "pattern")]
			if got := call(function, fmt.Sprintf(with, name)); !strings.Contains(got, `"isError":true`) || strings.Contains(got, "config") || strings.Contains(got, "secret-name") || strings.Contains(got, "NEEDLE") {
				t.Errorf("%s of %s: %s", function, name, got)
			}
		}
	}
	for _, name := range []string{"sub", "same", "here", "."} {
		if got := call("list_files", fmt.Sprintf(`{"folder":%q}`, name)); strings.Contains(got, `"isError":true`) || strings.Contains(got, "env") || strings.Contains(got, "config") {
			t.Errorf("%s: %s", name, got)
		}
	}
	if got := call("report", `{"findings":[]}`); !strings.Contains(got, "no such function") {
		t.Error(got)
	}
}
