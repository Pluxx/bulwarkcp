package server

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"time"

	"bulwarkcp/internal/agent/exec"
	"bulwarkcp/internal/agent/fsx"
	"bulwarkcp/internal/agent/ops"
	"bulwarkcp/internal/agent/proto"
)

const (
	stacksDir = "/srv/stacks"
	// stackMarks holds one empty file per stack user; the Docker unit starts only for users that have one.
	stackMarks   = "/etc/bulwarkcp/stacks"
	dockerUnit   = "bulwarkcp-docker.service"
	userUnitsDir = "/etc/systemd/user"
	noUserConfig = "/usr/lib/bulwarkcp/stack-config" // doesn't exist, and only root could create it
)

// renderDockerUnit is one unit for all stacks. It is owned by root, and renderUserManager keeps systemd from reading units
// or variables in the home folder, so nothing that runs in a stack can change how its daemon starts.
//
// Network: tested on Ubuntu 24.04 with kernel.apparmor_restrict_unprivileged_userns=1, passt 2024-02-20 and Docker 29.
// pasta with its implicit port driver works there and keeps the visitor's IP address. slirp4netns works too, but every
// visitor appears as 172.17.0.1; it keeps the address only with --userland-proxy=false, which needs the br_netfilter
// module on the server. User namespaces work because the apparmor package has profiles named rootlesskit and
// slirp4netns that allow them; rootlesskit must therefore stay at /usr/bin/rootlesskit.
func renderDockerUnit(net string) string {
	return `[Unit]
Description=Docker of the BulwarkCP stack user %u
ConditionPathExists=` + stackMarks + `/%u
StartLimitIntervalSec=120
StartLimitBurst=20

[Service]
Type=notify
NotifyAccess=all
Environment=PATH=/usr/sbin:/usr/bin:/sbin:/bin
Environment=DOCKERD_ROOTLESS_ROOTLESSKIT_NET=` + net + `
ExecStart=/usr/bin/dockerd-rootless.sh --log-driver=local
ExecReload=/bin/kill -s HUP $MAINPID
Restart=always
RestartSec=3
KillMode=mixed
Delegate=yes
OOMPolicy=continue
LimitNOFILE=infinity
LimitNPROC=infinity
TasksMax=infinity
`
}

// renderUserManager points the user's service manager away from the home folder: files in ~/.config/systemd/user and
// ~/.config/environment.d would be read before Docker starts. Docker's scopes live in the transient folder.
func renderUserManager(uid int) string {
	return "[Service]\nEnvironment=XDG_CONFIG_HOME=" + noUserConfig +
		"\nEnvironment=SYSTEMD_UNIT_PATH=/etc/systemd/user:/run/systemd/user:/usr/local/lib/systemd/user:/usr/lib/systemd/user:" +
		"/run/user/" + strconv.Itoa(uid) + "/systemd/transient\n"
}

const dockerWanted = "[Unit]\nWants=" + dockerUnit + "\n"

func renderStackLimits(l ops.Limits) string {
	return fmt.Sprintf("[Slice]\nMemoryMax=%dM\nMemorySwapMax=0\nCPUQuota=%d%%\nTasksMax=%d\n", l.MemoryMB, l.CPUPercent, l.Tasks)
}

func (s stack) limitsFile() string {
	return "/etc/systemd/system/" + s.slice() + ".d/50-bulwarkcp.conf"
}

func (s stack) userManagerFile() string {
	return "/etc/systemd/system/user@" + strconv.Itoa(s.uid) + ".service.d/50-bulwarkcp.conf"
}

// createStack makes sure that the user and its folder exist.
func (a *Agent) createStack(ctx context.Context, name string) (stack, error) {
	s, err := findStack(name)
	if isNotFound(err) {
		progress(ctx, "Creating the system user %s", s.user)
		if err := a.createStackUser(ctx, s); err != nil {
			return s, err
		}
		s, err = findStack(name)
	}
	if err != nil {
		return s, err
	}
	if err := s.giveSubIDs(ctx); err != nil {
		return s, err
	}
	for _, file := range []string{"/etc/subuid", "/etc/subgid"} {
		if _, _, err := subIDs(file, s.user); err != nil {
			return s, err
		}
	}
	return s, s.makeHome()
}

