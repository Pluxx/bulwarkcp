package metrics

import (
	"bytes"
	"math"
	"strconv"
)

// Readings per processor in the source "stat"; the first ones are for all processors together.
const (
	cpuUser = iota
	cpuNice
	cpuSystem
	cpuIOWait
	cpuIRQ
	cpuSteal
	cpuGuest
	cpuBusy
	cpuTotal
	cpuSlots
)

var cpuMetrics = []def{
	{Metric: Metric{ID: "cpu.used", Title: "Processor", Help: "How busy all processor cores are together.", Unit: percent, Chart: "cpu", Max: 100, Warn: 90, Default: true}, calc: share, slot: cpuBusy, per: cpuTotal, scale: 100},
	{Metric: Metric{ID: "cpu.user", Title: "Programs", Help: "Time spent in programs such as PHP or the database.", Unit: percent, Chart: "cpu.states", Max: 100}, calc: share, slot: cpuUser, per: cpuTotal, scale: 100},
	{Metric: Metric{ID: "cpu.nice", Title: "Low-priority programs", Help: "Time spent in programs that give way to others.", Unit: percent, Chart: "cpu.states", Max: 100}, calc: share, slot: cpuNice, per: cpuTotal, scale: 100},
	{Metric: Metric{ID: "cpu.system", Title: "Kernel", Help: "Time the operating system needs for itself.", Unit: percent, Chart: "cpu.states", Max: 100}, calc: share, slot: cpuSystem, per: cpuTotal, scale: 100},
	{Metric: Metric{ID: "cpu.iowait", Title: "Waiting for disks", Help: "Idle time while something waits for a disk. High values point to a slow disk.", Unit: percent, Chart: "cpu.states", Max: 100, Warn: 30}, calc: share, slot: cpuIOWait, per: cpuTotal, scale: 100},
	{Metric: Metric{ID: "cpu.irq", Title: "Interrupts", Help: "Time spent answering hardware, mostly the network card.", Unit: percent, Chart: "cpu.states", Max: 100}, calc: share, slot: cpuIRQ, per: cpuTotal, scale: 100},
	{Metric: Metric{ID: "cpu.steal", Title: "Taken by the host", Help: "Time a virtual server wanted to work but had to wait for its host. High values mean the host is overbooked.", Unit: percent, Chart: "cpu.states", Max: 100, Warn: 10, Virtual: true}, calc: share, slot: cpuSteal, per: cpuTotal, scale: 100},
	{Metric: Metric{ID: "cpu.guest", Title: "Virtual machines", Help: "Time given to virtual machines on this server.", Unit: percent, Chart: "cpu.states", Max: 100}, calc: share, slot: cpuGuest, per: cpuTotal, scale: 100},
}

var coreMetrics = []def{
	{Metric: Metric{ID: "used", Title: "used", Help: "How busy this core is.", Unit: percent, Max: 100}, calc: share, slot: cpuBusy, per: cpuTotal, scale: 100},
}

var statKeys = []string{"ctxt", "intr", "softirq", "processes", "procs_running", "procs_blocked"}

var statMetrics = []def{
	{Metric: Metric{ID: "system.context_switches", Title: "Context switches", Help: "How often the processor changes between programs.", Unit: perSecond, Chart: "system.switches"}, calc: rate, slot: 0},
	{Metric: Metric{ID: "system.interrupts", Title: "Interrupts", Help: "How often hardware asks for attention.", Unit: perSecond, Chart: "system.switches"}, calc: rate, slot: 1},
	{Metric: Metric{ID: "system.softirqs", Title: "Software interrupts", Help: "Work the kernel puts off for a moment, mostly for the network.", Unit: perSecond, Chart: "system.switches"}, calc: rate, slot: 2},
	{Metric: Metric{ID: "system.forks", Title: "New processes", Help: "Programs and threads started per second.", Unit: perSecond}, calc: rate, slot: 3},
	{Metric: Metric{ID: "system.running", Title: "Running now", Help: "Threads that work or wait for a free core.", Unit: count, Chart: "system.queue"}, slot: 4},
	{Metric: Metric{ID: "system.blocked", Title: "Blocked by disks", Help: "Threads that wait for a disk.", Unit: count, Chart: "system.queue"}, slot: 5},
}

