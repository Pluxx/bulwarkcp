package server

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"os/user"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"time"

	"bulwarkcp/internal/agent/exec"
	"bulwarkcp/internal/agent/fsx"
	"bulwarkcp/internal/agent/ops"
	"bulwarkcp/internal/agent/proto"
	"bulwarkcp/internal/agent/siteops"
	"bulwarkcp/internal/agent/validate"
	"bulwarkcp/internal/coding"
)

// Coding agents, see ADR 044: a workspace is a Linux user with a folder, a console is a unit with a terminal that goes on without the
// panel. Neither has a file of its own outside the workspace, so nothing is left to clean up when one ends.

// Between the numbers of nobody and those of builds.
var workspaceNumbers = userNumbers{
	kind: "workspaces", workspace: true, counter: configDir + "/workspace-uid", folders: siteops.WorkspaceDir("*") + "/home", first: 65600, last: 65999,
}

type workspace struct {
	name, user, dir string
	uid, gid        int
}

func findWorkspace(name string) (workspace, error) {
	w := workspace{name: name, user: "a_" + name, dir: siteops.WorkspaceDir(name)}
	u, err := user.Lookup(w.user)
	if _, missing := errors.AsType[user.UnknownUserError](err); missing {
		return w, proto.Errorf("not_found", "there is no workspace %s", name)
	}
	if err != nil {
		return w, err
	}
	uid, err1 := strconv.Atoi(u.Uid)
	gid, err2 := strconv.Atoi(u.Gid)
	if err1 != nil || err2 != nil || !workspaceNumbers.gives(uid) || u.HomeDir != w.dir {
		return w, proto.Errorf("conflict", "the system user %s exists but does not belong to a workspace", w.user)
	}
	w.uid, w.gid = uid, gid
	return w, nil
}

func (a *Agent) CodingWorkspaceCreate(ctx context.Context, in ops.CodingWorkspaceCreateIn) (out ops.CodingWorkspaceCreateOut, err error) {
	unlock, err := a.locks.lock(ctx, codingLock)
	if err != nil {
		return out, err
	}
	defer unlock()
	w, err := findWorkspace(in.Name)
	if isNotFound(err) {
		if err := workspaceNumbers.addUser(ctx, w.user, w.dir, "BulwarkCP workspace"); err != nil {
			return out, err
		}
		w, err = findWorkspace(in.Name)
	}
	if err != nil {
		return out, err
	}
	if err := w.makeFolders(); err != nil {
		return out, err
	}
	var tx fsx.Txn
	if err := denyJobs(&tx, w.user, true); err != nil {
		return out, errors.Join(err, tx.Rollback())
	}
	tx.Commit()
	return out, a.closeWorkspacePorts(ctx) // before anything runs in it
}

func (a *Agent) closeWorkspacePorts(ctx context.Context) error {
	unlock, err := a.lockLocalPorts(ctx)
	if err != nil {
		return err
	}
	defer unlock()
	return syncLocalPorts(ctx)
}

func (w workspace) makeFolders() error {
	if err := os.MkdirAll(filepath.Dir(w.dir), 0o711); err != nil {
		return err
	}
	return errors.Join(
		ensureFolder(w.dir, 0o750, 0, w.gid),
		ensureFolder(w.dir+"/home", 0o700, w.uid, w.gid),
		ensureFolder(w.dir+"/work", 0o700, w.uid, w.gid),
		w.leadToKeys(),
	)
}

// leadToKeys: ssh looks for its files in the home folder of the account, whatever HOME says. So does the server's sshd: there, .ssh has
// to stay a folder of root, or a hijacked agent lets others sign in as its user, outside of the sandbox. It only names the real files.
func (w workspace) leadToKeys() error {
	dir, own := w.dir+"/.ssh", w.dir+"/home/.ssh"
	if st, err := os.Lstat(dir); err == nil && !st.IsDir() { // a link to the user's folder, made by 0.1.14
		if err := os.Remove(dir); err != nil {
			return err
		}
	}
	if err := ensureFolder(dir, 0o750, 0, w.gid); err != nil {
		return err
	}
	for _, key := range []string{"id_ed25519", "id_ecdsa", "id_rsa"} {
		for _, name := range []string{key, key + ".pub"} {
			if err := os.Symlink("../home/.ssh/"+name, dir+"/"+name); err != nil && !errors.Is(err, fs.ErrExist) {
				return err
			}
		}
	}
	config := "# Managed by BulwarkCP. Your own settings belong in the included file.\nInclude " + own + "/config\nHost *\n    UserKnownHostsFile " + own + "/known_hosts\n"
	return fsx.WriteFile(dir+"/config", []byte(config), 0o640, w.gid)
}

