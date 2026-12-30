package server

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path"
	"slices"
	"strings"

	"bulwarkcp/internal/agent/exec"
	"bulwarkcp/internal/agent/proto"
	"bulwarkcp/internal/agent/siteops"
	"bulwarkcp/internal/agent/validate"
	"bulwarkcp/internal/lazyre"
)

func init() { Helpers["review-read"] = reviewReadHelper }

var (
	// Settings and instructions of agents could steer the reviewer, and those of its runtime could start programs.
	agentNames = lazyre.New(`(?i)(^|/)(\.git|\.claude[^/]*|claude(\.local)?\.md|\.agents?|agents?(\.override)?\.md|\.gemini|gemini\.md|\.mcp\.json|\.opencode|opencode\.jsonc?|\.codex|\.cursor|\.cursorrules|\.pi|\.vibe|bunfig\.toml)(/|$)`)
	// Files that usually hold passwords or keys.
	secretNames = lazyre.New(`(?i)((^|/)(\.ssh|\.aws|\.azure|\.gnupg|\.kube|\.docker)/|(^|/)(\.env[^/]*|[^/]*\.env|\.envrc|\.npmrc|\.yarnrc(\.yml)?|\.netrc|_netrc|\.pgpass|\.my\.cnf|\.htpasswd|\.pypirc|\.git-credentials|kubeconfig|auth\.json|(client[_-]?)?(secrets?|credentials?)(\.(ya?ml|json|toml|ini|env|txt|conf|cfg|properties|xml|enc))?|service[_-]?account[^/]*\.json|id_(rsa|dsa|ecdsa|ed25519)[^/]*|wp-config[^/]*\.php|localconfiguration\.php|[^/]*\.(pem|key|p12|pfx|jks|keystore|kdbx|ppk|asc|gpg|age|tfstate|tfvars)(\.(bak|backup|old|orig|save|enc|txt|json))?)$|(^|/)secrets?/(.*/)?[^/.]+$|(^|/)secrets?/.*\.(ya?ml|json|env|txt|ini|toml|conf)$)`)
)

// reviewable says whether a file may go to the reviewer, by its name.
func reviewable(name string) bool {
	return validate.FilePath(name) == nil && name != "." && !agentNames.MatchString(name) && !secretNames.MatchString(name)
}

// reviewReadHelper runs as the user of the workspace, see siteops.WorkspaceReading.
func reviewReadHelper(args []string) error {
	if len(args) != 2 {
		return errors.New("usage: review-read <workspace> <folder>")
	}
	if err := errors.Join(validate.WorkspaceName(args[0]), validate.RelPath(args[1])); err != nil {
		return err
	}
	if os.Geteuid() == 0 {
		return errors.New("refusing to run a project's programs as root")
	}
	if err := protectHelper(); err != nil {
		return err
	}
	ctx, stop := helperContext()
	defer stop()
	work := siteops.WorkspaceDir(args[0]) + "/work"
	reader := reviewReader{to: os.Stdout, sent: map[string]bool{}}
	err := reader.run(ctx, work, args[1])
	if err != nil {
		reader.end.Error = helperError(err)
	}
	return writeReviewEnd(os.Stdout, reader.end)
}

type reviewReader struct {
	to    io.Writer
	dir   string // the top of the repository
	root  *os.Root
	sent  map[string]bool
	files int
	bytes int
	end   reviewEnd
}

