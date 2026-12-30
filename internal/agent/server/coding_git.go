package server

import (
	"context"
	"errors"
	"os"
	"path"
	"slices"
	"strconv"
	"strings"

	"bulwarkcp/internal/agent/exec"
	"bulwarkcp/internal/agent/ops"
	"bulwarkcp/internal/agent/proto"
	"bulwarkcp/internal/agent/siteops"
	"bulwarkcp/internal/agent/validate"
	"bulwarkcp/internal/coding"
)

// Git for the projects of a workspace. The settings, hooks and filters of a repository can start any program, and an agent may have
// written them. So git runs in the sandbox of the workspace, as its user, where that gains nothing. Its answers are only text.

const (
	opGitList, opConsoleTask = "git-list", "console-task"

	maxDiff    = 256 << 10
	maxChanges = 1000
	maxPoints  = 100
)

func init() {
	fileOps[opGitList] = fileOp(siteops.ListRepositories)
	fileOps[opConsoleTask] = fileOp(siteops.WriteTask)
}

func (a *Agent) CodingGitList(ctx context.Context, in ops.CodingGitListIn) (out ops.CodingGitListOut, err error) {
	found, err := asSite[ops.CodingGitListOut](ctx, validate.WorkspaceMark+in.Workspace, opGitList, in)
	out.Folders = []string{}
	for _, folder := range found.Folders { // the helper ran as the user of the workspace
		if validate.RelPath(folder) == nil {
			out.Folders = append(out.Folders, folder)
		}
	}
	return out, err
}

// gitIn runs git in a folder below "work". input is for what other users of the server must not read in the list of processes.
func gitIn(ctx context.Context, name, folder, input string, okExit map[int]bool, args ...string) (string, error) {
	return inProject(ctx, name, folder, input, okExit, append([]string{"git"}, args...)...)
}

func inProject(ctx context.Context, name, folder, input string, okExit map[int]bool, command ...string) (string, error) {
	return runInProject(ctx, siteops.WorkspaceSandbox, name, folder, input, okExit, command...)
}

// lookWithGit is for questions that need no confirmation. It has no home folder, so it knows only the settings of the repository.
func lookWithGit(ctx context.Context, name, folder string, okExit map[int]bool, args ...string) (string, error) {
	return runInProject(ctx, siteops.WorkspaceReading, name, folder, "", okExit, append([]string{"HOME=/tmp", "git"}, args...)...)
}

type sandbox func(workspace string, limits coding.Limits) []string

func runInProject(ctx context.Context, box sandbox, name, folder, input string, okExit map[int]bool, command ...string) (string, error) {
	w, err := findWorkspace(name)
	if err != nil {
		return "", err
	}
	memory, err := readMemory()
	if err != nil {
		return "", err
	}
	work := w.dir + "/work"
	words := []string{"-C", path.Join(work, folder), "HOME=" + w.dir + "/home", "LANG=C.UTF-8", "GIT_TERMINAL_PROMPT=0", "GIT_OPTIONAL_LOCKS=0"}
	props := append(box(w.name, coding.LimitsFor(int(memory.total>>20))), "RuntimeMaxSec=900")
	c := exec.Cmd{Bin: exec.Env, Args: append(words, command...), Dir: work, OKExit: okExit, Log: func(line string) { progress(ctx, "%s", exec.Printable(line)) }}
	if input != "" {
		c.Stdin = strings.NewReader(input)
	}
	text, err := exec.Host(ctx, c, props...)
	if failed, ok := errors.AsType[*exec.Error](err); ok {
		said := strings.TrimSpace(exec.Printable(failed.Output))
		if said == "" {
			return text, proto.Errorf("conflict", "Git stopped without a message. A hook of the project may have refused.")
		}
		return text, proto.Errorf("conflict", "Git says: %s", said)
	}
	return text, err
}

func (a *Agent) CodingGitClone(ctx context.Context, in ops.CodingGitCloneIn) (out ops.CodingGitCloneOut, err error) {
	args := []string{"clone", "--progress"}
	if in.Key != "" {
		args = append(args, "-c", "core.sshCommand=ssh -i ~/.ssh/project_"+in.Key+" -o IdentitiesOnly=yes -o StrictHostKeyChecking=accept-new")
	}
	_, err = gitIn(ctx, in.Workspace, ".", "", nil, append(args, "--", in.Address, in.Folder)...)
	return out, err
}

func (a *Agent) CodingGitStatus(ctx context.Context, in ops.CodingGitStatusIn) (out ops.CodingGitStatusOut, err error) {
	text, err := lookWithGit(ctx, in.Workspace, in.Folder, nil, "-c", "core.fsmonitor=false", "status", "--porcelain=v2", "--branch", "--no-renames", "--untracked-files=normal", "-z")
	if err != nil {
		return out, err
	}
	return gitStatus(text), nil
}

