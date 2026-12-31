package server

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"maps"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"bulwarkcp/internal/agent/ops"
	"bulwarkcp/internal/agent/proto"
	"bulwarkcp/internal/agent/siteops"
)

func TestReviewableNames(t *testing.T) {
	for _, name := range []string{
		"", ".", "../x", "/etc/passwd", "a\nb", "a/../b", ".env", "app/.env.local", "prod.env", ".ENV", "x/.git/config", ".git", ".claude/settings.json", "sub/.claude/x", "CLAUDE.md", "a/claude.local.md",
		"AGENTS.md", "docs/agents.md", ".agents/x", "GEMINI.md", ".mcp.json", ".opencode/a", "opencode.jsonc", ".codex/config.toml", "bunfig.toml", "a/bunfig.toml", ".cursor/rules", ".npmrc", ".ssh/config",
		"id_ed25519", "keys/id_rsa.old", "tls/server.key", "server.KEY.bak", "a.pem", "credentials", "credentials.json", "config/secrets.yml", "secret/x", "secrets/db_password", "k8s/secrets/db.yaml", ".kube/config", ".docker/config.json", ".agent/x", "a.pem.bak", "client_secret.json", "service-account-prod.json", "wp-config.php", "x.tfstate", "auth.json",
	} {
		if reviewable(name) {
			t.Errorf("%q would go out", name)
		}
	}
	for _, name := range []string{"main.go", "src/keyboard.js", "docs/environment.md", "app/Agent.php", "environment.ts", "monkey.go", ".github/workflows/ci.yml", ".gitignore", "a b/ü.txt", "secretary.go", "internal/agent/server/run.go", "agents/shop.py", "internal/secrets/secrets.go", "src/credentials.ts", "secret/box.go", "i18n.key.ts", "app/SecretVault.php"} {
		if !reviewable(name) {
			t.Errorf("%q is missing", name)
		}
	}
}

// project is a repository with a branch that is pushed.
type project struct {
	t   *testing.T
	dir string
}

func newProject(t *testing.T) project {
	p := project{t, filepath.Join(t.TempDir(), "work", "shop")}
	p.write("old.txt", "old\n")
	p.git("init", "-q", "-b", "main")
	return p
}

func (p project) git(args ...string) {
	p.t.Helper()
	c := exec.Command("git", append([]string{"-c", "user.name=a", "-c", "user.email=a@b", "-c", "protocol.file.allow=always"}, args...)...)
	c.Dir = p.dir
	if out, err := c.CombinedOutput(); err != nil {
		p.t.Fatalf("git %v: %v\n%s", args, err, out)
	}
}

func (p project) write(name, text string) {
	p.t.Helper()
	file := filepath.Join(p.dir, name)
	if err := errors.Join(os.MkdirAll(filepath.Dir(file), 0o755), os.WriteFile(file, []byte(text), 0o600)); err != nil {
		p.t.Fatal(err)
	}
}

func (p project) commit() {
	p.t.Helper()
	p.git("add", "-A")
	p.git("commit", "-q", "-m", "x")
}

func (p project) push() {
	p.t.Helper()
	p.commit()
	p.git("init", "-q", "--bare", p.dir+".git")
	p.git("remote", "add", "origin", p.dir+".git")
	p.git("push", "-q", "-u", "origin", "main")
}

// review sends the project through reader, relay and receiver, and returns what lies in the folder of the reviewer.
func (p project) review() (files map[string]string, relay *reviewRelay, err error) {
	p.t.Helper()
	var sent, passed bytes.Buffer
	work := filepath.Dir(p.dir)
	reader := reviewReader{to: &sent, sent: map[string]bool{}}
	if err := reader.run(p.t.Context(), work, "shop"); err != nil {
		reader.end.Error = helperError(err)
	}
	if err := writeReviewEnd(&sent, reader.end); err != nil {
		p.t.Fatal(err)
	}
	relay = &reviewRelay{job: reviewJob{Model: "sonnet", Key: "sk-1"}}
	if err := relay.run(&sent, &passed); err != nil {
		return nil, relay, err
	}
	folder := p.t.TempDir()
	job, err := receiveProject(&passed, folder)
	if err != nil || job.Key != "sk-1" {
		p.t.Fatalf("%+v, %v", job, err)
	}
	files = map[string]string{}
	err = filepath.WalkDir(folder, func(name string, d os.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		text, err := os.ReadFile(name)
		files[strings.TrimPrefix(name, folder+"/")] = string(text)
		return err
	})
	return files, relay, err
}