// closeKeyLinks replaces the links of 0.1.14 on an update: consoles go on meanwhile, so no start of one would do it.
func closeKeyLinks() error {
	links, err := filepath.Glob(siteops.WorkspaceDir("*") + "/.ssh")
	if err != nil {
		return err
	}
	var problems []error
	for _, link := range links {
		if st, err := os.Lstat(link); err != nil || st.IsDir() {
			continue
		}
		w, err := findWorkspace(filepath.Base(filepath.Dir(link)))
		if err == nil {
			err = w.leadToKeys()
		} else { // left behind by a workspace that is gone
			err = os.Remove(link)
		}
		problems = append(problems, err)
	}
	return errors.Join(problems...)
}

// CodingWorkspaceDelete can run again after it was cut off: the user goes last.
func (a *Agent) CodingWorkspaceDelete(ctx context.Context, in ops.CodingWorkspaceDeleteIn) (out ops.CodingWorkspaceDeleteOut, err error) {
	unlock, err := a.locks.lock(ctx, codingLock)
	if err != nil {
		return out, err
	}
	defer unlock()
	w, err := findWorkspace(in.Name)
	if isNotFound(err) {
		return out, nil
	}
	if err != nil {
		return out, err
	}
	progress(ctx, "Ending the consoles")
	if err := systemctl(ctx, "stop", siteops.WorkspaceSlice(w.name)); err != nil {
		return out, err
	}
	if err := w.endProcesses(ctx); err != nil {
		return out, err
	}
	progress(ctx, "Removing the files")
	if err := w.removeFiles(); err != nil {
		return out, err
	}
	var tx fsx.Txn
	if err := denyJobs(&tx, w.user, false); err != nil {
		return out, errors.Join(err, tx.Rollback())
	}
	tx.Commit()
	return out, a.releaseTenant(ctx, w.user, func() error {
		_, err := exec.Run(ctx, exec.Cmd{Bin: exec.Userdel, Args: []string{"--", w.user}})
		return err
	})
}

func (w workspace) endProcesses(ctx context.Context) error {
	for deadline := time.Now().Add(killTimeout); time.Now().Before(deadline); {
		pids, err := processesOf(func(uid int) bool { return uid == w.uid })
		if err != nil || len(pids) == 0 {
			return err
		}
		for _, pid := range pids {
			_ = syscall.Kill(pid, syscall.SIGKILL)
		}
		if err := sleep(ctx, startPoll); err != nil {
			return err
		}
	}
	return errors.New("some processes of the workspace could not be ended")
}

func (w workspace) removeFiles() error {
	root, err := os.OpenRoot(filepath.Dir(w.dir))
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	defer root.Close()
	return root.RemoveAll(w.name)
}

func consoleUnit(id int64) string { return fmt.Sprintf("bulwarkcp-coding-%d.service", id) }

func (a *Agent) CodingConsoleStart(ctx context.Context, in ops.CodingConsoleStartIn) (out ops.CodingConsoleStartOut, err error) {
	unlock, err := a.locks.lock(ctx, codingLock) // one after another, so that the limits hold
	if err != nil {
		return out, err
	}
	defer unlock()
	w, err := findWorkspace(in.Workspace)
	if err != nil {
		return out, err
	}
	if err := w.leadToKeys(); err != nil { // for workspaces from before 0.1.14
		return out, err
	}
	tool, _ := coding.Find(in.Tool)
	if !toolInstalled(tool) {
		return out, proto.Errorf("not_found", "%s is not installed", tool.Name)
	}
	awake, err := awakeConsoles()
	if err != nil {
		return out, err
	}
	for _, c := range awake {
		if c.ID == in.ID {
			return out, nil
		}
	}
	if err := a.closeWorkspacePorts(ctx); err != nil { // in case it failed when the workspace was made
		return out, err
	}
	memory, err := readMemory()
	if err != nil {
		return out, err
	}
	limits, err := consoleRoom(memory, len(awake)+int(a.reviews.Load()))
	if err != nil {
		return out, err
	}
	if err := systemctl(ctx, "set-property", "--runtime", siteops.CodingSlice, fmt.Sprintf("MemoryMax=%dM", limits.All)); err != nil {
		return out, err
	}
	resume := ""
	if in.Resume {
		resume = strings.Join(tool.Continue, " ")
	}
	args := []string{
		"start", w.name, strconv.FormatInt(in.ID, 10), in.Folder, strconv.Itoa(in.SleepMinutes), siteops.SearchPath(),
		strings.Join(tool.Command, " "), resume, tool.Task,
	}
	// Only now is it certain that the task is for this start: a leftover would begin at some later one.
	if err := consoleTask(ctx, in); err != nil {
		return out, err
	}
	if err := exec.Detach(ctx, consoleUnit(in.ID), exec.Cmd{Bin: exec.CodingConsole, Args: args}, siteops.WorkspaceSandbox(w.name, limits)...); err != nil {
		in.Task = ""
		return out, errors.Join(err, consoleTask(context.WithoutCancel(ctx), in))
	}
	out.Started = true
	return out, nil
}

func consoleTask(ctx context.Context, in ops.CodingConsoleStartIn) error {
	_, err := asSite[struct{}](ctx, validate.WorkspaceMark+in.Workspace, opConsoleTask, in)
	return err
}

