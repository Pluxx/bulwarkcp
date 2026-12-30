package main

import (
	"errors"
	"os"
	"os/user"
	"strconv"
	"syscall"

	"golang.org/x/sys/unix"
)

// becomePanelUser also keeps new files, such as a copy of the database, from everyone else.
func becomePanelUser() error {
	if os.Geteuid() != 0 {
		return errors.New("run this as root")
	}
	u, err := user.Lookup("bulwarkcp")
	if err != nil {
		return err
	}
	uid, uidErr := strconv.Atoi(u.Uid)
	gid, gidErr := strconv.Atoi(u.Gid)
	if err := errors.Join(uidErr, gidErr); err != nil {
		return err
	}
	syscall.Umask(0o077)
	return errors.Join(syscall.Setgroups([]int{gid}), syscall.Setgid(gid), syscall.Setuid(uid),
		unix.Prctl(unix.PR_SET_DUMPABLE, 0, 0, 0, 0)) // the panel runs as this user, too, and must not read keys out of this process
}
