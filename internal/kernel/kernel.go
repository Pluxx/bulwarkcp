// Package kernel tells whether the server has to restart before installed updates take effect.
package kernel

import (
	"os"
	"path/filepath"
	"strings"

	"golang.org/x/sys/unix"
)

// RestartNeeded also compares the running kernel with the one of the next boot: Debian creates the file only with
// unattended-upgrades installed.
func RestartNeeded() bool { return Waiting() != "" }

// Waiting names what a restart brings: the release of the next kernel, "packages", or "" for nothing.
func Waiting() string {
	var uts unix.Utsname
	if unix.Uname(&uts) != nil {
		return ""
	}
	return waiting("/", unix.ByteSliceToString(uts.Release[:]))
}

func waiting(root, running string) string {
	if _, err := os.Stat(filepath.Join(root, "run/reboot-required")); err == nil {
		return "packages"
	}
	for _, link := range []string{"boot/vmlinuz", "vmlinuz"} { // Ubuntu, Debian
		if target, err := os.Readlink(filepath.Join(root, link)); err == nil {
			next, ok := strings.CutPrefix(filepath.Base(target), "vmlinuz-")
			if !ok {
				continue
			}
			if next == running {
				return ""
			}
			return next
		}
	}
	return "" // a container, or a kernel from the provider
}
