package server

import (
	"context"
	"errors"
	"io/fs"
	"os"
	"slices"
	"strings"

	"bulwarkcp/internal/agent/exec"
	"bulwarkcp/internal/agent/fsx"
)

const (
	modprobeFile   = "/etc/modprobe.d/bulwarkcp.conf"
	modprobeHeader = "# Managed by BulwarkCP."
)

// spareModules are parts of the kernel that sites could make it load and that a web server doesn't need. Most had holes that
// made any local user root, such as Copy Fail, Dirty Frag and Dirty Wrap in 2026.
var spareModules = []string{"algif_aead", "dccp", "esp4", "esp6", "rds", "rxrpc", "sctp", "tipc", "tls"}

// setupKernelModules blocks them, except those this server uses: a network card may need tls, a VPN esp4.
func setupKernelModules(ctx context.Context) error {
	if !exists("/etc/modprobe.d") { // a container
		return nil
	}
	old, err := os.ReadFile(modprobeFile)
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	if err == nil && !strings.HasPrefix(string(old), modprobeHeader) {
		return nil // somebody has taken it over
	}
	loaded, err := os.ReadFile("/proc/modules")
	if err != nil {
		return nil //nolint:nilerr // a kernel without modules
	}
	block, unload := modulesToBlock(string(loaded))
	if err := fsx.WriteFile(modprobeFile, []byte(modprobeConfig(block)), 0o644, 0); err != nil {
		return err
	}
	for _, name := range unload { // one that can't go now is gone after the next restart
		_, _ = exec.Run(ctx, exec.Cmd{Bin: exec.Rmmod, Args: []string{name}})
	}
	return nil
}

// modulesToBlock reads /proc/modules: name, size, number of users, users.
func modulesToBlock(loaded string) (block, unload []string) {
	block = slices.Clone(spareModules)
	for line := range strings.Lines(loaded) {
		f := strings.Fields(line)
		if len(f) < 4 || !slices.Contains(spareModules, f[0]) {
			continue
		}
		if f[2] == "0" && f[3] == "-" {
			unload = append(unload, f[0])
			continue
		}
		block = slices.DeleteFunc(block, func(name string) bool { return name == f[0] })
	}
	return block, unload
}

func modprobeConfig(block []string) string {
	var b strings.Builder
	b.WriteString(modprobeHeader + ` These parts of the kernel are not needed by websites, and holes in them made local users root.
# Need one, for example esp4 for an IPsec VPN or tls for some network cards? Delete its line and the first line of this file:
# BulwarkCP then leaves the file alone.
`)
	for _, name := range block {
		b.WriteString("install " + name + " /bin/false\n")
	}
	return b.String()
}