func (r *reviewReader) run(ctx context.Context, work, folder string) error {
	r.dir = path.Join(work, folder)
	top, err := r.git(ctx, nil, "rev-parse", "--show-toplevel")
	if err != nil {
		return err
	}
	r.dir = strings.TrimSuffix(top, "\n")
	if r.dir != work && !strings.HasPrefix(r.dir, work+"/") { // the settings of a repository can name any folder
		return proto.Errorf("denied", "the files of this repository are outside the workspace")
	}
	if r.root, err = os.OpenRoot(r.dir); err != nil {
		return err
	}
	defer r.root.Close()

	base, err := r.base(ctx)
	if err != nil {
		return err
	}
	raw, err := r.git(ctx, nil, "diff", "--raw", "-z", "--no-renames", "--no-ext-diff", "--no-textconv", "--ignore-submodules=all", base, "--")
	if err != nil {
		return err
	}
	fresh, err := r.names(ctx, "--others", "--exclude-standard")
	if err != nil {
		return err
	}
	known, err := r.names(ctx, "--cached")
	if err != nil {
		return err
	}
	changed := changedFiles(raw)
	if len(changed)+len(fresh) == 0 {
		return proto.Errorf("conflict", "Nothing has changed that isn't pushed yet.")
	}
	if err := r.send(fresh); err != nil {
		return err
	}
	fresh = slices.DeleteFunc(fresh, func(name string) bool { return !r.sent[name] })
	if err := r.send(filesThere(changed)); err != nil {
		return err
	}
	if err := r.sendChanges(ctx, base, fresh, changed); err != nil {
		return err
	}
	return r.send(known)
}

// git keeps its messages apart from its answer.
func (r *reviewReader) git(ctx context.Context, okExit map[int]bool, args ...string) (string, error) {
	out := &limitedBuffer{max: 16 << 20}
	err := r.gitTo(ctx, out, okExit, args...)
	return out.String(), err
}

func (r *reviewReader) gitTo(ctx context.Context, out io.Writer, okExit map[int]bool, args ...string) error {
	_, err := exec.Run(ctx, exec.Cmd{
		Bin: exec.Git, Args: append([]string{"-C", r.dir, "-c", "core.fsmonitor=false", "-c", "core.quotePath=false"}, args...),
		Env:    []string{"HOME=/tmp", "GIT_OPTIONAL_LOCKS=0", "GIT_TERMINAL_PROMPT=0"},
		Stdout: out, OKExit: okExit,
	})
	if failed, ok := errors.AsType[*exec.Error](err); ok {
		return proto.Errorf("conflict", "Git says: %s", clip(strings.TrimSpace(exec.Printable(failed.Output))))
	}
	return err
}

// base is the state that others have already: that of the branch on the server of the project, or what the first commit of one's own began
// with. A project without such a server has only its last commit.
func (r *reviewReader) base(ctx context.Context) (string, error) {
	one := func(args ...string) (string, error) {
		text, err := r.git(ctx, map[int]bool{1: true, 128: true}, args...)
		return strings.TrimSpace(text), err
	}
	head, err := one("rev-parse", "--verify", "--quiet", "HEAD")
	if err != nil {
		return "", err
	}
	if head == "" {
		return r.emptyTree(ctx)
	}
	if shared, err := one("merge-base", "HEAD", "@{upstream}"); err != nil || shared != "" {
		return shared, err
	}
	if remote, err := one("for-each-ref", "--count=1", "refs/remotes"); err != nil || remote == "" {
		return head, err
	}
	own, err := one("rev-list", "--boundary", "HEAD", "--not", "--remotes")
	if err != nil || own == "" {
		return head, err
	}
	merge := []string{"merge-base", "--independent"} // of what others have already, the newest: their work can be merged in later
	for line := range strings.Lines(own) {
		if shared, ok := strings.CutPrefix(strings.TrimSpace(line), "-"); ok && len(merge) < 100 {
			merge = append(merge, shared)
		}
	}
	if len(merge) == 2 {
		return r.emptyTree(ctx)
	}
	newest, err := one(merge...)
	first, _, _ := strings.Cut(newest, "\n")
	return first, err
}

func (r *reviewReader) emptyTree(ctx context.Context) (string, error) {
	text, err := r.git(ctx, nil, "hash-object", "-t", "tree", "/dev/null")
	return strings.TrimSpace(text), err
}

func (r *reviewReader) names(ctx context.Context, which ...string) ([]string, error) {
	text, err := r.git(ctx, nil, append([]string{"ls-files", "-z"}, which...)...)
	return strings.FieldsFunc(text, func(c rune) bool { return c == 0 }), err
}

type changedFile struct {
	name string
	gone bool
	file bool // neither a link nor a repository inside, before and after
}