func (s stack) makeHome() error {
	if err := os.MkdirAll(stacksDir, 0o711); err != nil {
		return err
	}
	root, err := os.OpenRoot(stacksDir)
	if err != nil {
		return err
	}
	defer root.Close()
	if err := root.Mkdir(s.name, 0o750); err != nil && !errors.Is(err, fs.ErrExist) {
		return err
	}
	st, err := root.Lstat(s.name)
	if err != nil {
		return err
	}
	sys, ok := st.Sys().(*syscall.Stat_t)
	switch {
	case ok && st.IsDir() && int(sys.Uid) == s.uid:
		return nil
	case ok && st.IsDir() && sys.Uid == 0: // just made, here or in a call that was interrupted
		return root.Lchown(s.name, s.uid, s.gid)
	}
	return proto.Errorf("conflict", "%s exists and belongs to someone else", s.home)
}

// configureStack writes the root-owned part: limits, the shared Docker unit and the mark that lets the user run it.
func (a *Agent) configureStack(ctx context.Context, s stack, limits ops.Limits) (err error) {
	unlock, err := a.locks.lock(ctx, "stack-units")
	if err != nil {
		return err
	}
	defer unlock()
	network := "pasta"
	if !exists("/usr/bin/pasta") {
		network = "slirp4netns"
		progress(ctx, "Warning: passt is not installed, so apps can't see the IP addresses of their visitors")
	}
	files := []struct{ path, content string }{
		{s.limitsFile(), renderStackLimits(limits)},
		{s.userManagerFile(), renderUserManager(s.uid)},
		{userUnitsDir + "/" + dockerUnit, renderDockerUnit(network)},
		{userUnitsDir + "/default.target.d/50-" + strings.TrimSuffix(dockerUnit, ".service") + ".conf", dockerWanted},
		{stackMarks + "/" + s.user, "# This user runs a BulwarkCP stack.\n"},
	}
	var tx fsx.Txn
	defer func() {
		if err != nil {
			err = errors.Join(err, tx.Rollback())
		}
	}()
	for _, f := range files {
		if err := ensureConfigDir(filepath.Dir(f.path)); err != nil {
			return err
		}
		if _, err := tx.Write(f.path, []byte(f.content), 0o644, 0); err != nil {
			return err
		}
	}
	if err := denyJobs(&tx, s.user, true); err != nil {
		return err
	}
	if tx.Dirty {
		if err := systemctl(ctx, "daemon-reload"); err != nil {
			return err
		}
	}
	tx.Commit()
	return nil
}

func (s stack) env() []string {
	return []string{
		"HOME=" + s.home, "XDG_RUNTIME_DIR=" + s.runtimeDir(), "DBUS_SESSION_BUS_ADDRESS=unix:path=" + s.runtimeDir() + "/bus",
		"DOCKER_HOST=unix://" + s.runtimeDir() + "/docker.sock",
	}
}

// userSystemctl talks to the service manager of the stack user.
func (s stack) userSystemctl(ctx context.Context, args ...string) (string, error) {
	return exec.Run(ctx, exec.Cmd{Bin: exec.Systemctl, Args: append([]string{"--user", "--no-ask-password"}, args...), User: s.user, Env: s.env()})
}

func (s stack) daemonRuns(ctx context.Context) bool {
	_, err := s.userSystemctl(ctx, "is-active", "--quiet", dockerUnit)
	return err == nil
}

// startDaemon returns when Docker answers. A changed unit restarts it.
func (s stack) startDaemon(ctx context.Context) error {
	if _, err := exec.Run(ctx, exec.Cmd{Bin: exec.Loginctl, Args: []string{"enable-linger", s.user}}); err != nil {
		return err
	}
	if err := systemctl(ctx, "start", "user@"+strconv.Itoa(s.uid)+".service"); err != nil {
		return err
	}
	stale, err := s.userSystemctl(ctx, "show", "--property=NeedDaemonReload", "--value", dockerUnit)
	if err != nil {
		return err
	}
	if _, err := s.userSystemctl(ctx, "daemon-reload"); err != nil {
		return err
	}
	action := "start"
	if strings.TrimSpace(stale) == "yes" {
		action = "restart"
	}
	if !s.daemonRuns(ctx) {
		progress(ctx, "Starting Docker for this stack")
	}
	if _, err := s.userSystemctl(ctx, action, dockerUnit); err != nil {
		log, _ := exec.Run(ctx, exec.Cmd{Bin: exec.Journalctl, Args: []string{
			"--no-pager", "--quiet", "--output=cat", "--lines=15", "_UID=" + strconv.Itoa(s.uid), "_SYSTEMD_USER_UNIT=" + dockerUnit,
		}})
		return proto.Errorf("failed", "Docker did not start for this stack: %s", strings.TrimSpace(log))
	}
	if !s.daemonRuns(ctx) { // a condition that isn't met is not an error for systemctl
		return proto.Errorf("failed", "Docker did not start for this stack")
	}
	return nil
}

