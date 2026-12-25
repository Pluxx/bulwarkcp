package metrics

import (
	"path"
	"strconv"
	"strings"
)

const cgroups = "/sys/fs/cgroup/"

// unitFiles lists what a cgroup reports about a service, a site or a stack.
var unitFiles = []struct {
	file string
	size int
	read func(file string) func(*reader, []float64)
	defs []def
}{
	{"memory.current", 1, single, []def{
		{Metric: Metric{ID: "memory", Title: "memory", Help: "Memory in use, with cached files.", Unit: bytesUnit, Chart: "memory"}},
	}},
	{"memory.stat", 3, func(f string) func(*reader, []float64) { return keyed(f, "anon", "file", "kernel") }, []def{
		{Metric: Metric{ID: "memory_programs", Title: "program data", Help: "Memory without cached files.", Unit: bytesUnit, Chart: "memory"}, slot: 0},
		{Metric: Metric{ID: "memory_files", Title: "file cache", Help: "Cached files, given back when memory gets tight.", Unit: bytesUnit, Chart: "memory"}, slot: 1},
		{Metric: Metric{ID: "memory_kernel", Title: "kernel memory", Help: "Memory the kernel needs for it.", Unit: bytesUnit, Chart: "memory"}, slot: 2},
	}},
	{"memory.swap.current", 1, single, []def{
		{Metric: Metric{ID: "swap", Title: "swap", Help: "Memory moved to disk.", Unit: bytesUnit, Chart: "memory"}},
	}},
	{"memory.events", 2, func(f string) func(*reader, []float64) { return keyed(f, "oom_kill", "max") }, []def{
		{Metric: Metric{ID: "oom_kills", Title: "ended for lack of memory", Help: "Processes the kernel ended because the memory limit was reached.", Unit: perSecond, Chart: "limits", Warn: 0.001}, calc: rate, slot: 0},
		{Metric: Metric{ID: "memory_limit_hits", Title: "memory limit reached", Help: "How often the memory limit was hit. The kernel then frees memory first.", Unit: perSecond, Chart: "limits"}, calc: rate, slot: 1},
	}},
	{"cpu.stat", 4, func(f string) func(*reader, []float64) {
		return keyed(f, "usage_usec", "user_usec", "system_usec", "throttled_usec")
	}, []def{
		{Metric: Metric{ID: "cpu", Title: "processor", Help: "Processor time. 100 % is one full core.", Unit: percent, Chart: "cpu"}, calc: rate, slot: 0, scale: 1e-4},
		{Metric: Metric{ID: "cpu_user", Title: "processor, own work", Help: "Processor time in its own code. 100 % is one full core.", Unit: percent, Chart: "cpu"}, calc: rate, slot: 1, scale: 1e-4},
		{Metric: Metric{ID: "cpu_system", Title: "processor, kernel", Help: "Processor time the kernel spends for it. 100 % is one full core.", Unit: percent, Chart: "cpu"}, calc: rate, slot: 2, scale: 1e-4},
		{Metric: Metric{ID: "cpu_throttled", Title: "held back by the limit", Help: "Time in which it had to pause because of its processor limit.", Unit: percent, Chart: "limits"}, calc: rate, slot: 3, scale: 1e-4},
	}},
	{"io.stat", 4, readIOStat, []def{
		{Metric: Metric{ID: "read", Title: "read from disk", Help: "Data read from disks.", Unit: bytesPerSec, Chart: "io"}, calc: rate, slot: 0},
		{Metric: Metric{ID: "write", Title: "written to disk", Help: "Data written to disks.", Unit: bytesPerSec, Chart: "io"}, calc: rate, slot: 1},
		{Metric: Metric{ID: "reads", Title: "disk reads", Help: "Read operations per second.", Unit: perSecond, Chart: "ops"}, calc: rate, slot: 2},
		{Metric: Metric{ID: "writes", Title: "disk writes", Help: "Write operations per second.", Unit: perSecond, Chart: "ops"}, calc: rate, slot: 3},
	}},
	{"pids.current", 1, single, []def{
		{Metric: Metric{ID: "tasks", Title: "processes and threads", Help: "Processes and threads.", Unit: count, Chart: "tasks"}},
	}},
	{"cpu.pressure", 2, readPressure, []def{
		{Metric: Metric{ID: "cpu_wait", Title: "waiting for the processor", Help: "Share of time in which something waited for a core.", Unit: percent, Chart: "wait", Max: 100}, calc: rate, scale: 1e-4},
	}},
	{"memory.pressure", 2, readPressure, []def{
		{Metric: Metric{ID: "memory_wait", Title: "waiting for memory", Help: "Share of time in which something waited for memory.", Unit: percent, Chart: "wait", Max: 100}, calc: rate, scale: 1e-4},
	}},
	{"io.pressure", 2, readPressure, []def{
		{Metric: Metric{ID: "io_wait", Title: "waiting for disks", Help: "Share of time in which something waited for a disk.", Unit: percent, Chart: "wait", Max: 100}, calc: rate, scale: 1e-4},
	}},
}

