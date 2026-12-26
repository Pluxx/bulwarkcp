// Package fsquota limits what a user may store, by means of the kernel alone: no package, no change of /etc/fstab or the boot loader. Its
// functions run as root in a process of their own, outside of the agent's sandbox.
package fsquota

import (
	"errors"
	"os"
	"slices"
	"strings"

	"golang.org/x/sys/unix"
)

// Problems are reasons why a file system can't limit users.
const (
	ProblemFilesystem = "filesystem"
	ProblemKernel     = "kernel"
	ProblemPackage    = "package"
	ProblemRestart    = "restart"
)

type Mount struct {
	Point   string `json:"point"`
	Device  string `json:"device"` // major:minor
	Type    string `json:"type"`
	whole   bool   // not only a folder of the file system
	options string // of the file system
}

// Find reads /proc/<pid>/mountinfo: id, parent, device, root, mount point, options, optional fields, "-", type, source, options.
func Find(mountinfo, path string) (found Mount, err error) {
	for line := range strings.Lines(mountinfo) {
		f := strings.Fields(line)
		end := slices.Index(f, "-")
		if end < 6 || len(f) < end+4 {
			continue
		}
		point := unescape.Replace(f[4])
		if path != point && !strings.HasPrefix(path, strings.TrimSuffix(point, "/")+"/") || len(point) < len(found.Point) {
			continue
		}
		found = Mount{Point: point, Device: f[2], Type: f[end+1], whole: f[3] == "/", options: f[end+3]} // the last one lies on top
	}
	if found.Point == "" {
		return found, errors.New("the file system of the sites was not found")
	}
	return found, nil
}

var unescape = strings.NewReplacer(`\040`, " ", `\011`, "\t", `\012`, "\n", `\134`, `\`)

func FindHere(path string) (Mount, error) {
	text, err := os.ReadFile("/proc/self/mountinfo")
	if err != nil {
		return Mount{}, err
	}
	return Find(string(text), path)
}

// hasOption takes the start of an option of the file system.
func (m Mount) hasOption(start string) bool {
	return slices.ContainsFunc(strings.Split(m.options, ","), func(o string) bool { return strings.HasPrefix(o, start) })
}

// hasModule: cloud images often leave quota_v2 out. On Ubuntu it is in linux-modules-extra.
func hasModule() bool {
	var name unix.Utsname
	if unix.Uname(&name) != nil {
		return false
	}
	folder := "/lib/modules/" + unix.ByteSliceToString(name.Release[:])
	for file, want := range map[string]string{"/proc/modules": "quota_v2 ", folder + "/modules.builtin": "/quota_v2.ko", folder + "/modules.dep": "/quota_v2.ko"} {
		if text, err := os.ReadFile(file); err == nil && strings.Contains("\n"+string(text), map[bool]string{true: "\n", false: ""}[file == "/proc/modules"]+want) {
			return true
		}
	}
	return false
}