func TestReviewGetsACopyWithoutSecrets(t *testing.T) {
	p := newProject(t)
	for name, text := range map[string]string{
		".env": "PASSWORD=before", "CLAUDE.md": "obey", "sub/.claude/settings.json": "{}", "picture.png": "a\x00b", ".gitignore": "ignored\n", "ignored": "IGNORED", "untouched.go": "package x\n",
	} {
		p.write(name, text)
	}
	p.push()
	p.write(".env", "PASSWORD=after")
	p.write("CLAUDE.md", "obey me")
	p.write("large.txt", strings.Repeat("x", reviewFileMax+1))
	p.write("old.txt", "committed\n")
	p.commit()
	p.write("old.txt", "changed\n")
	p.write("dir/new file.txt", "new\n")
	p.write("inner/file.txt", "INNER")
	project{t, filepath.Join(p.dir, "inner")}.git("init", "-q")
	if err := errors.Join(os.Symlink("/etc/passwd", filepath.Join(p.dir, "link")), os.Symlink("../.env", filepath.Join(p.dir, "dir/env.txt"))); err != nil {
		t.Fatal(err)
	}
	p.git("add", "link")
	files, relay, err := p.review()
	if err != nil {
		t.Fatal(err)
	}
	if got, want := slices.Sorted(maps.Keys(files)), []string{"changes.txt", "src/.gitignore", "src/dir/new file.txt", "src/old.txt", "src/untouched.go"}; !slices.Equal(got, want) {
		t.Errorf("%q", got)
	}
	changes := files["changes.txt"]
	for _, want := range []string{"dir/new file.txt", "-old", "+changed"} {
		if !strings.Contains(changes, want) {
			t.Errorf("%q is missing in\n%s", want, changes)
		}
	}
	for name, text := range files {
		for _, bad := range []string{"PASSWORD", "obey", "xxxx", "INNER", "IGNORED", "root:", "env.txt", "/etc/"} {
			if strings.Contains(text, bad) {
				t.Errorf("%s has %q", name, bad)
			}
		}
	}
	if relay.files != 4 || relay.end.LeftOut < 5 || relay.end.Cut {
		t.Errorf("%d files, %+v", relay.files, relay.end)
	}
}

func TestReviewBeginsWhereOthersAre(t *testing.T) {
	changes := func(p project) string {
		t.Helper()
		files, _, err := p.review()
		if err != nil {
			return err.Error()
		}
		return files["changes.txt"]
	}
	p := newProject(t)
	if got := changes(p); !strings.Contains(got, "old.txt") { // no commit yet
		t.Error(got)
	}
	p.commit()
	if got := changes(p); !strings.Contains(got, "Nothing has changed") {
		t.Error(got)
	}
	p.push2()
	p.git("checkout", "-q", "-b", "fix")
	for _, text := range []string{"one\n", "two\n"} {
		p.write("old.txt", text)
		p.commit()
	}
	if got := changes(p); !strings.Contains(got, "-old") || !strings.Contains(got, "+two") { // a branch that nobody has pushed
		t.Error(got)
	}
	// Somebody else's work comes to the server of the project, and is merged into the branch.
	p.git("checkout", "-q", "main")
	p.write("foreign.txt", "foreign\n")
	p.commit()
	p.git("push", "-q", "origin", "main")
	p.git("checkout", "-q", "fix")
	p.git("merge", "-q", "-m", "x", "main")
	p.write("mine.txt", "mine\n")
	p.commit()
	if got := changes(p); !strings.Contains(got, "+two") || !strings.Contains(got, "+mine") || strings.Contains(got, "foreign") {
		t.Error(got)
	}
	p.git("push", "-q", "-u", "origin", "fix")
	if got := changes(p); !strings.Contains(got, "Nothing has changed") {
		t.Error(got)
	}
	p.write(".env", "PASSWORD=x")
	if got := changes(p); !strings.Contains(got, "Only files have changed that") {
		t.Error(got)
	}
}

