package metrics

import (
	"bytes"
	"os"
)

func systemSources(r *reader) (out []*source) {
	list := []*source{
		{name: "/proc/uptime", size: 1, read: single("/proc/uptime"), defs: []def{
			{Metric: Metric{ID: "system.uptime", Title: "Running for", Help: "Time since the last start.", Unit: seconds}},
		}},
		{name: "/proc/sys/fs/file-nr", size: 3, read: func(r *reader, now []float64) {
			r.lines("/proc/sys/fs/file-nr", func(line []byte) { numbers(line, now) })
		}, defs: []def{
			{Metric: Metric{ID: "system.open_files", Title: "Open files", Help: "Files, sockets and pipes programs have open.", Unit: count}},
		}},
		{name: "/proc/sys/fs/inode-nr", size: 1, read: single("/proc/sys/fs/inode-nr"), defs: []def{
			{Metric: Metric{ID: "system.inodes", Title: "Files known to the kernel", Help: "File entries kept in memory.", Unit: count}},
		}},
	}
	for _, s := range list {
		if r.exists(s.name) {
			s.defs = grouped("system", s.defs)
			out = append(out, s)
		}
	}
	return append(out, &source{name: "processes", size: 2, read: readProcesses, defs: grouped("system", []def{
		{Metric: Metric{ID: "system.processes", Title: "Processes", Help: "Programs running right now, with those of the kernel." + processCost, Unit: count, Chart: "system.processes"}, slot: 0},
		{Metric: Metric{ID: "system.zombies", Title: "Ended but not cleaned up", Help: "Also called zombies: processes that ended, but the program that started them never took note. A few are harmless." + processCost, Unit: count, Chart: "system.processes"}, slot: 1},
	})})
}

const processCost = " Looks at each process, so it costs a little more."

func readProcesses(r *reader, now []float64) {
	clear(now)
	r.eachProcess(func(dir string) {
		now[0]++
		r.lines(dir+"/stat", func(line []byte) {
			if i := bytes.LastIndexByte(line, ')'); i >= 0 && len(line) > i+2 && line[i+2] == 'Z' {
				now[1]++
			}
		})
	})
}

func (r *reader) eachProcess(fn func(dir string)) {
	d, err := os.Open(r.root + "/proc")
	if err != nil {
		return
	}
	defer d.Close()
	for {
		names, err := d.Readdirnames(256)
		for _, n := range names {
			if n[0] >= '1' && n[0] <= '9' {
				fn("/proc/" + n)
			}
		}
		if err != nil {
			return
		}
	}
}