// changedFiles reads the answer of "git diff --raw -z": ":100644 100644 <before> <after> M", then the name.
func changedFiles(raw string) (out []changedFile) {
	fields := strings.Split(raw, "\x00")
	for i := 0; i+1 < len(fields); i += 2 {
		f := strings.Fields(strings.TrimPrefix(fields[i], ":"))
		if len(f) != 5 {
			return out
		}
		ordinary := func(mode string) bool { return strings.HasPrefix(mode, "100") || mode == "000000" }
		out = append(out, changedFile{name: fields[i+1], gone: f[1] == "000000", file: ordinary(f[0]) && ordinary(f[1])})
	}
	return out
}

func filesThere(changed []changedFile) (names []string) {
	for _, c := range changed {
		if !c.gone {
			names = append(names, c.name)
		}
	}
	return names
}

func (r *reviewReader) send(names []string) error {
	for _, name := range names {
		if _, seen := r.sent[name]; seen {
			continue
		}
		body, err := r.read(name)
		if err != nil {
			return err
		}
		r.sent[name] = body != nil
		if body == nil {
			r.end.LeftOut++
			continue
		}
		r.files, r.bytes = r.files+1, r.bytes+len(body)
		if err := r.write(reviewPart{Path: name}, body); err != nil {
			return err
		}
	}
	return nil
}

func (r *reviewReader) write(part reviewPart, body []byte) error {
	if err := writeJSONFrame(r.to, siteops.FrameHead, part); err != nil {
		return err
	}
	_, err := siteops.DataWriter{To: r.to}.Write(body)
	return err
}

// read returns nil for what the reviewer doesn't get.
func (r *reviewReader) read(name string) ([]byte, error) {
	if !reviewable(name) || r.files == reviewFilesMax {
		return nil, nil
	}
	st, err := r.root.Lstat(name)
	if err != nil || !st.Mode().IsRegular() || st.Size() > reviewFileMax || r.bytes+int(st.Size()) > reviewTotalMax {
		return nil, nil //nolint:nilerr // deleted meanwhile, or not to be read
	}
	file, err := r.root.Open(name)
	if errors.Is(err, fs.ErrNotExist) || errors.Is(err, fs.ErrPermission) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	defer file.Close()
	body, err := io.ReadAll(io.LimitReader(file, reviewFileMax+1))
	if err != nil || len(body) > reviewFileMax || bytes.IndexByte(body, 0) >= 0 {
		return nil, err
	}
	return append([]byte{}, body...), nil // an empty file is one, too
}

const maxShownChanges = 300

// sendChanges leaves out the content of all files that the reviewer doesn't get.
func (r *reviewReader) sendChanges(ctx context.Context, base string, fresh []string, changed []changedFile) error {
	text := &cutBuffer{max: reviewDiffMax}
	args := []string{"diff", "--no-renames", "--no-ext-diff", "--no-textconv", "--no-color", "--ignore-submodules=all", base, "--"}
	fixed := len(args)
	for _, c := range changed {
		if !c.file || !reviewable(c.name) || !c.gone && !r.sent[c.name] {
			continue
		}
		if len(args)-fixed == maxShownChanges {
			text.cut = true
			break
		}
		args = append(args, ":(top,literal)"+c.name)
	}
	if len(args) == fixed && len(fresh) == 0 {
		return proto.Errorf("conflict", "Only files have changed that the reviewer doesn't get, such as large ones or those with passwords.")
	}
	if len(fresh) > 0 {
		fmt.Fprintf(text, "New files, which Git doesn't know yet. Read them in src/:\n%s\n\n", strings.Join(fresh, "\n"))
	}
	if len(args) > fixed { // without a name, Git would show all
		fmt.Fprint(text, "Difference of the other files:\n")
		if err := r.gitTo(ctx, text, nil, args...); err != nil {
			return err
		}
	}
	r.end.Cut = text.cut
	return r.write(reviewPart{Changes: true}, text.Bytes())
}

// cutBuffer keeps the first part, and the program that writes goes on.
type cutBuffer struct {
	buffer bytes.Buffer
	max    int
	cut    bool
}

func (b *cutBuffer) Write(p []byte) (int, error) {
	room := b.max - b.buffer.Len()
	if len(p) > room {
		b.cut = true
	}
	b.buffer.Write(p[:min(room, len(p))])
	return len(p), nil
}

func (b *cutBuffer) Bytes() []byte { return b.buffer.Bytes() }
