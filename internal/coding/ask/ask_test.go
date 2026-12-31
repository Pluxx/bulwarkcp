package ask

import (
	"bytes"
	"errors"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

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
	for h, want := range map[Helper][]string{
		{Tool: "antigravity"}: {"GEMINI_API_KEY=g"}, {Tool: "codex"}: nil, {Tool: "claude-code"}: nil, {Tool: "mistral-vibe"}: nil,
		{Tool: "pi", Model: "google/gemini"}: {"GEMINI_API_KEY=g"}, {Tool: "pi", Model: "deepseek/x"}: {"DEEPSEEK_API_KEY=d"}, {Tool: "opencode", Model: "deepseek/a/b"}: {"DEEPSEEK_API_KEY=d"},
		{Tool: "pi", Model: "xai/x"}: nil, {Tool: "pi"}: nil, {Tool: "opencode", Model: ".*/x"}: nil,
	} {
		if got := r.variables(h); !slices.Equal(got, want) {
			t.Errorf("%v gets %q", h, got)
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
		if got := explain(Helper{Tool: "codex"}, false, said).Error(); !strings.Contains(got, want) || strings.Contains(got, "\x1b") {
			t.Errorf("%q: %q", said, got)
		}
	}
	if got := explain(Helper{Tool: "pi"}, false, strings.Repeat("ü", 5000)).Error(); len(got) > 900 {
		t.Errorf("%d bytes", len(got))
	}
	deepseek := Helper{Tool: "pi", Model: "deepseek/x"}
	if got := explain(deepseek, false, "No API key found for deepseek").Error(); !strings.Contains(got, "no sign-in for deepseek") || !strings.Contains(got, "DEEPSEEK_API_KEY") {
		t.Error(got)
	}
	if got := explain(deepseek, true, "401").Error(); strings.Contains(got, "save the variable") {
		t.Error("the key is there:", got)
	}
}

// said gives the output of a tool in small pieces, as a pipe does.
func said(t *testing.T, tool, text string) (o output, ended bool) {
	t.Helper()
	o = output{tool: tool, enough: func() { ended = true }}
	to := o.writer()
	for part := range slices.Chunk([]byte(text), 7) {
		if _, err := to.Write(part); err != nil {
			t.Fatal(err)
		}
	}
	return o, ended
}

func TestAnswers(t *testing.T) {
	const agy = `{"event":"step_update","step_update":{"text_delta":"half"}}` + "\n"
	for _, c := range []struct{ tool, text, answer, problem string }{
		{"claude-code", "whole\n", "whole\n", ""},
		{"codex", `{"type":"item.completed","item":{"type":"agent_message","text":"half"}}` + "\nnoise\n" + `{"type":"error","message":"Reconnecting"}` + "\n" + `{"type":"item.completed","item":{"type":"agent_message","text":"whole"}}` + "\n" + `{"type":"turn.completed"}` + "\n", "whole", ""},
		{"codex", `{"type":"turn.failed","error":{"message":"401"}}` + "\n", "", "401"},
		{"pi", `{"type":"message_end","message":{"role":"user","content":[{"type":"text","text":"question"}]}}` + "\n" + `{"type":"message_end","message":{"role":"assistant","content":[{"type":"thinking","thinking":"x"},{"type":"text","text":"whole"}]}}` + "\n", "whole", ""},
		{"pi", `{"type":"message_end","message":{"role":"assistant","content":[],"stopReason":"error","errorMessage":"401"}}` + "\n", "", "401"},
		{"antigravity", agy + `{"event":"result","result":{"status":"SUCCESS","response":"whole"}}` + "\n", "whole", ""},
		{"antigravity", agy + `{"event":"result","result":{"status":"ERROR","response":"whole","error":"401"}}` + "\n", "", "error: 401"},
	} {
		o, _ := said(t, c.tool, c.text)
		if o.answer() != c.answer || o.problem != c.problem {
			t.Errorf("%s: %q, %q", c.tool, o.answer(), o.problem)
		}
	}
	if got := plain(strings.Repeat("ü", maxAnswer) + "\x1b[2J"); len(got) > maxAnswer+100 || !strings.Contains(got, "cut here") {
		t.Errorf("%d bytes", len(got))
	}
	if got := plain(" a\x1b\x07\xff\U000E0041\u200b\u00ad\u202e\ufe0f\n\tb \n"); got != "a\n\tb" {
		t.Errorf("%q", got)
	}
}

func TestNoToolAsksItsModelForever(t *testing.T) {
	for tool, round := range map[string]string{
		"codex":       `{"type":"item.completed","item":{"type":"tool_call"}}`,
		"pi":          `{"type":"message_end","message":{"role":"assistant"}}`,
		"antigravity": `{"event":"step_update","step_update":{"state":"DONE","step_type":"agent_response"}}`,
	} {
		most := coding.MostRounds(tool)
		if _, ended := said(t, tool, strings.Repeat(round+"\n", most)); ended {
			t.Error(tool, "ends too early")
		}
		if _, ended := said(t, tool, strings.Repeat(round+"\n", most+1)); !ended {
			t.Error(tool, "goes on")
		}
	}
}

// Whatever the asking agent can write to must not hold settings of the asked one.
func TestScratchIsInTheHomeFolder(t *testing.T) {
	planted := t.TempDir()
	t.Setenv("TMPDIR", planted)
	r := newRoom(t, map[string]string{"home/.consoles/ask-1/opencode/opencode.json": "{}", "home/.consoles/asked": "1"})
	dir, err := r.scratch()
	if err != nil || filepath.Dir(dir) != r.home()+"/.consoles" {
		t.Fatal(dir, err)
	}
	if left, _ := filepath.Glob(r.own("*")); !slices.Equal(left, []string{dir, r.own("asked")}) {
		t.Error("there is", left)
	}
	if info, err := os.Stat(dir); err != nil || info.Mode().Perm() != 0o700 {
		t.Error(info, err)
	}
	for tool, command := range commands {
		c := command(run{home: r.home(), folder: "/w", scratch: dir, session: "ses_x"})
		if text := strings.Join(slices.Concat(c.Args, c.Env, []string{c.Dir}), "\n"); strings.Contains(text, planted) {
			t.Error(tool, text)
		}
		if tool == "opencode" && !slices.Contains(c.Env, "XDG_CONFIG_HOME="+configFolder) {
			t.Error("OpenCode takes settings from a folder that isn't root's:", c.Env)
		}
	}
	if err := errors.Join(os.RemoveAll(r.own("")), os.Symlink(planted, r.home()+"/.consoles")); err != nil {
		t.Fatal(err)
	}
	if dir, err := r.scratch(); err == nil {
		t.Error("a link was followed to", dir)
	}
}

func TestAntigravitySeesOnlyItsSignIn(t *testing.T) {
	r := newRoom(t, map[string]string{
		"home/.gemini/config/mcp_config.json": "{}", "home/.gemini/GEMINI.md": "x",
		"home/" + antigravityFolder + "/antigravity-oauth-token": "right", "home/" + antigravityFolder + "/mcp_config.json": "{}", "home/" + antigravityFolder + "/plugins/a/plugin.json": "{}",
	})
	with := run{home: r.home(), scratch: t.TempDir()}
	if err := with.antigravityHome(); err != nil {
		t.Fatal(err)
	}
	var found []string
	for _, pattern := range []string{"/.*/*", "/" + antigravityFolder + "/*"} {
		files, _ := filepath.Glob(with.scratch + pattern)
		found = append(found, files...)
	}
	own := with.scratch + "/" + antigravityFolder
	if !slices.Equal(found, []string{own, own + "/antigravity-oauth-token"}) {
		t.Error(found)
	}
	if got, err := os.ReadFile(own + "/antigravity-oauth-token"); err != nil || string(got) != "right" {
		t.Error(string(got), err)
	}
	if info, err := os.Lstat(own); err != nil || !info.IsDir() {
		t.Error("the whole folder is a link", err)
	}
	if c := antigravity(with); !slices.Contains(c.Env, "HOME="+with.scratch) {
		t.Error(c.Env)
	}
}

// Antigravity goes on if it gets no clear answer, so every wrong question has to get one.
func TestGate(t *testing.T) {
	for question, want := range map[string]string{
		`{"toolCall":{"name":"call_mcp_tool","args":{"ServerName":"bcp-project_bcp_project","ToolName":"search"}}}`: "allow",
		`{"toolCall":{"name":"call_mcp_tool","args":{"ServerName":"other"}}}`:                                       "deny",
		`{"toolCall":{"name":"invoke_subagent","args":{"ServerName":"bcp-project_bcp_project"}}}`:                   "deny",
		`{"toolCall":{"name":"search_web","args":[]}}`:                                                              "deny",
		`{}`: "deny", ``: "deny", `x`: "deny",
	} {
		var out bytes.Buffer
		if err := Run(t.Context(), Room{}, []string{gateMode}, strings.NewReader(question), &out); err != nil || !strings.HasPrefix(out.String(), `{"decision":"`+want+`"`) {
			t.Errorf("%s: %s %v", question, &out, err)
		}
	}
}

// The names stand in files of the package, too.
func TestFilesOfThePackage(t *testing.T) {
	const folder = "../../../packaging/coding/ask/"
	for name, words := range map[string][]string{
		"pi.js": {"'" + Program + "', ['" + filesMode + "']", "`" + server + "_"},
		"antigravity/.agents/plugins/bcp-project/mcp_config.json": {`"` + Program + `"`, `["` + filesMode + `"]`, `"` + server + `"`},
		"antigravity/.agents/plugins/bcp-project/hooks.json":      {`"` + Program + " " + gateMode + `"`, `"matcher": "*"`},
	} {
		text, err := os.ReadFile(folder + name)
		if err != nil {
			t.Fatal(err)
		}
		for _, word := range words {
			if !strings.Contains(string(text), word) {
				t.Errorf("%s has no %s", name, word)
			}
		}
	}
}