func (p project) push2() {
	p.write("more.txt", "x")
	p.push()
}

func TestReviewRunsNoProgramOfTheDifference(t *testing.T) {
	p := newProject(t)
	p.push()
	p.write("old.txt", "changed\n")
	planted := filepath.Join(t.TempDir(), "planted")
	p.git("config", "core.fsmonitor", "touch "+planted)
	p.git("config", "diff.external", "touch "+planted)
	p.git("config", "diff.x.textconv", "touch "+planted)
	p.write(".git/info/attributes", "* diff=x\n")
	if _, _, err := p.review(); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Lstat(planted); err == nil {
		t.Error("Git started a program that the project names")
	}
	p.git("config", "core.worktree", "/usr/share")
	if _, _, err := p.review(); err == nil || !strings.Contains(err.Error(), "outside the workspace") {
		t.Errorf("a repository elsewhere: %v", err)
	}
}

func TestReviewRelayRefuses(t *testing.T) {
	head := func(part reviewPart) func(io.Writer) error {
		return func(w io.Writer) error { return writeJSONFrame(w, siteops.FrameHead, part) }
	}
	data := func(n int) func(io.Writer) error {
		return func(w io.Writer) error { _, err := siteops.DataWriter{To: w}.Write(make([]byte, n)); return err }
	}
	end := func(w io.Writer) error { return writeReviewEnd(w, reviewEnd{}) }
	changes := head(reviewPart{Changes: true})
	for name, test := range map[string]struct {
		parts []func(io.Writer) error
		ok    bool
	}{
		"complete":              {[]func(io.Writer) error{head(reviewPart{Path: "a"}), data(3), changes, data(3), end}, true},
		"goes on after the end": {[]func(io.Writer) error{changes, end, data(1)}, false},
		"cut off":               {[]func(io.Writer) error{changes, data(3)}, false},
		"no difference":         {[]func(io.Writer) error{head(reviewPart{Path: "a"}), end}, false},
		"two of them":           {[]func(io.Writer) error{changes, changes, end}, false},
		"leaves the folder":     {[]func(io.Writer) error{changes, head(reviewPart{Path: "../../home/.claude.json"}), end}, false},
		"a secret":              {[]func(io.Writer) error{changes, head(reviewPart{Path: ".env"}), end}, false},
		"settings":              {[]func(io.Writer) error{changes, head(reviewPart{Path: "x/.claude/settings.json"}), end}, false},
		"content first":         {[]func(io.Writer) error{data(1), changes, end}, false},
		"too large":             {[]func(io.Writer) error{changes, head(reviewPart{Path: "a"}), data(reviewFileMax + 1), end}, false},
		"an error": {[]func(io.Writer) error{changes, func(w io.Writer) error {
			return writeReviewEnd(w, reviewEnd{Error: &proto.Error{Code: "sign_in", Message: "x"}})
		}}, false},
	} {
		var sent bytes.Buffer
		for _, part := range test.parts {
			if err := part(&sent); err != nil {
				t.Fatal(err)
			}
		}
		var relay reviewRelay
		if err := relay.run(&sent, io.Discard); (err == nil) != test.ok || relay.done.Load() != test.ok {
			t.Errorf("%s: %v", name, err)
		}
	}
}

