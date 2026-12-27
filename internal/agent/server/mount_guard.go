package server

import (
	"errors"
	"fmt"
	"os"
	"slices"
	"strings"

	"bulwarkcp/internal/agent/exec"
)

func init() { Helpers["mount-guard"] = mountGuard }

// mountGuard runs inside the finished sandbox of a site with locked code, as its first process: "mount-guard <writable
// folder>... -- <command>". systemd follows links in ReadWritePaths=, and the site can swap a folder for a link at any time
// before a start. From here on the mounts are fixed, so what this finds stays true.
func mountGuard(args []string) error {
	end := slices.Index(args, "--")
	if end < 1 || end == len(args)-1 {
		return errors.New("usage: mount-guard <folder>... -- <command>")
	}
	if err := onlyWritable(args[:end]); err != nil {
		return err
	}
	return exec.Become(args[end+1:])
}

// onlyWritable is also for other units that systemd confines to these folders.
func onlyWritable(folders []string) error {
	table, err := os.ReadFile("/proc/self/mountinfo")
	if err != nil {
		return err
	}
	return checkWritable(string(table), folders)
}

// checkWritable expects a writable mount at each folder. The kernel lists real paths: had one of them been a link, its mount
// would be somewhere else, and there is only one for each folder.
func checkWritable(mountinfo string, folders []string) error {
	writable := map[string]bool{}
	for line := range strings.Lines(mountinfo) {
		if f := strings.Fields(line); len(f) > 5 { // id, parent, device, root, mount point, options
			writable[mountPath.Replace(f[4])] = slices.Contains(strings.Split(f[5], ","), "rw") // the last one is on top
		}
	}
	for _, folder := range folders {
		if !writable[folder] {
			return fmt.Errorf("the writable folder %s is missing or is a link. Restore it, then restart the site", folder)
		}
	}
	return nil
}

var mountPath = strings.NewReplacer(`\040`, " ", `\011`, "\t", `\012`, "\n", `\134`, `\`)
