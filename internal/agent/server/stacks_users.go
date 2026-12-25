package server

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"os/user"
	"slices"
	"strconv"
	"strings"
	"syscall"

	"bulwarkcp/internal/agent/exec"
	"bulwarkcp/internal/agent/fsx"
	"bulwarkcp/internal/agent/proto"
)

// Stack users have their own numbers, above those of useradd and below the usual sub-IDs. No number is given out twice,
// so files that a deleted stack left anywhere never belong to a later one.
const (
	firstStackUID, lastStackUID = 70000, 99999
	firstStackSubID             = 100_000_000
	stackSubIDs                 = 65536
	stackCounter                = "/etc/bulwarkcp/stack-uid" // the last number given out
	cronTabs                    = "/var/spool/cron/crontabs"
)

func (a *Agent) createStackUser(ctx context.Context, s stack) error {
	unlock, err := a.locks.lock(ctx, "stack-units")
	if err != nil {
		return err
	}
	defer unlock()
	last, err := os.ReadFile(stackCounter)
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	uid, err := nextStackUID(string(last), func(id int) bool {
		_, userErr := user.LookupId(strconv.Itoa(id))
		_, groupErr := user.LookupGroupId(strconv.Itoa(id))
		return userErr == nil || groupErr == nil
	})
	if err != nil {
		return err
	}
	if err := ensureConfigDir("/etc/bulwarkcp"); err != nil {
		return err
	}
	// Written first: a number that is lost here is better than one used twice.
	if err := fsx.WriteFile(stackCounter, []byte(strconv.Itoa(uid)+"\n"), 0o644, 0); err != nil {
		return err
	}
	args := []string{"-K", "SUB_UID_COUNT=0", "-K", "SUB_GID_COUNT=0"} // giveSubIDs does it
	for _, kind := range []string{"UID", "GID"} {
		args = append(args, "-K", fmt.Sprintf("%s_MIN=%d", kind, firstStackUID), "-K", fmt.Sprintf("%s_MAX=%d", kind, lastStackUID))
	}
	_, err = exec.Run(ctx, exec.Cmd{Bin: exec.Useradd, Args: append(args,
		"--uid", strconv.Itoa(uid), "--user-group", "--no-create-home", "--home-dir", s.home, "--shell", "/usr/sbin/nologin",
		"--comment", "BulwarkCP stack", "--", s.user,
	)})
	return err
}

func nextStackUID(last string, taken func(int) bool) (int, error) {
	uid := firstStackUID - 1
	if last = strings.TrimSpace(last); last != "" {
		n, err := strconv.Atoi(last)
		if err != nil || n < uid {
			return 0, fmt.Errorf("%s is damaged: %q", stackCounter, last)
		}
		uid = n
	}
	for uid++; uid <= lastStackUID; uid++ {
		if !taken(uid) {
			return uid, nil
		}
	}
	return 0, proto.Errorf("failed", "all user numbers for stacks have been used")
}

// giveSubIDs derives the range from the uid, so that it is as unique.
func (s stack) giveSubIDs(ctx context.Context) error {
	if s.uid < firstStackUID || s.uid > lastStackUID { // made by an earlier version
		return nil
	}
	first := firstStackSubID + (s.uid-firstStackUID)*stackSubIDs
	span := fmt.Sprintf("%d-%d", first, first+stackSubIDs-1)
	var args []string
	for file, flag := range map[string]string{"/etc/subuid": "--add-subuids", "/etc/subgid": "--add-subgids"} {
		if _, _, err := subIDs(file, s.user); err != nil {
			args = append(args, flag, span)
		}
	}
	if len(args) == 0 {
		return nil
	}
	_, err := exec.Run(ctx, exec.Cmd{Bin: exec.Usermod, Args: append(args, "--", s.user)})
	return err
}

// denyJobs keeps the user from leaving work with cron or at, which would run outside the stack's limits.
func denyJobs(tx *fsx.Txn, username string, deny bool) error {
	for _, file := range []string{"/etc/cron.deny", "/etc/at.deny"} {
		text, err := os.ReadFile(file)
		missing := errors.Is(err, fs.ErrNotExist)
		if err != nil && !missing {
			return err
		}
		// Without at.deny only root may use at. Creating it would let everybody else in.
		if missing && (!deny || file == "/etc/at.deny") {
			continue
		}
		if next := withLine(string(text), username, deny); next != string(text) {
			if _, err := tx.Write(file, []byte(next), 0o644, 0); err != nil {
				return err
			}
		}
	}
	return nil
}

func withLine(text, line string, present bool) string {
	lines := strings.Fields(text) // these files hold one name per line
	if slices.Contains(lines, line) == present {
		return text
	}
	if present {
		lines = append(lines, line)
	} else {
		lines = slices.DeleteFunc(lines, func(l string) bool { return l == line })
	}
	if len(lines) == 0 {
		return ""
	}
	return strings.Join(lines, "\n") + "\n"
}

// removeJobs takes away the crontab, which cron would go on running until the user is gone.
func (s stack) removeJobs() error {
	if err := os.Remove(cronTabs + "/" + s.user); err != nil && !errors.Is(err, fs.ErrNotExist) {
		return fmt.Errorf("remove the crontab: %w", err)
	}
	return nil
}

// removeLeftovers clears the folders that every user can write to. The agent has private ones, hence the way through
// the first process.
func (s stack) removeLeftovers() error {
	first, count, err := subIDs("/etc/subuid", s.user)
	if err != nil {
		return err
	}
	owned := func(uid int) bool { return uid == s.uid || uid >= first && uid < first+count }
	for _, dir := range []string{"/tmp", "/var/tmp", "/dev/shm", "/var/spool/cron/atjobs"} {
		if err := removeOwned("/proc/1/root"+dir, owned); err != nil {
			return fmt.Errorf("clean %s: %w", dir, err)
		}
	}
	return nil
}

// removeOwned looks at the entries of dir itself. Those of the user go with everything in them.
func removeOwned(dir string, owned func(uid int) bool) error {
	root, err := os.OpenRoot(dir)
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	defer root.Close()
	entries, err := fs.ReadDir(root.FS(), ".")
	if err != nil {
		return err
	}
	for _, e := range entries {
		st, err := root.Lstat(e.Name())
		if err != nil {
			continue // gone meanwhile
		}
		if sys, ok := st.Sys().(*syscall.Stat_t); !ok || !owned(int(sys.Uid)) {
			continue
		}
		if err := root.RemoveAll(e.Name()); err != nil {
			return err
		}
	}
	return nil
}
