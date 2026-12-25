package server

import (
	"context"
	"errors"
	"io/fs"
	"os"

	"bulwarkcp/internal/agent/exec"
	"bulwarkcp/internal/agent/fsx"
	"bulwarkcp/internal/agent/ops"
	"bulwarkcp/internal/kernel"
)

// setupHugePages saves memory by default where the kernel is generous with it (Debian). A file that exists is a decision.
func setupHugePages(ctx context.Context) error {
	if _, err := os.Lstat(kernel.HugePagesFile); !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	state, err := os.ReadFile(kernel.HugePagesSwitch)
	if err != nil {
		return nil //nolint:nilerr // a kernel without huge pages
	}
	commandLine, err := os.ReadFile("/proc/cmdline")
	if err != nil || !kernel.WantsHugePages(string(state), string(commandLine)) {
		return err
	}
	if err := fsx.WriteFile(kernel.HugePagesFile, []byte(kernel.HugePagesConfig(true)), 0o644, 0); err != nil {
		return err
	}
	_ = applyHugePages(ctx) // in a container the kernel refuses; the panel works without it
	return nil
}

// SystemHugePages changes the setting where setupHugePages made it one. Programs keep what they have until they restart.
func (a *Agent) SystemHugePages(ctx context.Context, in ops.SystemHugePagesIn) (out ops.SystemHugePagesOut, err error) {
	if kernel.SavesMemory() == nil {
		return out, errors.New("this server's own setting for huge memory pages stays as it is")
	}
	var tx fsx.Txn
	defer func() {
		if err != nil {
			err = errors.Join(err, tx.Rollback())
		}
	}()
	if _, err := tx.Write(kernel.HugePagesFile, []byte(kernel.HugePagesConfig(in.SaveMemory)), 0o644, 0); err != nil {
		return out, err
	}
	if err := applyHugePages(ctx); err != nil {
		return out, err
	}
	tx.Commit()
	return out, nil
}

// applyHugePages runs outside the sandbox, in which /sys is read-only.
func applyHugePages(ctx context.Context) error {
	_, err := exec.Host(ctx, exec.Cmd{Bin: exec.SystemdTmpfiles, Args: []string{"--create", kernel.HugePagesFile}})
	return err
}
