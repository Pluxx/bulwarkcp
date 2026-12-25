package server

import (
	"slices"
	"testing"
)

func TestKernelDefaultsKeepWhatWasStored(t *testing.T) {
	const ptrace, hardlinks = "/proc/sys/kernel/yama/ptrace_scope", "/proc/sys/fs/protected_hardlinks"
	now := map[string]string{ptrace: "2", hardlinks: "0"} // no protected_symlinks in this kernel
	content, raise := kernelDefaultsFile("# Managed by BulwarkCP.\nfs.protected_symlinks = 1\n", func(path string) string { return now[path] })
	if want := "# Managed by BulwarkCP.\nfs.protected_hardlinks = 1\nfs.protected_symlinks = 1\n"; content != want {
		t.Errorf("got %q", content)
	}
	if !slices.Equal(raise, []string{hardlinks}) {
		t.Errorf("raises %v", raise)
	}
}
