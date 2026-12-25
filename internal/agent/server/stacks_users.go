package server

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"slices"
	"strings"
	"syscall"

	"bulwarkcp/internal/agent/exec"
	"bulwarkcp/internal/agent/fsx"
)

// Stack users have their own numbers, above those of useradd and below the usual sub-IDs.
const (
	firstStackUID, lastStackUID = 70000, 99999
	firstStackSubID             = 100_000_000
	stackSubIDs                 = 65536
	cronTabs                    = "/var/spool/cron/crontabs"
)

var stackNumbers = userNumbers{kind: "stacks", stack: true, counter: configDir + "/stack-uid", folders: stacksDir + "/*", first: firstStackUID, last: lastStackUID}

func (a *Agent) createStackUser(ctx context.Context, s stack) error {
	unlock, err := a.locks.lock(ctx, "stack-units")
	if err != nil {
		return err
	}
	defer unlock()
	return stackNumbers.addUser(ctx, s.user, s.home, "BulwarkCP stack") // giveSubIDs adds the sub-IDs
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
