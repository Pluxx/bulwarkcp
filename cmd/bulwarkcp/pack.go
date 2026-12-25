package main

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"time"

	"bulwarkcp/internal/agent/exec"
	"bulwarkcp/internal/agent/ops"
	"bulwarkcp/internal/jobs"
)

const packTimeout = 20 * time.Minute

const packUsage = "usage: bulwarkcp pack list | install <file> | remove <name>"

// installPack runs before the command line gives up root: the panel's user must not choose what is installed, and may not be able to
// read the file.
func installPack(file string) error {
	if os.Geteuid() != 0 {
		return errors.New("run this as root")
	}
	path, err := filepath.Abs(file)
	if err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(context.Background(), packTimeout)
	defer cancel()
	_, err = exec.Run(ctx, exec.Cmd{Bin: exec.Self, Args: []string{"pack-install", path}, Log: func(line string) { fmt.Println(line) }})
	var failed *exec.Error
	if errors.As(err, &failed) {
		return errors.New("the pack was not installed") // the reason is on the screen
	}
	return err
}

// pack also gets here after an installation, to write it down as the panel's user.
func pack(ctx context.Context, p *panel, args []string) error {
	ctx = ops.WithActor(ctx, "command line")
	switch {
	case len(args) == 1 && args[0] == "list":
		return listPacks(ctx, p)
	case len(args) == 2 && args[0] == "install":
		return p.audit(ctx, "pack-install", filepath.Base(args[1]))
	case len(args) == 2 && args[0] == "remove":
		if err := (ops.PackRemoveIn{Name: args[1]}).Validate(); err != nil {
			return fmt.Errorf("there is no pack %q", args[1])
		}
		if err := jobs.RemovePack(ctx, p.deps(), args[1]); err != nil {
			return err
		}
		fmt.Printf("The pack %s is removed, with its keys, consents and settings.\n", args[1])
		return p.audit(ctx, "pack-remove", args[1])
	}
	return errors.New(packUsage)
}

func listPacks(ctx context.Context, p *panel) error {
	out, err := p.deps().Agent.PackList(ctx, ops.PackListIn{})
	if err != nil {
		return err
	}
	if len(out.Packs) == 0 {
		fmt.Println("No packs are installed.")
	}
	for _, k := range out.Packs {
		line := fmt.Sprintf("%-10s %-10s %s", k.Name, k.Version, packStates[k.State])
		if k.AvailableVersion != "" {
			line += ", " + k.AvailableVersion + " is available"
		}
		fmt.Println(line)
	}
	return nil
}

var packStates = map[string]string{
	"ready": "works", "unfit": "doesn't fit this version of BulwarkCP; update both", "broken": "doesn't work; install it again or remove it",
}
