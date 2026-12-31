package server

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/user"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync/atomic"

	"bulwarkcp/internal/agent/exec"
	"bulwarkcp/internal/agent/ops"
	"bulwarkcp/internal/agent/proto"
	"bulwarkcp/internal/agent/siteops"
	"bulwarkcp/internal/agent/validate"
	"bulwarkcp/internal/coding"
	"bulwarkcp/internal/lazyre"
)

// A second model reads what changed in a project, see ADR 049. Two units take part, and the agent passes frames from one to the other. The
// first runs Git as the user of the workspace, without network. The second has the key, a user of its own, a copy in its private memory and
// nothing else of the server. What either says is checked here again.

const (
	reviewUser   = "bulwarkcp-review"
	reviewFolder = "/review"

	reviewFileMax   = 1 << 20
	reviewTotalMax  = 100 << 20
	reviewFilesMax  = 20_000
	reviewNamesMax  = 4 << 20 // bytes of all names
	reviewDiffMax   = 400 << 10
	reviewReading   = 300 // seconds
	maxFindings     = 40
	maxProblemRunes = 1500
)

// reviewJob is the first frame for the second unit.
type reviewJob struct {
	Tool     string `json:"tool"`
	Provider string `json:"provider"`
	Model    string `json:"model"`
	Key      string `json:"key"`
	Focus    string `json:"focus"`
	Minutes  int    `json:"minutes"`
	Budget   int    `json:"budget"`
}

// reviewPart begins a file of the project or, with Changes, the text about what is different.
type reviewPart struct {
	Path    string `json:"path,omitempty"`
	Changes bool   `json:"changes,omitempty"`
}

type reviewEnd struct {
	LeftOut int          `json:"left_out,omitempty"`
	Cut     bool         `json:"cut,omitempty"`
	Error   *proto.Error `json:"error,omitempty"`
}

type reviewAnswer struct {
	Findings []ops.ReviewFinding `json:"findings"`
	Cents    int                 `json:"cents"`
}

func (a *Agent) CodingReview(ctx context.Context, in ops.CodingReviewIn) (out ops.CodingReviewOut, err error) {
	if err := validate.Reviewer(in.Tool, in.Provider, in.Model); err != nil {
		return out, proto.Errorf("invalid", "%v", err)
	}
	unlock, err := a.locks.lock(ctx, "coding.review")
	if err != nil {
		return out, err
	}
	defer unlock()
	tool, release, err := a.holdReviewTool(ctx, in.Tool)
	if err != nil {
		return out, err
	}
	defer release()
	w, limits, err := a.reviewRoom(ctx, in)
	if err != nil {
		return out, err
	}
	defer a.reviews.Add(-1)
	if err := reviewPortFree(in.Tool, listener); err != nil {
		return out, err
	}

	progress(ctx, "Copying the project for the reviewer")
	read := func(ctx context.Context, stdout io.Writer) error {
		_, err := exec.Host(ctx, exec.Cmd{Bin: exec.Self, Args: []string{"review-read", w.name, in.Folder}, Stdout: stdout, Log: logLines(ctx)},
			append(siteops.WorkspaceReading(w.name, limits), "Nice=10", fmt.Sprintf("RuntimeMaxSec=%d", reviewReading))...)
		return err
	}
	props, err := reviewProps(w.name, in.Tool, tool, limits, in.Minutes)
	if err != nil {
		return out, err
	}
	hide := withoutKey(in.Key)
	reply := &limitedBuffer{max: proto.MaxFrame}
	review := func(ctx context.Context, stdin *os.File) error {
		_, err := exec.Host(ctx, exec.Cmd{
			Bin: exec.Self, Args: []string{"review"}, Stdin: stdin, Stdout: reply,
			Log: func(line string) { progress(ctx, "%s", exec.Printable(hide(line))) },
		}, props...)
		if failed, ok := errors.AsType[*exec.Error](err); ok {
			failed.Output = hide(failed.Output)
		}
		return err
	}
	relay := reviewRelay{job: reviewJob{Tool: in.Tool, Provider: in.Provider, Model: in.Model, Key: in.Key, Focus: in.Focus, Minutes: in.Minutes, Budget: in.BudgetUsd}}
	if err := connect(ctx, read, relay.run, review, &relay.done); err != nil {
		return out, hideIn(err, hide)
	}
	var answer reviewAnswer
	if err := readAnswer(reply.Bytes(), &answer); err != nil {
		return out, hideIn(err, hide)
	}
	for i, f := range answer.Findings { // it can't read its key, as far as we know
		answer.Findings[i].Problem = hide(f.Problem)
	}
	return ops.CodingReviewOut{
		Findings: cleanFindings(answer.Findings, relay.sent), CostCents: min(max(answer.Cents, 0), 100_000),
		Files: relay.files, LeftOut: min(max(relay.end.LeftOut, 0), 1_000_000), Cut: relay.end.Cut,
	}, nil
}

