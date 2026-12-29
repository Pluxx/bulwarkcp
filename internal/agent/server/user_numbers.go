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

	"bulwarkcp/internal/agent/exec"
	"bulwarkcp/internal/agent/fsx"
	"bulwarkcp/internal/agent/proto"
	"bulwarkcp/internal/render"
)

// userNumbers gives out the numbers of one kind of user, each only once: files that a deleted user left anywhere must never belong to
// a later one, and useradd alone would take the highest number again.
type userNumbers struct {
	kind        string
	stack       bool
	build       bool
	workspace   bool
	counter     string // file with the last number given out
	folders     string // pattern of the folders that belong to such users
	first, last int
}

// siteNumbers are inside the range of useradd, because containers often have no numbers above 65535. They begin far above the numbers
// that sites got from useradd in earlier versions.
var siteNumbers = userNumbers{kind: "sites", counter: configDir + "/site-uid", folders: render.SitesDir + "*/app", first: 20000, last: 59999}

// addUser creates a user with a group of the same number. The caller makes sure that only one runs at a time.
func (n userNumbers) addUser(ctx context.Context, name, home, comment string) error {
	uid, err := n.claim()
	if err != nil {
		return err
	}
	args := []string{"-K", "SUB_UID_COUNT=0", "-K", "SUB_GID_COUNT=0"}
	for _, kind := range []string{"UID", "GID"} {
		args = append(args, "-K", fmt.Sprintf("%s_MIN=%d", kind, n.first), "-K", fmt.Sprintf("%s_MAX=%d", kind, n.last))
	}
	_, err = exec.Run(ctx, exec.Cmd{Bin: exec.Useradd, Args: append(args,
		"--uid", strconv.Itoa(uid), "--user-group", "--no-create-home", "--home-dir", home, "--shell", "/usr/sbin/nologin",
		"--comment", comment, "--", name,
	)})
	if err != nil {
		return errors.Join(err, n.giveBack(uid))
	}
	return nil
}

// giveBack is for a number whose user nobody has worked as. It does nothing if there is such a user, or a later one. The caller makes
// sure that nobody else changes the counter.
func (n userNumbers) giveBack(uid int) error {
	last, err := os.ReadFile(n.counter)
	if err != nil {
		return err
	}
	if strings.TrimSpace(string(last)) != strconv.Itoa(uid) {
		return nil
	}
	if used, err := numberTaken(uid); err != nil || used {
		return err
	}
	return n.save(uid - 1)
}

func (n userNumbers) save(uid int) error {
	return fsx.WriteFile(n.counter, []byte(strconv.Itoa(uid)+"\n"), 0o644, 0)
}

func (n userNumbers) claim() (int, error) {
	last, err := os.ReadFile(n.counter)
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return 0, err
	}
	known, err := n.highestKnown()
	if err != nil {
		return 0, err
	}
	uid, err := n.next(string(last), known, numberTaken)
	if err != nil {
		return 0, err
	}
	if err := ensureConfigDir(configDir); err != nil {
		return 0, err
	}
	// Written before it is used: a number that is lost here is better than one used twice.
	return uid, n.save(uid)
}

// highestKnown looks at the users and at their folders, which may be left without one. 0: there are none.
func (n userNumbers) highestKnown() (int, error) {
	all, err := tenants()
	if err != nil {
		return 0, err
	}
	highest := n.highestOf(all)
	folders, err := filepath.Glob(n.folders)
	if err != nil {
		return 0, err
	}
	for _, folder := range folders {
		st, err := os.Lstat(folder)
		if errors.Is(err, fs.ErrNotExist) {
			continue
		}
		if err != nil {
			return 0, err
		}
		if uid := int(st.Sys().(*syscall.Stat_t).Uid); n.gives(uid) {
			highest = max(highest, uid)
		}
	}
	return highest, nil
}

func (n userNumbers) gives(uid int) bool { return n.first <= uid && uid <= n.last }

// highestOf leaves out the other kind: stacks of earlier versions have numbers from useradd, which can be among those of the sites.
func (n userNumbers) highestOf(all []tenant) int {
	highest := 0
	for _, t := range all {
		if t.stack == n.stack && t.build == n.build && t.workspace == n.workspace && n.gives(t.uid) {
			highest = max(highest, t.uid)
		}
	}
	return highest
}

// next refuses to guess when the counter is behind what exists: numbers of deleted users could be among the ones that are missing.
func (n userNumbers) next(last string, known int, taken func(int) (bool, error)) (int, error) {
	uid := n.first - 1
	if last = strings.TrimSpace(last); last != "" {
		given, err := strconv.Atoi(last)
		if err != nil || given < uid {
			return 0, fmt.Errorf("%s is damaged: %q", n.counter, last)
		}
		uid = given
	}
	if uid < known {
		return 0, proto.Errorf("failed", "%s is missing or too old: it must hold the highest user number that %s ever had, and %d is in use. "+
			"Bring it back from a backup, or write a number into it that is certainly high enough", n.counter, n.kind, known)
	}
	for uid++; uid <= n.last; uid++ {
		used, err := taken(uid)
		if err != nil {
			return 0, fmt.Errorf("look up the user number %d: %w", uid, err)
		}
		if !used {
			return uid, nil
		}
	}
	return 0, proto.Errorf("failed", "all user numbers for %s have been used", n.kind)
}

func numberTaken(id int) (bool, error) {
	_, err := user.LookupId(strconv.Itoa(id))
	if err == nil || !errors.As(err, new(user.UnknownUserIdError)) {
		return true, err
	}
	_, err = user.LookupGroupId(strconv.Itoa(id))
	if err == nil || !errors.As(err, new(user.UnknownGroupIdError)) {
		return true, err
	}
	return false, nil
}
