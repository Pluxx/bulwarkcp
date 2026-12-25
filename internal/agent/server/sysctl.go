package server

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"strings"

	"bulwarkcp/internal/agent/fsx"
)

const sysctlFile = "/etc/sysctl.d/60-bulwarkcp.conf"

// kernelDefaults protect the processes and files of users from each other. Ubuntu and Debian set them, but some images don't.
var kernelDefaults = []struct{ name, path string }{
	{"kernel.yama.ptrace_scope", "/proc/sys/kernel/yama/ptrace_scope"},
	{"fs.protected_hardlinks", "/proc/sys/fs/protected_hardlinks"},
	{"fs.protected_symlinks", "/proc/sys/fs/protected_symlinks"},
}

// setupKernelDefaults only raises a 0 to 1. The file comes first: after a crash in between, the kernel still says 0 and the next
// start repeats it.
func setupKernelDefaults() error {
	stored, err := os.ReadFile(sysctlFile)
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	content, raise := kernelDefaultsFile(string(stored), func(path string) string {
		value, _ := os.ReadFile(path) // a kernel without it has nothing to raise
		return strings.TrimSpace(string(value))
	})
	if len(raise) == 0 {
		return nil
	}
	if err := os.MkdirAll("/etc/sysctl.d", 0o755); err != nil {
		return err
	}
	if err := fsx.WriteFile(sysctlFile, []byte(content), 0o644, 0); err != nil {
		return err
	}
	for _, path := range raise {
		if err := os.WriteFile(path, []byte("1"), 0); err != nil { //nolint:forbidigo // a switch of the kernel
			fmt.Printf("%s stays off: %v\n", path, err) // a container
		}
	}
	return nil
}

// kernelDefaultsFile keeps what an earlier start stored: those settings are on now because of the file.
func kernelDefaultsFile(stored string, current func(path string) string) (content string, raise []string) {
	content = "# Managed by BulwarkCP.\n"
	for _, setting := range kernelDefaults {
		line := setting.name + " = 1\n"
		off := current(setting.path) == "0"
		if off {
			raise = append(raise, setting.path)
		}
		if off || strings.Contains(stored, line) {
			content += line
		}
	}
	return content, raise
}