// stopDaemon ends the containers first, so that games can save their world.
func (s stack) stopDaemon(ctx context.Context) error {
	progress(ctx, "Restarting Docker for this stack, because it was updated")
	if _, err := s.compose(ctx, "stop"); err != nil {
		return err
	}
	_, err := s.userSystemctl(ctx, "stop", dockerUnit)
	return err
}

// outdatedStacks lists the stacks whose Docker was updated on disk but not restarted. Restarting is up to the user,
// because it interrupts the apps.
func outdatedStacks() []string {
	names := []string{}
	marks, err := os.ReadDir(stackMarks)
	if err != nil {
		return names // no stack yet
	}
	for _, mark := range marks {
		if s, err := findStack(strings.TrimPrefix(mark.Name(), "c_")); err == nil && s.outdated() {
			names = append(names, s.name)
		}
	}
	return names
}

func (s stack) outdated() bool {
	return runsReplacedFile("/sys/fs/cgroup/user.slice/"+s.slice()+"/user@"+strconv.Itoa(s.uid)+".service/app.slice/"+dockerUnit, "/proc")
}

// runsReplacedFile looks for a process in the cgroup whose program file is gone, which is what a package update leaves.
func runsReplacedFile(cgroup, proc string) bool {
	groups, _ := filepath.Glob(cgroup + "/*/cgroup.procs") // fails only on a bad pattern
	for _, group := range append(groups, cgroup+"/cgroup.procs") {
		pids, _ := os.ReadFile(group) // missing: nothing runs
		for pid := range strings.FieldsSeq(string(pids)) {
			var st syscall.Stat_t
			if syscall.Stat(proc+"/"+pid+"/exe", &st) == nil && st.Nlink == 0 {
				return true
			}
		}
	}
	return false
}

// shutDown keeps the files and the containers, but nothing runs any more, also not after a restart of the server.
func (s stack) shutDown(ctx context.Context) error {
	if s.daemonRuns(ctx) && dockerReady() == nil {
		if _, err := s.compose(ctx, "stop"); err != nil {
			progress(ctx, "The containers did not stop cleanly and will be killed: %v", err)
		}
	}
	return s.endProcesses(ctx)
}

// endProcesses stops the service manager of the user, and with it Docker. Without linger it doesn't start at boot.
func (s stack) endProcesses(ctx context.Context) error {
	if exists("/var/lib/systemd/linger/" + s.user) {
		if _, err := exec.Run(ctx, exec.Cmd{Bin: exec.Loginctl, Args: []string{"disable-linger", s.user}}); err != nil {
			return err
		}
	}
	uid := strconv.Itoa(s.uid)
	if err := systemctl(ctx, "stop", "user@"+uid+".service", "user-runtime-dir@"+uid+".service", s.slice()); err != nil {
		return err
	}
	return s.killAll(ctx)
}

// removeStack can run again after it was interrupted: the user goes last, and it is what says that the stack exists.
func (a *Agent) removeStack(ctx context.Context, s stack) error {
	if s.daemonRuns(ctx) && dockerReady() == nil {
		progress(ctx, "Stopping the containers")
		if _, err := s.compose(ctx, "down", "--volumes", "--remove-orphans", "--timeout", "30"); err != nil {
			progress(ctx, "The containers did not stop cleanly and will be killed: %v", err)
		}
	}
	if err := s.removeJobs(); err != nil {
		return err
	}
	if err := s.endProcesses(ctx); err != nil {
		return err
	}
	// The limits stay until nothing is left that they hold.
	if err := a.unconfigureStack(ctx, s); err != nil {
		return err
	}
	progress(ctx, "Removing the files")
	if err := s.removeLeftovers(); err != nil {
		return err
	}
	if err := s.removeHome(); err != nil {
		return fmt.Errorf("remove %s: %w", s.home, err)
	}
	return a.releaseTenant(ctx, s.user, func() error {
		_, err := exec.Run(ctx, exec.Cmd{Bin: exec.Userdel, Args: []string{"--", s.user}})
		return err
	})
}

func (a *Agent) unconfigureStack(ctx context.Context, s stack) error {
	unlock, err := a.locks.lock(ctx, "stack-units")
	if err != nil {
		return err
	}
	defer unlock()
	var tx fsx.Txn
	for _, path := range []string{stackMarks + "/" + s.user, s.limitsFile(), s.userManagerFile()} {
		if _, err := tx.Remove(path); err != nil {
			return errors.Join(err, tx.Rollback())
		}
	}
	if err := denyJobs(&tx, s.user, false); err != nil {
		return errors.Join(err, tx.Rollback())
	}
	tx.Commit()
	for _, path := range []string{s.limitsFile(), s.userManagerFile()} {
		if err := os.Remove(filepath.Dir(path)); err != nil && !errors.Is(err, fs.ErrNotExist) && !errors.Is(err, syscall.ENOTEMPTY) { // an administrator's files stay
			return err
		}
	}
	return systemctl(ctx, "daemon-reload")
}

