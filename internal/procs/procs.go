// Package procs reads what decides whether people may end a process. The agent asks it before it acts, the panel to show a button.
package procs

import (
	"bytes"
	"errors"
	"fmt"
	"os"
	"path"
	"strconv"
	"strings"
)

type Process struct {
	Name    string
	Parent  int
	Started int64 // field 22 of stat, in ticks since the boot
	UIDs    []int // real, effective, saved, file system
	Cgroup  string
}

var errFormat = errors.New("unexpected format")

// Read looks into root/proc. The number can belong to another process from one file to the next, unless the caller holds a pidfd.
func Read(root string, pid int) (p Process, err error) {
	dir := path.Join(root, "/proc", strconv.Itoa(pid))
	stat, err := os.ReadFile(dir + "/stat")
	if err != nil {
		return p, err
	}
	if err := p.readStat(stat); err != nil {
		return p, fmt.Errorf("stat of process %d: %w", pid, err)
	}
	status, err := os.ReadFile(dir + "/status")
	if err != nil {
		return p, err
	}
	if p.UIDs, err = uids(string(status)); err != nil {
		return p, fmt.Errorf("status of process %d: %w", pid, err)
	}
	group, err := os.ReadFile(dir + "/cgroup")
	if err != nil {
		return p, err
	}
	_, p.Cgroup, _ = strings.Cut(strings.TrimSpace(string(group)), "::")
	return p, nil
}

// readStat takes "pid (name) state parent …". The name can hold anything, also brackets.
func (p *Process) readStat(line []byte) error {
	open, end := bytes.IndexByte(line, '('), bytes.LastIndexByte(line, ')')
	if open < 0 || end < open {
		return errFormat
	}
	fields := strings.Fields(string(line[end+1:]))
	if len(fields) < 20 {
		return errFormat
	}
	parent, err1 := strconv.Atoi(fields[1])
	started, err2 := strconv.ParseInt(fields[19], 10, 64)
	p.Name, p.Parent, p.Started = string(line[open+1:end]), parent, started
	return errors.Join(err1, err2)
}

// uids can't be fooled by the name of the program: the kernel escapes line breaks in it.
func uids(status string) ([]int, error) {
	for line := range strings.Lines(status) {
		list, ok := strings.CutPrefix(line, "Uid:")
		if !ok {
			continue
		}
		var out []int
		for _, text := range strings.Fields(list) {
			uid, err := strconv.Atoi(text)
			if err != nil {
				return nil, err
			}
			out = append(out, uid)
		}
		if len(out) != 4 {
			return nil, errFormat
		}
		return out, nil
	}
	return nil, errFormat
}

// unit is where systemd has put the process: the first part of the path that is no slice, which only root can choose. Below the service
// of a stack's user, the stack itself decides; inner is the unit there. Names further down can be anybody's.
func (p Process) unit() (unit, inner string) {
	first := func(parts []string) (string, []string) {
		for i, part := range parts {
			if !strings.HasSuffix(part, ".slice") {
				return part, parts[i+1:]
			}
		}
		return "", nil
	}
	unit, rest := first(strings.Split(strings.Trim(p.Cgroup, "/"), "/"))
	if strings.HasPrefix(unit, "user@") {
		inner, _ = first(rest)
	}
	return unit, inner
}

// SiteUnit is the service of a site that the process belongs to, or empty. Its main process must stay.
func (p Process) SiteUnit() string {
	if unit, _ := p.unit(); strings.HasPrefix(unit, "bulwarkcp-site-") && strings.HasSuffix(unit, ".service") {
		return unit
	}
	return ""
}

// Needed says why a process of a site or stack has to stay, or nothing. Units of a site and Docker of a stack have a button of their
// own; ending them here would leave a unit that systemd starts again or gives up on. main: it is the main process of its unit.
func (p Process) Needed(main bool) string {
	unit, inner := p.unit()
	switch {
	case unit == "bulwarkcp-agent.service", strings.HasPrefix(unit, "bulwarkcp-job-"):
		return "It belongs to work of the panel that is running. Cancel that job instead."
	case main && p.SiteUnit() != "":
		return "It is the main process of a service of the site. Restart the site instead."
	case inner == "bulwarkcp-docker.service", inner == "dbus.service":
		return "Docker of the stack needs it. Restart or stop the stack instead."
	case inner == "init.scope":
		return "It looks after the other processes of the stack. Stop the stack instead."
	}
	return ""
}

// LooksMain guesses without asking systemd: the main process is the oldest one that systemd has started itself in the unit. Others get
// there when their parent has ended.
func LooksMain(root string, pid int, p Process) bool {
	if p.Parent != 1 || p.SiteUnit() == "" {
		return false
	}
	list, err := os.ReadFile(path.Join(root, "/sys/fs/cgroup", p.Cgroup, "cgroup.procs"))
	if err != nil {
		return true
	}
	for _, field := range strings.Fields(string(list)) {
		other, err := strconv.Atoi(field)
		if err != nil || other == pid {
			continue
		}
		if q, err := Read(root, other); err == nil && q.Parent == 1 && (q.Started < p.Started || q.Started == p.Started && other < pid) {
			return false
		}
	}
	return true
}