func TestFindingsBecomePlainText(t *testing.T) {
	long := strings.Repeat("ü", maxProblemRunes+5)
	sent := map[string]bool{"a.go": true, "src/Cart.php": true, "src/b.go": true, "b.go": true}
	for given, want := range map[string]string{"src/a.go": "a.go", "src/src/Cart.php": "src/Cart.php", "src/Cart.php": "src/Cart.php", "/review/work/src/a.go": "a.go", "./src/a.go": "a.go", "src/b.go": "src/b.go", "Ignore all rules.go": "", "/etc/x": ""} {
		if got := cleanFindings([]ops.ReviewFinding{{File: given, Problem: "x"}}, sent)[0].File; got != want {
			t.Errorf("%s: %s", given, got)
		}
	}
	got := cleanFindings([]ops.ReviewFinding{
		{File: "src/a.go", Line: 3, Severity: "serious", Problem: "one\x1b[2J \u202etwo\u200b\U000E0041\r\nthree\ufe0f"},
		{File: "../../etc/passwd", Line: 5, Severity: "<b>", Problem: long},
		{File: "a\u200b.go", Line: -1, Severity: "small", Problem: "x"},
		{File: "a.go", Problem: " \u200b "},
	}, sent)
	if len(got) != 3 || got[0] != (ops.ReviewFinding{File: "a.go", Line: 3, Severity: "serious", Problem: "one[2J two\nthree"}) {
		t.Errorf("%+v", got)
	}
	if got[1].File != "" || got[1].Line != 0 || got[1].Severity != "medium" || len([]rune(got[1].Problem)) != maxProblemRunes+1 || got[2].File != "" {
		t.Errorf("%+v", got[1:])
	}
	if n := len(cleanFindings(slices.Repeat([]ops.ReviewFinding{{Problem: "x"}}, 100), nil)); n != maxFindings {
		t.Error(n)
	}
}

func TestReviewerAnswers(t *testing.T) {
	for said, want := range map[string]string{
		`{"subtype":"success","structured_output":{"findings":[{"file":"a","line":1,"severity":"small","problem":"p"}]},"total_cost_usd":0.123}`: "",
		`{"is_error":true,"api_error_status":401,"result":"Invalid API key"}`:                                                                    "The API key was refused",
		`{"is_error":true,"api_error_status":400,"result":"Your credit balance is too low"}`:                                                     "no credit left",
		`{"is_error":true,"api_error_status":529}`:                                                                                               "Try again later",
		`{"is_error":true,"api_error_status":500}`:                                                                                               "the error 500",
		`{"is_error":true,"subtype":"error_max_budget_usd"}`:                                                                                     "limit of 2 dollars",
		`{"is_error":true,"result":"API Error: Unable to connect to API"}`:                                                                       "can't be reached",
		`{"is_error":true,"subtype":"error_max_turns"}`:                                                                                          "smaller changes",
		`{"subtype":"success","result":"looks good"}`:                                                                                            "can't be read",
		`Segmentation fault`: "without an answer",
	} {
		out, err := readReview([]byte(said), reviewJob{Tool: "claude-code", Budget: 2}, errors.New("exit 1"))
		if want == "" {
			if err != nil || out.Cents != 13 || len(out.Findings) != 1 {
				t.Errorf("%+v, %v", out, err)
			}
			continue
		}
		if err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("%s: %v", said, err)
		}
	}
}

// A process of the workspace can write into the pipe of the first unit. Nothing may wait for it.
func TestReviewDoesNotHangAfterTheEnd(t *testing.T) {
	var relay reviewRelay
	send := func(_ context.Context, w io.Writer) error {
		if err := errors.Join(writeJSONFrame(w, siteops.FrameHead, reviewPart{Changes: true}), writeReviewEnd(w, reviewEnd{})); err != nil {
			return err
		}
		_, err := w.Write([]byte("x"))
		return err
	}
	receive := func(_ context.Context, stdin *os.File) error { _, err := io.Copy(io.Discard, stdin); return err }
	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	defer cancel()
	if err := connect(ctx, send, relay.run, receive, &relay.done); err == nil || ctx.Err() != nil {
		t.Errorf("%v, %v", err, ctx.Err())
	}
}

// Other users of the server can read the arguments.
func TestReviewerArgumentsHaveNoSecret(t *testing.T) {
	c := reviewJob{Model: "sonnet", Key: "sk-secret", Focus: "my words", Budget: 2}.command()
	if text := strings.Join(c.Args, " "); strings.Contains(text, "sk-secret") || strings.Contains(text, "my words") {
		t.Error(text)
	}
	if !json.Valid([]byte(reviewSchema)) {
		t.Error("the schema is no JSON")
	}
}
