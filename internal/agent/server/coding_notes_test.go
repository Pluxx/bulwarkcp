package server

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"

	"bulwarkcp/internal/agent/ops"
)

func notesOf(home string, id int64, now time.Time) (int64, []ops.CodingUsage) {
	c := ops.CodingConsole{ID: id}
	readNotes(home, &c, now)
	return c.WaitingAt, c.Usage
}

func TestNotesOfTools(t *testing.T) {
	home := t.TempDir()
	now := time.Now()
	put := func(name, text string) {
		t.Helper()
		if err := os.MkdirAll(filepath.Dir(home+"/"+name), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(home+"/"+name, []byte(text), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	if at, usage := notesOf(home, 3, now); at != 0 || len(usage) != 0 {
		t.Errorf("%d %v", at, usage)
	}
	put(".consoles/3.waiting", "")
	later := now.Add(time.Hour)
	if err := os.Chtimes(home+"/.consoles/3.waiting", later, later); err != nil {
		t.Fatal(err)
	}
	put(".consoles/3.usage", fmt.Sprintf(`{"cwd":"/x","rate_limits":{"five_hour":{"used_percentage":23.5,"resets_at":%d},"seven_day":{"used_percentage":41.2,"resets_at":%d}}}`, now.Unix()-1, now.Unix()+500))
	limits := `{"type":"event_msg","payload":{"type":"token_count","rate_limits":{"primary":{"used_percent":%d,"window_minutes":300,"resets_at":%d},"secondary":null}}}` + "\n"
	put(".codex/sessions/2026/12/29/rollout-a.jsonl", fmt.Sprintf(limits, 10, now.Unix()+100)+fmt.Sprintf(limits, 12, now.Unix()+100)+"{\"type\":\"other\"}\n")
	at, usage := notesOf(home, 3, now)
	if at != now.Unix() {
		t.Errorf("a time in the future counts: %d", at)
	}
	if got := fmt.Sprintf("%+v", usage); got != fmt.Sprintf("[{Tool:claude-code Name: Minutes:10080 Percent:41 ResetsAt:%d} {Tool:codex Name: Minutes:300 Percent:12 ResetsAt:%d}]", now.Unix()+500, now.Unix()+100) {
		t.Error(got)
	}
}

func TestNotesThatAreTraps(t *testing.T) {
	home := t.TempDir()
	if err := os.Mkdir(home+"/.consoles", 0o700); err != nil {
		t.Fatal(err)
	}
	outside := filepath.Join(t.TempDir(), "usage")
	if err := os.WriteFile(outside, []byte(`{"rate_limits":{"five_hour":{"used_percentage":1,"resets_at":99999999999}}}`), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(outside, home+"/.consoles/1.usage"); err != nil {
		t.Fatal(err)
	}
	if err := syscall.Mkfifo(home+"/.consoles/2.usage", 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(home+"/.consoles/0.usage", []byte(`{"rate_limits":{"five_hour":{"used_percentage":1,"resets_at":1000000000000000}}}`), 0o600); err != nil {
		t.Fatal(err) // no browser can show that date
	}
	for id := range int64(3) {
		if _, usage := notesOf(home, id, time.Now()); len(usage) != 0 {
			t.Errorf("%d: %v", id, usage)
		}
	}
}

func TestQuotasOfAntigravity(t *testing.T) {
	now := time.Date(2026, 7, 1, 0, 0, 0, 0, time.UTC)
	got := antigravityUsage([]byte(`{"quota":{"gemini-weekly":{"remaining_fraction":0.75,"reset_time":"2026-07-06T07:50:32Z"},"off":{"remaining_fraction":0.5,"reset_time":"2026-07-06T07:50:32Z","disabled":true},"counted":{"remaining_amount":3},"<b>":{"remaining_fraction":0.5,"reset_time":"2026-07-06T07:50:32Z"}}}`), now)
	if len(got) != 1 || got[0].Name != "gemini-weekly" || got[0].Percent != 25 || got[0].ResetsAt != 1783324232 {
		t.Errorf("%+v", got)
	}
}

func TestManifestOfATool(t *testing.T) {
	const files = "https://storage.example/cli/"
	sum := strings.Repeat("ab", 64)
	for text, good := range map[string]bool{
		`{"version":"1.6.5","url":"` + files + `a.tar.gz","sha512":"` + sum + `"}`:         true,
		`{"version":"1.6.5","url":"https://evil.example/a.tar.gz","sha512":"` + sum + `"}`: false,
		`{"version":"../../x","url":"` + files + `a.tar.gz","sha512":"` + sum + `"}`:       false,
		`{"version":"1.6.5","url":"` + files + `a.tar.gz","sha512":""}`:                    false,
	} {
		if _, _, _, err := toolManifest([]byte(text), files); (err == nil) != good {
			t.Errorf("%s: %v", text, err)
		}
	}
}

func TestFullFoldersAreNotReadWhole(t *testing.T) {
	home := t.TempDir()
	day := home + "/.codex/sessions/2026/12/29"
	if err := os.MkdirAll(day, 0o700); err != nil {
		t.Fatal(err)
	}
	for i := range 3 * maxNames {
		if err := os.WriteFile(fmt.Sprintf("%s/%d", day, i), nil, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	for i := range 40 {
		if err := os.MkdirAll(fmt.Sprintf("%s/.codex/sessions/2025/%02d/01", home, i), 0o700); err != nil {
			t.Fatal(err)
		}
	}
	root, err := os.OpenRoot(home)
	if err != nil {
		t.Fatal(err)
	}
	defer root.Close()
	if n := len(someNames(root, ".codex/sessions/2026/12/29")); n != maxNames {
		t.Error(n)
	}
	if days := lastDays(root); len(days) != codexDays || days[0] != ".codex/sessions/2026/12/29" {
		t.Error(days)
	}
}

func TestScreenOfAConsole(t *testing.T) {
	home := t.TempDir()
	if _, ok := readScreen(home, 1); ok {
		t.Error("a screen out of nothing")
	}
	if err := os.Mkdir(home+"/.consoles", 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(home+"/.consoles/1.screen", []byte("\x1b[31mred\x1b[0m\a\x00\n\xffnext"), 0o600); err != nil {
		t.Fatal(err)
	}
	if got, ok := readScreen(home, 1); !ok || got.Text != "\x1b[31mred\x1b[0m\nnext" || got.At == 0 {
		t.Errorf("%+v", got)
	}
	if err := os.Symlink("/etc/passwd", home+"/.consoles/2.screen"); err != nil {
		t.Fatal(err)
	}
	if got, ok := readScreen(home, 2); ok {
		t.Errorf("%+v", got)
	}
}
