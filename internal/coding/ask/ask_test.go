package ask

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"
	"unicode/utf8"

	"golang.org/x/sys/unix"

	"bulwarkcp/internal/coding"
)

func newRoom(t *testing.T, files map[string]string) Room {
	t.Helper()
	r := Room{t.TempDir()}
	for _, dir := range []string{"home", "work/shop"} {
		if err := os.MkdirAll(filepath.Join(r.dir, dir), 0o700); err != nil {
			t.Fatal(err)
		}
	}
	for name, text := range files {
		file := filepath.Join(r.dir, name)
		if err := errors.Join(os.MkdirAll(filepath.Dir(file), 0o700), os.WriteFile(file, []byte(text), 0o600)); err != nil {
			t.Fatal(err)
		}
	}
	return r
}

func link(t *testing.T, to, name string) {
	t.Helper()
	if err := os.Symlink(to, name); err != nil {
		t.Fatal(err)
	}
}

const list = `[{"name":"review","tool":"codex","when":"Before a merge"},{"name":"old","tool":"cursor","when":"x"}]`

// Each answer tells an agent what to do next, and nothing starts.
func TestWhatAnAgentIsTold(t *testing.T) {
	r := newRoom(t, map[string]string{ListName: list})
	t.Chdir(r.dir + "/work/shop")
	for want, c := range map[string]struct {
		args []string
		in   string
	}{
		"There is no helper of this name. You can ask:\nreview (Codex): Before a merge": {[]string{"Review"}, "q"},
		"no helper of this name": {[]string{"--help"}, "q"},
		"Give only the name":     {[]string{"review", "why?"}, "q"},
		"cursor can't be asked":  {[]string{"old"}, "q"},
		"Codex isn't installed":  {[]string{"review"}, "q"},
	} {
		var out bytes.Buffer
		if err := Run(t.Context(), r, c.args, strings.NewReader(c.in), &out); err == nil || !strings.Contains(err.Error(), want) || out.Len() != 0 {
			t.Errorf("%v: %v, %s", c.args, err, &out)
		}
	}
	var out bytes.Buffer
	if err := Run(t.Context(), r, nil, nil, &out); err != nil || !strings.Contains(out.String(), "review (Codex): Before a merge\n") {
		t.Errorf("%v %s", err, &out)
	}
	if err := Run(t.Context(), newRoom(t, nil), nil, nil, &out); err == nil || !strings.Contains(err.Error(), "No agent is set up") {
		t.Error(err)
	}
	t.Setenv(helperMarker, "1")
	if err := Run(t.Context(), r, []string{"review"}, strings.NewReader("q"), &out); err == nil || !strings.Contains(err.Error(), "can't ask on") {
		t.Error("a helper asks on:", err)
	}
}

func TestOnlyProjectsOfThisWorkspace(t *testing.T) {
	r := newRoom(t, map[string]string{"home/secret": "x"})
	link(t, r.dir+"/home", r.dir+"/work/home")
	link(t, "shop", r.dir+"/work/alias")
	for _, bad := range []string{"", ".", "/", r.dir, r.dir + "/work", r.dir + "/work/", r.dir + "/work/home", r.dir + "/work/shop/../../home", r.dir + "/worker", r.dir + "/work/missing"} {
		if got, err := r.project(bad); err == nil {
			t.Errorf("%q became %q", bad, got)
		}
	}
	for _, good := range []string{"shop", "alias"} {
		if got, err := r.project(r.dir + "/work/" + good); err != nil || filepath.Base(got) != "shop" {
			t.Error(good, got, err)
		}
	}
	t.Setenv(folderVariable, r.dir+"/work/home")
	if err := Run(t.Context(), r, []string{filesMode}, strings.NewReader(""), io.Discard); err == nil {
		t.Error("the functions serve the home folder")
	}
}

func TestQuestions(t *testing.T) {
	for _, bad := range []string{"", " \n", "\xff\xfe", strings.Repeat("x", maxQuestion+1)} {
		if _, err := readQuestion(strings.NewReader(bad)); err == nil {
			t.Errorf("%.20q was taken", bad)
		}
	}
	if got, err := readQuestion(strings.NewReader("$(id) `x`\n'")); err != nil || got != "$(id) `x`\n'" {
		t.Error(got, err)
	}
}

func TestOneAtATimeAndSoManyADay(t *testing.T) {
	r := newRoom(t, nil)
	now := time.Date(2026, 12, 31, 12, 0, 0, 0, time.Local)
	for i := range perDay {
		free, err := r.takeTurn(now)
		if err != nil {
			t.Fatal(i, err)
		}
		if i == 0 {
			if _, err := r.takeTurn(now); err == nil || !strings.Contains(err.Error(), "one is possible at a time") {
				t.Error(err)
			}
		}
		free()
	}
	if _, err := r.takeTurn(now); err == nil || !strings.Contains(err.Error(), "30 times today") {
		t.Error(err)
	}
	free, err := r.takeTurn(now.AddDate(0, 0, 1))
	if err != nil {
		t.Fatal("the next day:", err)
	}
	free()

	file := r.home() + "/.consoles/asked"
	for name, put := range map[string]func() error{
		"pipe": func() error { return unix.Mkfifo(file, 0o600) },
		"link": func() error { return os.Symlink(r.dir+"/elsewhere", file) },
	} {
		if err := errors.Join(os.Remove(file), put()); err != nil {
			t.Fatal(err)
		}
		if _, err := r.takeTurn(now); err == nil {
			t.Error("counted in a", name)
		}
	}
	if _, err := os.Lstat(r.dir + "/elsewhere"); err == nil {
		t.Error("a link was followed")
	}
}

