package exec

import (
	"errors"
	"fmt"
	"io"
	"io/fs"
	"math"
	"os"
	"os/exec"
	"runtime"
	"strconv"
	"strings"
	"syscall"
	"time"
	"unsafe"

	"golang.org/x/sys/unix"
)

// A process that already runs as another user but has not reached its program yet can be stopped by that user. If that were the
// agent's own fork, Go would wait for it inside Start, where no deadline applies, and the whole agent would freeze at its next garbage
// collection. So Start only waits for a second copy of this program, which is still root, and that one changes the user: a stage.

const stageCommand = "as-user" // the first argument of the copy

const (
	stageReport = 3 // the descriptor for an error, closed by a successful exec
	stageArgs   = 5 // parent, uid, gid, folder, program
	exitStage   = 126
	maxID       = math.MaxInt32 // the kernel takes -1 as "leave it" and cuts longer numbers off
)

// stage is what the agent keeps of its other half.
type stage struct{ read, write *os.File }

// asUser turns a command into a call of the stage. The folder is entered later with the rights of the user, who may control the path.
func asUser(cmd *exec.Cmd, id identity) (*stage, error) {
	read, write, err := os.Pipe()
	if err != nil {
		return nil, err
	}
	args := []string{Self.path, stageCommand, strconv.Itoa(os.Getpid()), strconv.Itoa(id.uid), strconv.Itoa(id.gid), cmd.Dir}
	cmd.Args = append(args, cmd.Args...)
	cmd.Path = "/proc/self/exe" // the same version, also while an update replaces the file
	cmd.Dir = "/"
	cmd.ExtraFiles = []*os.File{write}
	return &stage{read: read, write: write}, nil
}

func (s *stage) started() { _ = s.write.Close() }

func (s *stage) close() {
	_ = s.write.Close()
	_ = s.read.Close()
}

// failure is why the program never ran, or nil. It is asked after the process has ended.
func (s *stage) failure() error {
	_ = s.read.SetReadDeadline(time.Now().Add(time.Second))
	text, _ := io.ReadAll(io.LimitReader(s.read, 8192))
	if len(text) == 0 {
		return nil // what the process returned tells the rest
	}
	return parseFailure(string(text))
}

// parseFailure returns the error that Start would have given, so that callers still see what is missing or forbidden.
func parseFailure(text string) error {
	number, rest, _ := strings.Cut(text, " ")
	op, path, _ := strings.Cut(rest, " ")
	errno, err := strconv.Atoi(number)
	if err != nil || errno <= 0 {
		return errors.New("a program could not be started")
	}
	return &fs.PathError{Op: op, Path: path, Err: syscall.Errno(errno)}
}

type stageError struct {
	op, path string
	err      error
}

func (e *stageError) Error() string { return fmt.Sprintf("%s %s: %v", e.op, e.path, e.err) }

func (e *stageError) report() string {
	var errno syscall.Errno
	if !errors.As(e.err, &errno) {
		errno = syscall.EINVAL
	}
	return fmt.Sprintf("%d %s %s", int(errno), e.op, e.path)
}

// Here and not in main, the stage doesn't wait until the packages of the agent are ready, which takes three times as long as the rest.
func init() {
	if len(os.Args) > 1 && os.Args[1] == stageCommand {
		runStage(os.Args[2:])
	}
}

// runStage gives up root and becomes the program. It never returns.
func runStage(args []string) {
	runtime.LockOSThread() // capabilities belong to a thread
	unix.CloseOnExec(stageReport)
	failed := becomeUser(args)
	_, _ = unix.Write(stageReport, []byte(failed.report()))
	os.Exit(exitStage)
}

func becomeUser(args []string) *stageError {
	if len(args) < stageArgs {
		return &stageError{"start", "", syscall.EINVAL}
	}
	var numbers [3]int
	for i := range numbers {
		n, err := strconv.Atoi(args[i])
		if err != nil || n <= 0 || n > maxID {
			return &stageError{"start", args[i], syscall.EINVAL}
		}
		numbers[i] = n
	}
	parent, uid, gid, dir, command := numbers[0], numbers[1], numbers[2], args[3], args[4:]
	if err := dropRoot(uid, gid); err != nil {
		return err
	}
	// The change of the user has cleared this. It must be set again before the look at the parent.
	if err := unix.Prctl(unix.PR_SET_PDEATHSIG, uintptr(syscall.SIGKILL), 0, 0, 0); err != nil {
		return &stageError{"prctl", "PR_SET_PDEATHSIG", err}
	}
	if os.Getppid() != parent {
		return &stageError{"start", command[0], syscall.ESRCH}
	}
	if err := syscall.Chdir(dir); err != nil {
		return &stageError{"chdir", dir, err}
	}
	return &stageError{"fork/exec", command[0], syscall.Exec(command[0], command, os.Environ())} //nolint:gosec // from run
}

// dropRoot leaves one capability, see helperCapability. Until the exec the user can stop or kill this process, but not look into it:
// it lacks the capability, which every thread has to keep for that, those of the Go runtime too. A process that can't be dumped is closed
// as well, but the kernel sets that back to fs.suid_dumpable when the user changes.
func dropRoot(uid, gid int) *stageError {
	steps := []struct {
		name string
		do   func() error
	}{
		{"PR_SET_DUMPABLE", func() error { return unix.Prctl(unix.PR_SET_DUMPABLE, 0, 0, 0, 0) }},
		{"PR_SET_KEEPCAPS", keepCapabilities},
		{"setgroups", func() error { return syscall.Setgroups(nil) }},
		{"setresgid", func() error { return syscall.Setresgid(gid, gid, gid) }},
		{"setresuid", func() error { return syscall.Setresuid(uid, uid, uid) }},
		{"capset", keepOnlyHelperCapability},
		{"PR_CAP_AMBIENT", func() error {
			return unix.Prctl(unix.PR_CAP_AMBIENT, unix.PR_CAP_AMBIENT_RAISE, helperCapability, 0, 0)
		}},
	}
	for _, step := range steps {
		if err := step.do(); err != nil {
			return &stageError{"start", step.name, err}
		}
	}
	return nil
}

func keepOnlyHelperCapability() error {
	var data [2]unix.CapUserData
	mark := uint32(1) << (helperCapability % 32)
	data[helperCapability/32] = unix.CapUserData{Effective: mark, Permitted: mark, Inheritable: mark}
	header := unix.CapUserHeader{Version: unix.LINUX_CAPABILITY_VERSION_3}
	return onAllThreads(unix.SYS_CAPSET, uintptr(unsafe.Pointer(&header)), uintptr(unsafe.Pointer(&data[0]))) //nolint:gosec // how capset takes them
}

func keepCapabilities() error { return onAllThreads(unix.SYS_PRCTL, unix.PR_SET_KEEPCAPS, 1) }

//go:uintptrescapes
func onAllThreads(call, a, b uintptr) error {
	if _, _, errno := syscall.AllThreadsSyscall(call, a, b, 0); errno != 0 {
		return errno
	}
	return nil
}
