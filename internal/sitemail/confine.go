package sitemail

import (
	"errors"
	"fmt"
	"os"
	"runtime/debug"
	"syscall"
	"unsafe"

	"golang.org/x/sys/unix"
)

// hide keeps the password and the message out of core dumps, away from other processes, and out of the trace of a crash.
func hide() error {
	debug.SetTraceback("none")
	debug.SetMemoryLimit(40 << 20) // of what the unit allows
	debug.SetGCPercent(50)
	return unix.Prctl(unix.PR_SET_DUMPABLE, 0, 0, 0, 0)
}

const dnsPort = 53

// What linux/landlock.h defines and golang.org/x/sys doesn't have yet.
type (
	landlockRuleset struct{ fs, net uint64 }
	landlockPort    struct{ allowed, port uint64 }
)

const landlockRulePort = 2

// onlyTo gives up every TCP port but that of the provider and of DNS, for good, before anything of the site is read. systemd filters
// addresses only. Without this protection nothing is sent.
func onlyTo(port int) error {
	version, _, errno := unix.Syscall(unix.SYS_LANDLOCK_CREATE_RULESET, 0, 0, unix.LANDLOCK_CREATE_RULESET_VERSION)
	if errno != 0 || version < 4 {
		return refuse("The kernel of this server is too old to confine the mail program, so nothing was sent. It needs Landlock with rules for ports (Linux 6.7).")
	}
	attr := landlockRuleset{net: unix.LANDLOCK_ACCESS_NET_BIND_TCP | unix.LANDLOCK_ACCESS_NET_CONNECT_TCP}
	set, _, errno := unix.Syscall(unix.SYS_LANDLOCK_CREATE_RULESET, uintptr(unsafe.Pointer(&attr)), unsafe.Sizeof(attr), 0) //nolint:gosec // a system call without a wrapper
	if errno != 0 {
		return fmt.Errorf("confine the network: %w", errno)
	}
	defer unix.Close(int(set))
	for _, p := range []int{port, dnsPort} {
		rule := landlockPort{allowed: unix.LANDLOCK_ACCESS_NET_CONNECT_TCP, port: uint64(p)}                                                      //nolint:gosec // checked by Relay.Check
		if _, _, errno := unix.Syscall6(unix.SYS_LANDLOCK_ADD_RULE, set, landlockRulePort, uintptr(unsafe.Pointer(&rule)), 0, 0, 0); errno != 0 { //nolint:gosec // as above
			return fmt.Errorf("confine the network to port %d: %w", p, errno)
		}
	}
	for _, call := range [][4]uintptr{{unix.SYS_PRCTL, unix.PR_SET_NO_NEW_PRIVS, 1, 0}, {unix.SYS_LANDLOCK_RESTRICT_SELF, set, 0, 0}} {
		if _, _, errno := syscall.AllThreadsSyscall(call[0], call[1], call[2], call[3]); errno != 0 {
			return fmt.Errorf("confine the network: %w", errno)
		}
	}
	return nil
}

// peerUID is the user who connected, as the kernel says.
func peerUID(f *os.File) (int, error) {
	cred, err := unix.GetsockoptUcred(int(f.Fd()), unix.SOL_SOCKET, unix.SO_PEERCRED)
	if err != nil {
		return 0, err
	}
	if cred.Uid == 0 {
		return 0, errors.New("root is not a site")
	}
	return int(cred.Uid), nil
}