// reviewPortFree: OpenCode talks to a server of its own, and whoever listens there first would stop every review.
func reviewPortFree(tool string, listener func(port int) (uid int, found bool)) error {
	if tool != "opencode" {
		return nil
	}
	if uid, used := listener(validate.ReviewPort); used {
		return proto.Errorf("conflict", "OpenCode needs port %d for a check, but another program listens on it. It runs as %s. Stop it first.", validate.ReviewPort, portHolder(uid))
	}
	return nil
}

// masked is a word with stars or dots in it: companies repeat a wrong key like this, with its begin, its end or both.
var masked = lazyre.New(`[\w-]*(?:[*•…]|\.{3})(?:[\w*•….-]*[\w*•…-])?`)

func withoutKey(key string) func(string) string {
	hide := hider([]string{key}).Replace
	if len(key) < 8 {
		return hide
	}
	const marks = "*•…."
	return func(text string) string {
		return masked.ReplaceAllStringFunc(hide(text), func(word string) string {
			begin, end := word[:strings.IndexAny(word, marks)], word[strings.LastIndexAny(word, marks):]
			end = strings.TrimLeft(end, marks)
			if len(begin) > 1 && strings.HasPrefix(key, begin) || len(end) > 1 && strings.HasSuffix(key, end) {
				return "[hidden]"
			}
			return word
		})
	}
}

// hideIn is for an error whose text comes from inside of the unit.
func hideIn(err error, hide func(string) string) error {
	if e, ok := errors.AsType[*proto.Error](err); ok {
		return proto.Errorf(e.Code, "%s", hide(e.Message))
	}
	return err
}

// reviewRoom makes sure that a review may start, and counts it as a console that is awake.
func (a *Agent) reviewRoom(ctx context.Context, in ops.CodingReviewIn) (w workspace, limits coding.Limits, err error) {
	unlock, err := a.locks.lock(ctx, codingLock)
	if err != nil {
		return w, limits, err
	}
	defer unlock()
	if w, err = findWorkspace(in.Workspace); err != nil {
		return w, limits, err
	}
	if err := ensureReviewUser(ctx); err != nil {
		return w, limits, err
	}
	if err := a.closeWorkspacePorts(ctx); err != nil { // also has the rules for the reviewer
		return w, limits, err
	}
	awake, err := awakeConsoles()
	if err != nil {
		return w, limits, err
	}
	memory, err := readMemory()
	if err != nil {
		return w, limits, err
	}
	if limits, err = consoleRoom(memory, len(awake)+int(a.reviews.Load())); err != nil {
		return w, limits, err
	}
	if err := systemctl(ctx, "set-property", "--runtime", siteops.CodingSlice, fmt.Sprintf("MemoryMax=%dM", limits.All)); err != nil {
		return w, limits, err
	}
	a.reviews.Add(1)
	return w, limits, nil
}