// gitStatus reads the answer of "git status --porcelain=v2 --branch -z".
func gitStatus(text string) ops.CodingGitStatusOut {
	out := ops.CodingGitStatusOut{Changes: []ops.GitChange{}}
	for line := range strings.SplitSeq(text, "\x00") {
		kind, rest, _ := strings.Cut(line, " ")
		var change ops.GitChange
		switch kind {
		case "#":
			readBranch(&out, rest)
			continue
		case "?":
			change = ops.GitChange{Path: rest, Kind: "new"}
		case "1", "u":
			before := map[string]int{"1": 8, "u": 10}[kind] // fields up to the path
			f := strings.SplitN(line, " ", before+1)
			if len(f) <= before {
				continue
			}
			change = ops.GitChange{Path: f[before], Kind: changeKind(kind, f[1])}
		default:
			continue
		}
		if validate.FilePath(strings.TrimSuffix(change.Path, "/")) != nil {
			out.More = true // a name that the panel can't handle
			continue
		}
		// Taken out of Git but still there: Git names it as deleted and as new.
		if i := slices.IndexFunc(out.Changes, func(c ops.GitChange) bool { return c.Path == change.Path }); kind == "?" && i >= 0 {
			out.Changes[i].Kind = "changed"
			continue
		}
		if len(out.Changes) == maxChanges {
			out.More = true
			break
		}
		out.Changes = append(out.Changes, change)
	}
	return out
}

func readBranch(out *ops.CodingGitStatusOut, header string) {
	key, value, _ := strings.Cut(header, " ")
	switch key {
	case "branch.oid":
		out.Empty = value == "(initial)"
	case "branch.head":
		out.Branch = exec.Printable(value)
	case "branch.upstream":
		out.Upstream = exec.Printable(value)
	case "branch.ab":
		ahead, behind, _ := strings.Cut(value, " ")
		out.Ahead, _ = strconv.Atoi(strings.TrimPrefix(ahead, "+"))
		out.Behind, _ = strconv.Atoi(strings.TrimPrefix(behind, "-"))
	}
}

func changeKind(kind, letters string) string {
	switch {
	case kind == "u":
		return "conflict"
	case strings.Contains(letters, "D"):
		return "deleted"
	case strings.HasPrefix(letters, "A"):
		return "added"
	}
	return "changed"
}

func (a *Agent) CodingGitDiff(ctx context.Context, in ops.CodingGitDiffIn) (out ops.CodingGitDiffOut, err error) {
	args := []string{"-c", "core.fsmonitor=false", "diff", "--no-ext-diff", "--no-textconv", "--no-color"}
	if in.Untracked {
		args = append(args, "--no-index", "--", "/dev/null", in.Path)
	} else {
		args = append(args, "HEAD", "--", ":(top,literal)"+in.Path)
	}
	text, err := lookWithGit(ctx, in.Workspace, in.Folder, map[int]bool{1: in.Untracked}, args...)
	if len(text) > maxDiff {
		text, out.More = text[:maxDiff], true
	}
	out.Text = exec.Printable(strings.ToValidUTF8(text, "\uFFFD"))
	return out, err
}

// CodingGitCommit takes everything that .gitignore doesn't leave out. Whoever has no name in Git yet gets the given one for this commit.
func (a *Agent) CodingGitCommit(ctx context.Context, in ops.CodingGitCommitIn) (out ops.CodingGitCommitOut, err error) {
	person, err := gitIn(ctx, in.Workspace, in.Folder, "", map[int]bool{1: true}, "config", "--get-regexp", `^user\.(name|email)$`)
	if err != nil {
		return out, err
	}
	if _, err := gitIn(ctx, in.Workspace, in.Folder, "", nil, "add", "--all", ":/"); err != nil {
		return out, err
	}
	args := append(missingPerson(person, in.Workspace), "commit", "--file=-")
	_, err = gitIn(ctx, in.Workspace, in.Folder, in.Message+"\n", nil, args...)
	return out, err
}

// missingPerson adds what Git needs to know about the author and the settings, one per line, lack.
func missingPerson(settings, workspace string) (args []string) {
	for _, one := range [][2]string{{"user.name", workspace}, {"user.email", workspace + "@localhost"}} {
		if !strings.Contains("\n"+settings, "\n"+one[0]+" ") {
			args = append(args, "-c", one[0]+"="+one[1])
		}
	}
	return args
}

// CodingGitDiscard brings one file back as it was in the last commit. One that the commit doesn't have only leaves the index, and the
// file stays: it goes to the trash instead, see file.delete.
func (a *Agent) CodingGitDiscard(ctx context.Context, in ops.CodingGitDiscardIn) (out ops.CodingGitDiscardOut, err error) {
	known, err := gitIn(ctx, in.Workspace, in.Folder, "", nil, "ls-tree", "--full-tree", "--name-only", "-z", "HEAD", "--", in.Path)
	if err != nil {
		return out, err
	}
	if known == "" {
		_, err = gitIn(ctx, in.Workspace, in.Folder, "", nil, "rm", "--cached", "--force", "--quiet", "--", ":(top,literal)"+in.Path)
		return out, err
	}
	_, err = gitIn(ctx, in.Workspace, in.Folder, "", nil, "restore", "--source=HEAD", "--staged", "--worktree", "--", ":(top,literal)"+in.Path)
	return out, err
}

