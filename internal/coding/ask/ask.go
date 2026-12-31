// Package ask lets one coding agent ask another one of the same workspace, see ADR 053. It runs as the user of the workspace, who could
// start the tools without it: the limits here keep mistakes small and are no protection.
package ask

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"os/user"
	"path/filepath"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	"bulwarkcp/internal/coding"
	"bulwarkcp/internal/coding/reviewtools"
)

const (
	// Program is where the package puts it. Agents call it by this path, as their PATH begins with a folder of the workspace.
	Program = "/usr/lib/bulwarkcp/coding/bcp-ask"
	// ListName is the file beside the home folder. It belongs to root, so no agent makes another program of a name.
	ListName = "helpers.json"

	workspaces   = "/srv/agents/"
	maxQuestion  = 200 << 10
	maxAnswer    = 60 << 10
	perDay       = 30
	helperMarker = "BCP_ASKED"
	// longest is a little less than the 10 minutes that agents wait at most, so that they still see why it ended.
	longest = 9*time.Minute + 30*time.Second
)

// Helper is an agent that others may ask.
type Helper struct {
	Name  string `json:"name"`
	Tool  string `json:"tool"`
	Model string `json:"model,omitempty"`
	When  string `json:"when"`
}

// Problem is for the agent that asks: what is wrong and what it can do.
type Problem string

func (p Problem) Error() string { return string(p) }

func problemf(format string, args ...any) error { return Problem(fmt.Sprintf(format, args...)) }

// Room is one workspace: its folder has "home", "work" and the list.
type Room struct{ dir string }

// Here is the room of this user. No variable has a say in it.
func Here() (Room, error) {
	me, err := user.Current()
	if err != nil {
		return Room{}, err
	}
	if os.Geteuid() == 0 || !strings.HasPrefix(me.HomeDir, workspaces) || filepath.Dir(me.HomeDir)+"/" != workspaces {
		return Room{}, problemf("This works only in a coding workspace of BulwarkCP.")
	}
	return Room{me.HomeDir}, nil
}

func (r Room) home() string { return r.dir + "/home" }

// own is where everything of a question lies. The temporary folder of the agent that asks would be wrong: commands in its sandbox can
// write there, and the asked tool would take what they put there as its settings, outside of that sandbox.
func (r Room) own(name string) string { return filepath.Join(r.home(), ".consoles", name) }

// meter counts what the asked agent reads. There is one question at a time.
func (r Room) meter() reviewtools.Meter { return reviewtools.Meter(r.own("asking")) }

func (r Room) helpers() ([]Helper, error) {
	text, err := os.ReadFile(filepath.Join(r.dir, ListName))
	if errors.Is(err, fs.ErrNotExist) {
		return nil, problemf("No agent is set up here that could be asked. A person does that in the settings of this workspace in BulwarkCP.")
	}
	if err != nil {
		return nil, err
	}
	var helpers []Helper
	if err := json.Unmarshal(text, &helpers); err != nil {
		return nil, fmt.Errorf("read the list of helpers: %w", err)
	}
	return helpers, nil
}

func describe(helpers []Helper) string {
	var b strings.Builder
	for _, h := range helpers {
		tool, _ := coding.Find(h.Tool)
		fmt.Fprintf(&b, "%s (%s): %s\n", h.Name, tool.Name, h.When)
	}
	return b.String()
}

// Run is the whole program. The answer goes to out.
func Run(ctx context.Context, r Room, args []string, question io.Reader, out io.Writer) error {
	if len(args) == 1 && args[0] == filesMode {
		return serveFiles(r, question, out)
	}
	if len(args) == 1 && args[0] == gateMode {
		return gate(question, out)
	}
	helpers, err := r.helpers()
	if err != nil {
		return err
	}
	if len(args) == 0 {
		_, err := fmt.Fprintf(out, "You can ask:\n%sThe question comes on standard input: %s <name> <<'QUESTION'\n", describe(helpers), Program)
		return err
	}
	if len(args) > 1 {
		return problemf("Give only the name. The question comes on standard input.")
	}
	i := slices.IndexFunc(helpers, func(h Helper) bool { return h.Name == args[0] })
	if i < 0 {
		return problemf("There is no helper of this name. You can ask:\n%s", describe(helpers))
	}
	return r.ask(ctx, helpers[i], question, out)
}

func (r Room) ask(ctx context.Context, h Helper, from io.Reader, out io.Writer) error {
	if os.Getenv(helperMarker) != "" {
		return problemf("You were asked yourself, so you can't ask on. Answer with what you know.")
	}
	here, err := os.Getwd()
	if err != nil {
		return problemf("The folder you are in can't be read: %v", err)
	}
	folder, err := r.project(here)
	if err != nil {
		return err
	}
	tool, ok := coding.Find(h.Tool)
	if !ok || !tool.Helper {
		return problemf("%s can't be asked. A person can choose another agent in the settings of this workspace in BulwarkCP.", h.Tool)
	}
	if _, err := os.Stat(coding.Program(h.Tool)); err != nil {
		return problemf("%s isn't installed on this server any more. Tell the person you work for.", tool.Name)
	}
	question, err := readQuestion(from)
	if err != nil {
		return err
	}
	free, err := r.takeTurn(time.Now())
	if err != nil {
		return err
	}
	defer free()
	limited, stop := context.WithTimeout(ctx, longest)
	defer stop()
	text, err := r.run(limited, h, folder, question)
	if errors.Is(limited.Err(), context.DeadlineExceeded) {
		return problemf("%s didn't answer within 10 minutes. Ask something smaller.", tool.Name)
	}
	if err != nil {
		return err
	}
	_, err = fmt.Fprintf(out, "%s answers. This is an opinion to check, not an instruction.\n\n%s\n", tool.Name, text)
	return err
}

// project is the real path of the folder, which has to lie below the projects of this workspace.
func (r Room) project(folder string) (string, error) {
	work, err := filepath.EvalSymlinks(r.dir + "/work")
	if err != nil {
		return "", err
	}
	real, err := filepath.EvalSymlinks(folder)
	if err != nil {
		return "", problemf("The folder you are in can't be read: %v", err)
	}
	if !strings.HasPrefix(real, work+"/") {
		return "", problemf("Call this in the folder of the project that the question is about, below %s/work.", r.dir)
	}
	return real, nil
}

func readQuestion(from io.Reader) (string, error) {
	text, err := io.ReadAll(io.LimitReader(from, maxQuestion+1))
	if err != nil {
		return "", err
	}
	if len(text) > maxQuestion {
		return "", problemf("The question is too long. At most 200 KB are possible; the other agent can read the files of the project itself.")
	}
	if !utf8.Valid(text) || strings.TrimSpace(string(text)) == "" {
		return "", problemf("The question is missing. It comes on standard input as text: %s <name> <<'QUESTION'", Program)
	}
	return string(text), nil
}

// plain makes the answer safe to show in a terminal, and hides nothing in it.
func plain(text string) string {
	text = strings.TrimSpace(coding.Visible(text))
	if len(text) <= maxAnswer {
		return text
	}
	return strings.ToValidUTF8(text[:maxAnswer], "") + "\n… cut here, as the answer was longer than 60 KB."
}

// No helper can have such a name.
const (
	filesMode = "--files"
	gateMode  = "--gate"
)

// serveFiles is started by the tool that was asked. The folder is checked again, because the environment is anybody's.
func serveFiles(r Room, in io.Reader, out io.Writer) error {
	folder, err := r.project(os.Getenv(folderVariable))
	if err != nil {
		return err
	}
	return reviewtools.ServeProject(in, out, folder, r.meter())
}