// holdReviewTool names the folders of the program that a review may read. An update leaves its version in place until release.
func (a *Agent) holdReviewTool(ctx context.Context, id string) (readable []string, release func(), err error) {
	tool, _ := coding.Find(id)
	unlock, err := a.locks.lock(ctx, "coding-tool:"+tool.ID)
	if err != nil {
		return nil, nil, err
	}
	defer unlock()
	if !toolInstalled(tool) {
		return nil, nil, proto.Errorf("not_found", "%s is not installed", tool.Name)
	}
	if !tool.Unpacked() {
		return []string{coding.Program(tool.ID)}, func() {}, nil
	}
	base := coding.ToolsDir + tool.ID + "/"
	version := unpackedVersion(tool)
	if version == "" || strings.ContainsAny(version, "/: ") {
		return nil, nil, fmt.Errorf("the link to the version of %s in use is wrong: %q", tool.Name, version)
	}
	a.reviewing.Store(&toolInUse{base + version})
	// At its own place too, because the programs of Python know theirs.
	return []string{base + version, base + version + ":" + base + "current"}, func() { a.reviewing.Store(nil) }, nil
}

// toolInUse is the folder of a version that a review has open. There is only one review at a time.
type toolInUse struct{ folder string }

func ensureReviewUser(ctx context.Context) error {
	if uid, err := reviewUID(); err != nil || uid > 0 {
		return err
	}
	_, err := exec.Run(ctx, exec.Cmd{Bin: exec.Useradd, Args: []string{
		"--system", "--user-group", "--no-create-home", "--home-dir", "/nonexistent", "--shell", "/usr/sbin/nologin", reviewUser,
	}})
	return err
}

// reviewUID is 0 as long as nothing was ever reviewed on this server.
func reviewUID() (int, error) {
	u, err := user.Lookup(reviewUser)
	if errors.As(err, new(user.UnknownUserError)) {
		return 0, nil
	}
	if err != nil {
		return 0, err
	}
	uid, err := strconv.Atoi(u.Uid)
	if err != nil || uid <= 0 {
		return 0, fmt.Errorf("the system user %s has the number %q", reviewUser, u.Uid)
	}
	return uid, nil
}

// reviewProps: an empty root with the program and what it needs to reach the internet. Unlike sealedUnit it has /proc, without which the
// program doesn't start. It shows only processes of this unit's user.
func reviewProps(workspace, id string, tool []string, limits coding.Limits, minutes int) ([]string, error) {
	libraries, err := filepath.Glob("/usr/lib/*-linux-gnu")
	if err != nil {
		return nil, err
	}
	readable := append([]string{
		exec.Self.String(), "-/lib64", "-/etc/ssl/certs/ca-certificates.crt",
		"-/etc/hosts", "-/etc/nsswitch.conf", "-/etc/resolv.conf", "/etc/passwd", "/etc/group",
	}, slices.Concat(tool, libraries)...)
	for _, dir := range libraries {
		readable = append(readable, dir+":"+strings.TrimPrefix(dir, "/usr"))
	}
	resolvers, err := resolverAddresses()
	if err != nil {
		return nil, err
	}
	open := joinPlain(resolvers)
	if id == "opencode" { // answers come from and go to the first address; the firewall only lets the port of the second through
		open += " 127.0.0.1 " + validate.ReviewHost
	}
	return []string{
		"User=" + reviewUser, "Group=" + reviewUser, "Slice=" + siteops.WorkspaceSlice(workspace),
		"TemporaryFileSystem=/:ro", "TemporaryFileSystem=" + reviewFolder + ":mode=1777,size=256M", "TemporaryFileSystem=/tmp:mode=1777,size=64M",
		"BindReadOnlyPaths=" + strings.Join(readable, " "),
		"MountAPIVFS=yes", "ProtectProc=invisible", "ProcSubset=pid", "PrivateDevices=yes", "PrivateIPC=yes",
		"CapabilityBoundingSet=", "NoNewPrivileges=yes", "RestrictNamespaces=yes", "RestrictAddressFamilies=AF_INET AF_INET6 AF_UNIX AF_NETLINK",
		"RestrictRealtime=yes", "RestrictSUIDSGID=yes", "LockPersonality=yes", "KeyringMode=private", "ProtectHostname=yes", "ProtectClock=yes",
		"SystemCallFilter=@system-service", "SystemCallErrorNumber=EPERM", "SystemCallArchitectures=native", "UMask=0077",
		"IPAddressDeny=" + joinPlain(validate.ClosedNetworks), "IPAddressAllow=" + open, // the ports are up to local-ports.tmpl
		fmt.Sprintf("MemoryHigh=%dM", limits.High), fmt.Sprintf("MemoryMax=%dM", limits.Max), "TasksMax=256", "CPUWeight=50", "Nice=10",
		"OOMScoreAdjust=500", fmt.Sprintf("RuntimeMaxSec=%d", reviewReading+minutes*60+60),
	}, nil
}

