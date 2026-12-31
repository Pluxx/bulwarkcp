package reviewtools

import (
	"bytes"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func ask(t *testing.T, folder string, saved *string, calls ...string) (out []string) {
	t.Helper()
	var in, said bytes.Buffer
	for i, c := range calls {
		fmt.Fprintf(&in, `{"jsonrpc":"2.0","id":%d,"method":"tools/call","params":%s}`+"\n", i, c)
	}
	if err := Serve(&in, &said, folder, func(f json.RawMessage) error { *saved = string(f); return nil }); err != nil {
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
	if err := Serve(strings.NewReader(in), &out, t.TempDir(), nil); err != nil {
		t.Fatal(err)
	}
	if n := strings.Count(out.String(), "\n"); n != 3 || !strings.Contains(out.String(), `"protocolVersion":"2025-06-18"`) || !strings.Contains(out.String(), "-32601") {
		t.Error(out.String())
	}
}