func (a *Agent) CodingGitSync(ctx context.Context, in ops.CodingGitSyncIn) (out ops.CodingGitSyncOut, err error) {
	args := []string{"pull", "--ff-only"}
	if in.Push {
		args = []string{"-c", "push.autoSetupRemote=true", "push"}
	}
	_, err = gitIn(ctx, in.Workspace, in.Folder, "", nil, args...)
	return out, err
}

func (a *Agent) CodingGitPoints(ctx context.Context, in ops.CodingGitPointsIn) (out ops.CodingGitPointsOut, err error) {
	text, err := runInProject(ctx, siteops.WorkspaceReading, in.Workspace, in.Folder, "", nil, "HOME=/tmp", exec.CodingPoints.String(), "list")
	out.Points = gitPoints(text)
	return out, err
}

// gitPoints reads "<number> <time> <reason>" per line. The workspace can write such refs itself, so what makes no sense is left out.
func gitPoints(text string) []ops.GitPoint {
	points := []ops.GitPoint{}
	for line := range strings.Lines(text) {
		f := strings.Fields(line)
		if len(f) != 3 || !slices.Contains([]string{"hand", "start", "back"}, f[2]) || len(points) == maxPoints {
			continue
		}
		number, err := strconv.ParseInt(f[0], 10, 64)
		at, atErr := strconv.ParseInt(f[1], 10, 64)
		if err == nil && atErr == nil && number > 0 {
			points = append(points, ops.GitPoint{Number: number, At: at, Reason: f[2]})
		}
	}
	return points
}

func (a *Agent) CodingGitKeep(ctx context.Context, in ops.CodingGitKeepIn) (out ops.CodingGitKeepOut, err error) {
	_, err = inProject(ctx, in.Workspace, in.Folder, "", nil, exec.CodingPoints.String(), "create", "hand")
	return out, err
}

func (a *Agent) CodingGitRestore(ctx context.Context, in ops.CodingGitRestoreIn) (out ops.CodingGitRestoreOut, err error) {
	_, err = inProject(ctx, in.Workspace, in.Folder, "", nil, exec.CodingPoints.String(), "restore", strconv.FormatInt(in.Number, 10))
	return out, err
}

func (a *Agent) CodingGitBranch(ctx context.Context, in ops.CodingGitBranchIn) (out ops.CodingGitBranchOut, err error) {
	w, err := findWorkspace(in.Workspace)
	if err != nil {
		return out, err
	}
	_, err = gitIn(ctx, in.Workspace, in.Folder, "", nil, "worktree", "add", "-b", in.Branch, "--", path.Join(w.dir, "work", in.Into))
	return out, err
}

// workspaceCaches are below the home folder.
var workspaceCaches = []string{".cache", ".npm"}

func (a *Agent) CodingDisk(ctx context.Context, in ops.CodingDiskIn) (out ops.CodingDiskOut, err error) {
	w, err := findWorkspace(in.Workspace)
	if err != nil {
		return out, err
	}
	if out.Bytes, err = diskUsage(ctx, w.dir); err != nil {
		return out, err
	}
	for _, name := range workspaceCaches {
		folder := path.Join(w.dir, "home", name)
		if _, err := os.Lstat(folder); err != nil {
			continue
		}
		size, err := diskUsage(ctx, folder)
		if err != nil {
			return out, err
		}
		out.CacheBytes += size
	}
	return out, nil
}

// CodingClean runs as the user of the workspace in its sandbox, so a link in there leads nowhere else.
func (a *Agent) CodingClean(ctx context.Context, in ops.CodingCleanIn) (out ops.CodingCleanOut, err error) {
	command := []string{"rm", "-rf", "--"}
	for _, name := range workspaceCaches {
		command = append(command, path.Join("../home", name))
	}
	_, err = inProject(ctx, in.Workspace, ".", "", nil, command...)
	return out, err
}

// CodingConsoleSend types a text into a console and presses Enter.
func (a *Agent) CodingConsoleSend(ctx context.Context, in ops.CodingConsoleSendIn) (out ops.CodingConsoleSendOut, err error) {
	w, err := findWorkspace(in.Workspace)
	if err != nil {
		return out, err
	}
	memory, err := readMemory()
	if err != nil {
		return out, err
	}
	args := []string{"send", w.name, strconv.FormatInt(in.ID, 10)}
	_, err = exec.Host(ctx, exec.Cmd{Bin: exec.CodingConsole, Args: args, Stdin: strings.NewReader(in.Text)},
		append(siteops.WorkspaceSandbox(w.name, coding.LimitsFor(int(memory.total>>20))), "RuntimeMaxSec=20")...)
	return out, err
}