func cpuSources(r *reader) []*source {
	cores := 0
	r.lines("/proc/stat", func(line []byte) {
		if core, ok := coreNumber(line); ok && core < 1024 {
			cores = max(cores, core+1)
		}
	})
	if cores == 0 {
		return nil
	}
	defs := grouped("cpu", cpuMetrics)
	for core := range cores {
		n := strconv.Itoa(core)
		one := instance(coreMetrics, "cpu", "cpu.core"+n, "Core "+n, (core+1)*cpuSlots)
		one[0].Chart = "cpu.cores"
		defs = append(defs, one...)
	}
	first := (cores + 1) * cpuSlots
	for _, d := range grouped("system", statMetrics) {
		d.slot += first
		defs = append(defs, d)
	}
	keys := index(statKeys)
	stat := &source{name: "stat", size: first + len(statKeys), defs: defs, read: func(r *reader, now []float64) {
		r.lines("/proc/stat", func(line []byte) {
			key, rest := field(line)
			if string(key) == "cpu" {
				cpuTimes(rest, now[:cpuSlots])
			} else if core, ok := coreNumber(line); ok && core < cores {
				cpuTimes(rest, now[(core+1)*cpuSlots:][:cpuSlots])
			} else if i, ok := keys[string(key)]; ok {
				value, _ := field(rest)
				now[first+i] = number(value)
			}
		})
	}}
	out := []*source{stat, {name: "loadavg", size: 5, read: readLoad, defs: loadMetrics(cores)}}
	if s := frequencySource(r, cores); s != nil {
		out = append(out, s)
	}
	const throttle = "/sys/devices/system/cpu/cpu0/thermal_throttle/package_throttle_count"
	if r.readable(throttle) {
		out = append(out, &source{name: throttle, size: 1, read: single(throttle), defs: []def{
			{Metric: Metric{ID: "cpu.throttled", Group: "cpu", Title: "Slowed down by heat", Help: "How often the processor slows down because it is too hot. It should stay at 0.", Unit: perSecond, Warn: 0.01}, calc: rate},
		}})
	}
	return out
}

func coreNumber(line []byte) (int, bool) {
	key, _ := field(line)
	digits, ok := bytes.CutPrefix(key, []byte("cpu"))
	n := number(digits)
	return int(n), ok && !math.IsNaN(n)
}

// cpuTimes sorts the columns user, nice, system, idle, iowait, irq, softirq, steal, guest and guest_nice.
func cpuTimes(line []byte, out []float64) {
	var t [10]float64
	numbers(line, t[:])
	out[cpuUser] = t[0] - t[8] // the kernel counts guests as user time, too
	out[cpuNice] = t[1] - t[9]
	out[cpuSystem] = t[2]
	out[cpuIOWait] = t[4]
	out[cpuIRQ] = t[5] + t[6]
	out[cpuSteal] = t[7]
	out[cpuGuest] = t[8] + t[9]
	out[cpuBusy] = t[0] + t[1] + t[2] + t[5] + t[6] + t[7]
	out[cpuTotal] = out[cpuBusy] + t[3] + t[4]
}

func loadMetrics(cores int) []def {
	one := def{Metric: Metric{Group: "cpu", Unit: count, Chart: "load", Warn: float64(2 * cores), Default: true}}
	one.Help = "Threads that work or wait, on average. Above " + strconv.Itoa(cores) + ", the number of cores, work has to queue."
	five, fifteen := one, one
	one.ID, one.Title = "load.1", "Load, 1 minute"
	five.ID, five.Title, five.slot = "load.5", "Load, 5 minutes", 1
	fifteen.ID, fifteen.Title, fifteen.slot = "load.15", "Load, 15 minutes", 2
	return []def{one, five, fifteen,
		{Metric: Metric{ID: "system.threads", Group: "system", Title: "Threads", Help: "All threads of all programs.", Unit: count}, slot: 4},
	}
}

// readLoad parses "0.12 0.34 0.56 2/1234 5678".
func readLoad(r *reader, now []float64) {
	r.lines("/proc/loadavg", func(line []byte) {
		numbers(line, now[:3])
		for range 3 {
			_, line = field(line)
		}
		word, _ := field(line)
		running, threads, _ := bytes.Cut(word, []byte("/"))
		now[3], now[4] = number(running), number(threads)
	})
}

func frequencySource(r *reader, cores int) *source {
	var files []string
	defs := []def{{Metric: Metric{ID: "cpu.frequency", Group: "cpu", Title: "Clock speed", Help: "Average clock speed of all cores.", Unit: megahertz, Chart: "cpu.frequency"}, scale: 1e-3}}
	for core := range cores {
		n := strconv.Itoa(core)
		path := "/sys/devices/system/cpu/cpu" + n + "/cpufreq/scaling_cur_freq"
		if !r.readable(path) {
			continue
		}
		files = append(files, path)
		defs = append(defs, def{Metric: Metric{ID: "cpu.core" + n + ".frequency", Group: "cpu", Title: "Core " + n + ": clock speed", Help: "Current clock speed of this core.", Unit: megahertz, Chart: "cpu.frequencies"}, slot: len(files), scale: 1e-3})
	}
	if files == nil {
		return nil
	}
	return &source{name: "cpufreq", size: len(files) + 1, defs: defs, read: func(r *reader, now []float64) {
		sum, n := 0.0, 0.0
		for i, path := range files {
			v := r.number(path)
			if now[i+1] = v; !math.IsNaN(v) {
				sum, n = sum+v, n+1
			}
		}
		if n > 0 {
			now[0] = sum / n
		}
	}}
}