// readIOStat adds up lines such as "8:0 rbytes=1 wbytes=2 rios=3 wios=4 dbytes=0 dios=0".
func readIOStat(file string) func(*reader, []float64) {
	keys := index([]string{"rbytes", "wbytes", "rios", "wios"})
	return func(r *reader, now []float64) {
		if !r.exists(file) {
			return
		}
		clear(now)
		r.lines(file, func(line []byte) {
			_, rest := field(line)
			var word []byte
			for word, rest = field(rest); len(word) > 0; word, rest = field(rest) {
				for i, c := range word {
					if c == '=' {
						if slot, ok := keys[string(word[:i])]; ok {
							now[slot] += number(word[i+1:])
						}
						break
					}
				}
			}
		})
	}
}

// unitSources covers one cgroup. While it doesn't exist, as for a sleeping site, all its files are assumed.
func unitSources(r *reader, dir, group, id, title string, siteID int64) (out []*source) {
	running := r.exists(dir)
	for _, f := range unitFiles {
		file := dir + "/" + f.file
		if running && !r.exists(file) {
			continue
		}
		defs := instance(f.defs, group, id, title, 0)
		for i := range defs {
			defs[i].SiteID = siteID
		}
		out = append(out, &source{name: file, size: f.size, defs: defs, read: f.read(file)})
	}
	return out
}

var services = []struct{ unit, title string }{
	{"nginx", "nginx"}, {"mariadb", "MariaDB"}, {"postgresql@*", "PostgreSQL"}, {"docker", "Docker"}, {"containerd", "containerd"}, {"crowdsec", "CrowdSec"},
	{"crowdsec-firewall-bouncer", "CrowdSec firewall"}, {"ssh", "SSH"}, {"php*-fpm", "PHP"}, {"bulwarkcp-api", "Panel: web interface"},
	{"bulwarkcp-worker", "Panel: jobs"}, {"bulwarkcp-agent", "Panel: agent"}, {"bulwarkcp-ldb", "LDB"}, {"systemd-journald", "System log"},
}

func serviceSources(r *reader) (out []*source) {
	for _, s := range services {
		pattern := cgroups + "system.slice/" + s.unit + ".service"
		if prefix, _, ok := strings.Cut(s.unit, "@"); ok {
			pattern = cgroups + "system.slice/system-" + prefix + ".slice/" + s.unit + ".service"
		}
		for _, dir := range r.glob(pattern) {
			name, title := strings.TrimSuffix(path.Base(dir), ".service"), s.title
			if strings.Contains(s.unit, "*") {
				title = name
			}
			out = append(out, unitSources(r, dir, "services", "service."+slug(name), title, 0)...)
		}
	}
	return out
}

func siteSources(r *reader, sites []Site) (out []*source) {
	for _, s := range sites {
		dir := cgroups + "bulwarkcpsite.slice/bulwarkcpsite-" + s.Name + ".slice"
		out = append(out, unitSources(r, dir, "sites", "site."+s.Name, s.Name, s.ID)...)
	}
	return out
}

// stackSources finds the slice of a stack through the number of its user.
func stackSources(r *reader, stacks []string) (out []*source) {
	if len(stacks) == 0 {
		return nil
	}
	uids := map[string]int{}
	r.lines("/etc/passwd", func(line []byte) {
		f := strings.SplitN(string(line), ":", 4)
		if name, ok := strings.CutPrefix(f[0], "c_"); ok && len(f) == 4 {
			uids[name], _ = strconv.Atoi(f[2])
		}
	})
	for _, name := range stacks {
		if uid := uids[name]; uid > 0 {
			dir := cgroups + "user.slice/user-" + strconv.Itoa(uid) + ".slice"
			out = append(out, unitSources(r, dir, "stacks", "stack."+name, name, 0)...)
		}
	}
	return out
}