func TestOnlyTheKeyOfTheTool(t *testing.T) {
	r := newRoom(t, map[string]string{
		"home/.variables/GEMINI_API_KEY": "g\n", "home/.variables/DEEPSEEK_API_KEY": "d", "home/.variables/SHOP_PASSWORD": "p", "home/.variables/LD_PRELOAD": "x",
		"home/.variables/MISTRAL_API_KEY": "a\x00b", "home/.variables/OPENAI_API_KEY": strings.Repeat("x", maxVariable+1), "home/other": "secret",
	})
	link(t, "../other", r.home()+"/.variables/ANTHROPIC_API_KEY")
	for tool, want := range map[string][]string{
		"antigravity": {"GEMINI_API_KEY=g"}, "pi": {"DEEPSEEK_API_KEY=d", "GEMINI_API_KEY=g"}, "codex": nil, "claude-code": nil, "mistral-vibe": nil,
	} {
		if got := r.variables(tool); !slices.Equal(got, want) {
			t.Errorf("%s gets %q", tool, got)
		}
	}
}

// Others on the server can read arguments. None starts in the project, and each gets the functions and nothing else.
func TestCommandsOfTheTools(t *testing.T) {
	for _, tool := range coding.Tools {
		make, ok := commands[tool.ID]
		if ok != tool.Helper {
			t.Errorf("%s: can be asked is %v, but there is a command: %v", tool.ID, tool.Helper, ok)
		}
		if !ok {
			continue
		}
		c := make(run{home: "/h", folder: "/w/a \"b", scratch: "/tmp/s", model: "deepseek/x:free", question: "THE-QUESTION \"\n", session: "ses_x"})
		in, err := io.ReadAll(c.Stdin)
		if err != nil || !strings.Contains(string(in), "THE-QUESTION") {
			t.Errorf("%s doesn't get the question: %s", tool.ID, in)
		}
		args := strings.Join(c.Args, "\n")
		if strings.Contains(args, "THE-QUESTION") || !slices.Contains(c.Args, "deepseek/x:free") && tool.ID != "mistral-vibe" && tool.ID != "codex" {
			t.Errorf("%s: %s", tool.ID, args)
		}
		if c.Dir != emptyFolder && c.Dir != pluginFolder {
			t.Errorf("%s starts in %q", tool.ID, c.Dir)
		}
		for _, one := range c.Args {
			if strings.HasPrefix(one, "--dangerously") || one == "--continue" || one == "--auto" {
				t.Error(tool.ID, one)
			}
		}
	}
}

func TestReasons(t *testing.T) {
	for said, want := range map[string]string{
		"Not logged in · Please run /login": "isn't signed in",
		"modelProvider is set to \"gemini\", but the GEMINI_API_KEY environment variable is not set": "isn't signed in",
		"Error: Missing MISTRAL_API_KEY environment variable for mistral provider":                   "isn't signed in",
		"ERROR: exceeded retry limit, last status: 429 Too Many Requests":                            "nothing left",
		"You've hit your usage limit · Please run /login":                                            "nothing left",
		"boom\x1b[31m": "gave no answer. Go on without it.\nboom",
	} {
		if got := explain("codex", said).Error(); !strings.Contains(got, want) || strings.Contains(got, "\x1b") {
			t.Errorf("%q: %q", said, got)
		}
	}
	if got := explain("pi", strings.Repeat("ü", 5000)).Error(); len(got) > 900 {
		t.Errorf("%d bytes", len(got))
	}
}

func TestAnswers(t *testing.T) {
	const events = `{"event":"init","conversation_id":"6b8437cc-c32f-4775-8509-fbda74e75a36"}
{"event":"step_update","step_update":{"text_delta":"half"}}
{"event":"result","result":{"status":"%s","response":"whole","error":"%s"}}
`
	if text, _ := antigravityAnswer(fmt.Sprintf(events, "SUCCESS", ""), ""); text != "whole" {
		t.Error(text)
	}
	if text, reason := antigravityAnswer(fmt.Sprintf(events, "ERROR", "401"), "stderr"); text != "" || reason != "stderr\n401" {
		t.Error(text, reason)
	}
	if got := plain(strings.Repeat("ü", maxAnswer) + "\x1b[2J"); len(got) > maxAnswer+100 || !strings.Contains(got, "cut here") {
		t.Errorf("%d bytes", len(got))
	}
	if got := plain(" a\x1b]0;x\x07b\xff \n"); strings.ContainsAny(got, "\x1b\x07") || !utf8.ValidString(got) {
		t.Errorf("%q", got)
	}
	if c, needed := forget("antigravity", run{}, fmt.Sprintf(events, "", "")); !needed || c.Args[3] != "6b8437cc-c32f-4775-8509-fbda74e75a36" {
		t.Error(c.Args)
	}
	if _, needed := forget("antigravity", run{}, `{"conversation_id":"--all"}`); needed {
		t.Error("an option as the name of a conversation")
	}
}