// reviewRelay checks what the user of the workspace could have written itself.
type reviewRelay struct {
	job   reviewJob
	end   reviewEnd
	files int
	sent  map[string]bool // the names
	done  atomic.Bool
}

func (r *reviewRelay) run(from io.Reader, to io.Writer) error {
	if err := writeJSONFrame(to, siteops.FrameHead, r.job); err != nil {
		return receiverError(err)
	}
	r.sent = map[string]bool{}
	frames := siteops.NewFrameReader(from)
	var part reviewPart
	size, total, names, open, changes := 0, 0, 0, false, false
	for {
		kind, body, err := frames.Next()
		if err != nil {
			return errors.Join(errBrokenStream, err)
		}
		switch {
		case kind == siteops.FrameHead:
			part = reviewPart{}
			if err := proto.Decode(body, &part); err != nil {
				return errors.Join(errBrokenStream, err)
			}
			if part.Changes == (part.Path != "") || part.Changes && changes || !part.Changes && !reviewable(part.Path) {
				return errBrokenStream
			}
			changes = changes || part.Changes
			if !part.Changes {
				r.files++
				r.sent[part.Path] = true
				names += len(part.Path)
			}
			size, open = 0, true
		case kind == siteops.FrameData && open:
			size, total = size+len(body), total+len(body)
		case kind == siteops.FrameEnd:
			if err := proto.Decode(body, &r.end); err != nil {
				return errors.Join(errBrokenStream, err)
			}
			if r.end.Error != nil {
				return untrustedError(r.end.Error)
			}
			if !changes {
				return errBrokenStream
			}
			if _, _, err := frames.Next(); !errors.Is(err, io.EOF) { // or a writer that goes on waits for a reader forever
				return errors.Join(errBrokenStream, err)
			}
			r.done.Store(true)
			return receiverError(siteops.WriteFrame(to, siteops.FrameEnd, nil))
		default:
			return errBrokenStream
		}
		if size > reviewFileMax || total > reviewTotalMax+reviewFileMax || r.files > reviewFilesMax || names > reviewNamesMax {
			return errBrokenStream
		}
		if err := siteops.WriteFrame(to, kind, body); err != nil {
			return receiverError(err)
		}
	}
}

// cleanFindings makes plain text with limits of what a model said about code of strangers.
func cleanFindings(all []ops.ReviewFinding, sent map[string]bool) []ops.ReviewFinding {
	out := []ops.ReviewFinding{}
	for _, f := range all {
		if f.Problem = coding.PlainWords(f.Problem, maxProblemRunes); f.Problem == "" || len(out) == maxFindings {
			continue
		}
		f.File = strings.TrimPrefix(strings.TrimPrefix(f.File, reviewWork+"/"), "./")
		if inside, ok := strings.CutPrefix(f.File, "src/"); ok && sent[inside] && !sent[f.File] { // a project can have a folder of this name, too
			f.File = inside
		}
		if !sent[f.File] || coding.PlainWords(f.File, len(f.File)) != f.File { // else it would be a second field for any text
			f.File = ""
		}
		if f.Line < 0 || f.Line > 10_000_000 || f.File == "" {
			f.Line = 0
		}
		if !slices.Contains([]string{"serious", "medium", "small"}, f.Severity) {
			f.Severity = "medium"
		}
		out = append(out, f)
	}
	return out
}

func writeReviewEnd(to io.Writer, end reviewEnd) error {
	body, err := json.Marshal(end)
	if err != nil {
		return err
	}
	return siteops.WriteFrame(to, siteops.FrameEnd, body)
}