// removeHome runs as root because most files belong to the user's sub-IDs. That is safe here, unlike elsewhere: no
// process of the stack is left that could swap a folder for a symlink, and os.Root doesn't leave the parent folder.
func (s stack) removeHome() error {
	root, err := os.OpenRoot(stacksDir)
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	defer root.Close()
	return root.RemoveAll(s.name)
}

// owns tells which user IDs are of the stack. A creation that was cut off may have left it without a range.
func (s stack) owns() (func(uid int) bool, error) {
	first, count, err := subIDs("/etc/subuid", s.user)
	if err == nil {
		return func(uid int) bool { return uid == s.uid || uid >= first && uid < first+count }, nil
	}
	text, readErr := os.ReadFile("/etc/subuid")
	if readErr != nil || strings.Contains("\n"+string(text), "\n"+s.user+":") {
		return nil, err
	}
	return func(uid int) bool { return uid == s.uid }, nil
}

// killAll ends every process of the user and its sub-IDs and fails if one stays.
func (s stack) killAll(ctx context.Context) error {
	owned, err := s.owns()
	if err != nil {
		return err
	}
	for range 100 {
		pids, err := processesOf(owned)
		if err != nil {
			return err
		}
		if len(pids) == 0 {
			return nil
		}
		for _, pid := range pids {
			_ = syscall.Kill(pid, syscall.SIGKILL)
		}
		if err := sleep(ctx, 100*time.Millisecond); err != nil {
			return err
		}
	}
	return errors.New("some processes of the stack could not be ended")
}

func processesOf(match func(uid int) bool) ([]int, error) {
	entries, err := os.ReadDir("/proc")
	if err != nil {
		return nil, err
	}
	var pids []int
	for _, e := range entries {
		pid, err := strconv.Atoi(e.Name())
		if err != nil {
			continue
		}
		status, err := os.ReadFile("/proc/" + e.Name() + "/status")
		if err != nil {
			continue // ended meanwhile
		}
		if _, rest, ok := strings.Cut(string(status), "\nUid:"); ok {
			line, _, _ := strings.Cut(rest, "\n")
			for field := range strings.FieldsSeq(line) {
				if uid, err := strconv.Atoi(field); err == nil && match(uid) {
					pids = append(pids, pid)
					break
				}
			}
		}
	}
	return pids, nil
}

// subIDs returns the user's range in /etc/subuid or /etc/subgid. It must not contain a real account.
func subIDs(file, username string) (first, count int, err error) {
	f, err := os.Open(file)
	if err != nil {
		return 0, 0, err
	}
	defer f.Close()
	return findSubIDs(bufio.NewScanner(f), file, username)
}

func findSubIDs(lines *bufio.Scanner, file, username string) (first, count int, err error) {
	for lines.Scan() {
		fields := strings.Split(strings.TrimSpace(lines.Text()), ":")
		if len(fields) != 3 || fields[0] != username {
			continue
		}
		first, err1 := strconv.Atoi(fields[1])
		count, err2 := strconv.Atoi(fields[2])
		if err1 == nil && err2 == nil && first >= 100000 && count >= 65536 {
			return first, count, nil
		}
	}
	if err := lines.Err(); err != nil {
		return 0, 0, err
	}
	return 0, 0, proto.Errorf("failed", "%s has no usable range for %s", file, username)
}

// usedMemory leaves out the file cache that the kernel can drop at once; right after a pull that is most of the total.
func usedMemory(cgroup string) int64 {
	current, err := os.ReadFile(cgroup + "/memory.current")
	if err != nil {
		return 0 // nothing runs
	}
	total, _ := strconv.ParseInt(strings.TrimSpace(string(current)), 10, 64)
	stat, _ := os.ReadFile(cgroup + "/memory.stat")
	_, rest, _ := strings.Cut(string(stat), "\ninactive_file ")
	line, _, _ := strings.Cut(rest, "\n")
	cache, _ := strconv.ParseInt(line, 10, 64)
	return max(0, total-cache)
}

func isNotFound(err error) bool {
	var e *proto.Error
	return errors.As(err, &e) && e.Code == "not_found"
}