// consoleRoom keeps the sites and databases from being pushed out of memory.
func consoleRoom(memory memoryRoom, awake int) (coding.Limits, error) {
	total, available := int(memory.total>>20), int(memory.available>>20)
	limits := coding.LimitsFor(total)
	switch {
	case total < coding.MinMemory:
		return limits, proto.Errorf("conflict", "coding agents need a server with at least 2 GB of memory")
	case awake >= limits.Awake:
		return limits, proto.Errorf("conflict", "%d consoles are awake, which is the limit for the memory of this server. Put one to sleep first", awake)
	case available < limits.Reserve:
		return limits, proto.Errorf("conflict", "only %d MB of memory are available, and a console starts only when there are %d MB. Put another one to sleep, or stop something else", available, limits.Reserve)
	}
	return limits, nil
}

func (a *Agent) CodingConsoleStop(_ context.Context, in ops.CodingConsoleStopIn) (out ops.CodingConsoleStopOut, err error) {
	return out, exec.Stop(consoleUnit(in.ID))
}

func (a *Agent) CodingStopAll(ctx context.Context, _ ops.CodingStopAllIn) (out ops.CodingStopAllOut, err error) {
	unlock, err := a.locks.lock(ctx, codingLock)
	if err != nil {
		return out, err
	}
	defer unlock()
	return out, systemctl(ctx, "stop", siteops.CodingSlice)
}

// CodingConsoleView starts what draws the console on a terminal of the panel. It ends with the panel, the console doesn't.
func (a *Agent) CodingConsoleView(ctx context.Context, in ops.CodingConsoleViewIn) (out ops.CodingConsoleViewOut, err error) {
	w, err := findWorkspace(in.Workspace)
	if err != nil {
		return out, err
	}
	memory, err := readMemory()
	if err != nil {
		return out, err
	}
	device := "/dev/pts/" + strconv.Itoa(in.Terminal)
	release, err := holdTerminal(device)
	if err != nil {
		return out, err
	}
	defer release()
	limits := coding.LimitsFor(int(memory.total >> 20))
	props := append(siteops.WorkspaceSandbox(w.name, limits), terminalProps(device)...)
	args := []string{"view", w.name, strconv.FormatInt(in.ID, 10)}
	return out, exec.Detach(ctx, terminalUnit(in.Terminal), exec.Cmd{Bin: exec.CodingConsole, Args: args}, props...)
}

func (a *Agent) CodingStatus(ctx context.Context, _ ops.CodingStatusIn) (out ops.CodingStatusOut, err error) {
	for _, tool := range coding.Tools {
		version, err := toolVersion(ctx, tool)
		if err != nil {
			return out, err
		}
		out.Tools = append(out.Tools, ops.CodingTool{ID: tool.ID, Version: version})
	}
	memory, err := readMemory()
	if err != nil {
		return out, err
	}
	out.TotalMB, out.AvailableMB = int(memory.total>>20), int(memory.available>>20)
	out.Consoles, err = awakeConsoles()
	for i := range out.Consoles {
		c := &out.Consoles[i]
		readNotes(siteops.WorkspaceDir(c.Workspace)+"/home", c, time.Now())
	}
	return out, err
}

// awakeConsoles reads the kernel's list of control groups, which needs neither systemd nor another process.
func awakeConsoles() ([]ops.CodingConsole, error) {
	return consolesBelow(cgroupRoot + siteops.CodingSlice)
}

func consolesBelow(slice string) ([]ops.CodingConsole, error) {
	found := []ops.CodingConsole{}
	groups, err := filepath.Glob(slice + "/bulwarkcpcoding-*.slice/bulwarkcp-coding-*.service")
	if err != nil {
		return nil, err
	}
	for _, group := range groups {
		id, err := strconv.ParseInt(strings.TrimSuffix(strings.TrimPrefix(filepath.Base(group), "bulwarkcp-coding-"), ".service"), 10, 64)
		if err != nil {
			continue
		}
		stat, err := os.ReadFile(group + "/memory.stat")
		if errors.Is(err, fs.ErrNotExist) || errors.Is(err, syscall.ENODEV) { // ended meanwhile
			continue
		}
		if err != nil {
			return nil, err
		}
		name := siteops.SliceWorkspace(filepath.Base(filepath.Dir(group)))
		found = append(found, ops.CodingConsole{ID: id, Workspace: name, MemoryMB: int(ownMemory(string(stat)) >> 20)})
	}
	return found, nil
}

// ownMemory leaves out the cache of files, which the kernel gives back on demand.
func ownMemory(stat string) (sum int64) {
	for line := range strings.Lines(stat) {
		key, value, _ := strings.Cut(strings.TrimSpace(line), " ")
		switch key {
		case "anon", "shmem", "kernel":
			n, _ := strconv.ParseInt(value, 10, 64)
			sum += n
		}
	}
	return sum
}
