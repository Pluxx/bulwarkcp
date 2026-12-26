package metrics

import (
	"bytes"
	"math"
	"path"
)

var meminfoKeys = []string{
	"MemTotal", "MemAvailable", "MemFree", "Buffers", "Cached", "SwapTotal", "SwapFree", "SwapCached", "Dirty", "Writeback", "AnonPages", "Mapped", "Shmem",
	"SReclaimable", "SUnreclaim", "KernelStack", "PageTables", "Committed_AS", "CommitLimit", "Active", "Inactive", "Mlocked", "AnonHugePages", "HugePages_Total",
	"HugePages_Free", "HardwareCorrupted", "Percpu", "Zswap", "Zswapped",
}

// Readings worked out from others follow after those of the file.
const (
	memUsed = iota
	swapUsed
	hugeUsed
	memExtra
)

func memorySources(r *reader) []*source {
	keys := index(meminfoKeys)
	at := func(key string) int { return keys[key] }
	extra := len(meminfoKeys)
	total, swap := r.meminfo("MemTotal"), r.meminfo("SwapTotal")
	kb := func(id, key, title, help string) def {
		return def{Metric: Metric{ID: "memory." + id, Title: title, Help: help, Unit: bytesUnit, Chart: "memory.parts", Max: total}, slot: at(key), scale: 1024}
	}
	small := func(id, key, title, help string) def {
		d := kb(id, key, title, help)
		d.Chart, d.Max = "memory.kernel", 0
		return d
	}
	defs := []def{
		{Metric: Metric{ID: "memory.used", Title: "Memory", Help: "Memory that programs hold. File cache doesn't count, because it is given back on demand.", Unit: percent, Chart: "memory", Max: 100, Warn: 90, Default: true}, calc: part, slot: extra + memUsed, per: at("MemTotal"), scale: 100},
		{Metric: Metric{ID: "memory.used_bytes", Title: "Memory used", Help: "Memory that programs hold.", Unit: bytesUnit, Chart: "memory.parts", Max: total}, slot: extra + memUsed, scale: 1024},
		kb("available", "MemAvailable", "Memory available", "Memory new programs could get without swapping."),
		kb("free", "MemFree", "Memory unused", "Memory nobody uses, not even as cache. A low value is normal."),
		kb("cached", "Cached", "File cache", "Files kept in memory so that they don't have to be read again."),
		kb("buffers", "Buffers", "Disk buffers", "Cache for the structure of file systems."),
		kb("programs", "AnonPages", "Program data", "Memory programs asked for themselves, without files."),
		kb("mapped", "Mapped", "Mapped files", "Files and libraries that programs have open in memory."),
		kb("shared", "Shmem", "Shared memory", "Memory shared between programs and files in /tmp-like memory disks."),
		kb("active", "Active", "Memory recently used", "Memory used a moment ago."),
		kb("inactive", "Inactive", "Memory not used lately", "The first memory to be given up when it gets tight."),
		kb("committed", "Committed_AS", "Memory promised to programs", "Memory programs asked for, whether they use it or not."),
		kb("huge_transparent", "AnonHugePages", "Memory in large pages", "Program data in large pages, which are faster to look up."),
		small("dirty", "Dirty", "Waiting to be written", "Changed files that aren't on the disk yet."),
		small("writeback", "Writeback", "Being written", "Changed files on their way to the disk."),
		small("slab", "SUnreclaim", "Kernel data", "Kernel memory that can't be given back."),
		small("slab_reclaimable", "SReclaimable", "Kernel cache", "Kernel memory that is given back on demand."),
		small("kernel_stack", "KernelStack", "Kernel stacks", "Grows with the number of threads."),
		small("page_tables", "PageTables", "Page tables", "Lists of which program owns which memory."),
		small("percpu", "Percpu", "Per-core data", "Kernel memory kept once for each core."),
		small("locked", "Mlocked", "Memory locked in place", "Memory that may not be swapped out."),
		{Metric: Metric{ID: "memory.corrupted", Title: "Defective memory", Help: "Memory the kernel stopped using after hardware errors. It should be 0.", Unit: bytesUnit, Warn: 1}, slot: at("HardwareCorrupted"), scale: 1024},
	}
	if r.meminfo("HugePages_Total") > 0 {
		defs = append(defs, def{Metric: Metric{ID: "memory.huge_reserved", Title: "Reserved large pages", Help: "Share of the reserved large pages in use.", Unit: percent, Max: 100}, calc: part, slot: extra + hugeUsed, per: at("HugePages_Total"), scale: 100})
	}
	if swap > 0 {
		defs = append(defs,
			def{Metric: Metric{ID: "swap.used", Title: "Swap", Help: "Memory moved to disk. Constantly high values mean the server needs more memory.", Unit: percent, Chart: "memory", Max: 100, Warn: 80, Default: true}, calc: part, slot: extra + swapUsed, per: at("SwapTotal"), scale: 100},
			def{Metric: Metric{ID: "swap.used_bytes", Title: "Swap used", Help: "Memory moved to disk.", Unit: bytesUnit, Chart: "swap", Max: swap}, slot: extra + swapUsed, scale: 1024},
			def{Metric: Metric{ID: "swap.cached", Title: "Swap also in memory", Help: "Swapped memory that was read back but still has its copy on disk.", Unit: bytesUnit, Chart: "swap", Max: swap}, slot: at("SwapCached"), scale: 1024},
			def{Metric: Metric{ID: "swap.zswap", Title: "Compressed swap", Help: "Memory the compressed copy of swapped data needs.", Unit: bytesUnit, Chart: "swap"}, slot: at("Zswap"), scale: 1024},
		)
	}
	read := keyed("/proc/meminfo", meminfoKeys...)
	out := []*source{{name: "meminfo", size: extra + memExtra, defs: grouped("memory", defs), read: func(r *reader, now []float64) {
		read(r, now)
		now[extra+memUsed] = now[at("MemTotal")] - now[at("MemAvailable")] - r.zfsCache()
		now[extra+swapUsed] = now[at("SwapTotal")] - now[at("SwapFree")]
		now[extra+hugeUsed] = now[at("HugePages_Total")] - now[at("HugePages_Free")]
	}}}
	if r.exists("/proc/vmstat") {
		out = append(out, vmstat())
	}
	return append(append(out, zram(r)...), eccSources(r)...)
}

const arcstats = "/proc/spl/kstat/zfs/arcstats"

// zfsCache is the part of the file cache of ZFS, in kB, that is given back on demand. The kernel counts all of it as used.
func (r *reader) zfsCache() float64 {
	size, least := 0.0, 0.0
	r.lines(arcstats, func(line []byte) { // name, type, value
		name, rest := field(line)
		_, rest = field(rest)
		value, _ := field(rest)
		switch string(name) {
		case "size":
			size = number(value)
		case "c_min":
			least = number(value)
		}
	})
	return max(0, size-least) / 1024
}

// meminfo returns one value in bytes, or for pages their number times 1024.
func (r *reader) meminfo(key string) float64 {
	now := []float64{math.NaN()}
	keyed("/proc/meminfo", key)(r, now)
	return now[0] * 1024
}

func vmstat() *source {
	const pageKB = 1024 // pgpgin and pgpgout count kilobytes
	event := func(slot int, id, chart, title, help string) def {
		return def{Metric: Metric{ID: id, Group: "memory", Title: title, Help: help, Unit: perSecond, Chart: chart}, calc: rate, slot: slot}
	}
	page := func(slot int, id, chart, title, help string, scale float64) def {
		d := event(slot, id, chart, title, help)
		d.Unit, d.scale, d.Virtual = bytesPerSec, scale, chart == "swap.traffic"
		return d
	}
	killed := event(6, "memory.oom_kills", "", "Programs ended for lack of memory", "Programs the kernel ended because memory ran out.")
	killed.Warn, killed.Default, killed.Virtual = 0.001, true, true
	return &source{name: "vmstat", size: 9,
		read: keyed("/proc/vmstat", "pswpin", "pswpout", "pgpgin", "pgpgout", "pgfault", "pgmajfault", "oom_kill", "pgscan_direct", "pgsteal_kswapd"),
		defs: []def{
			page(0, "swap.in", "swap.traffic", "Read from swap", "Data fetched back from swap. Constant traffic makes everything slow.", 4096),
			page(1, "swap.out", "swap.traffic", "Written to swap", "Data moved out to swap.", 4096),
			page(2, "memory.paged_in", "memory.paging", "Read from disks", "Data read from disks into memory.", pageKB),
			page(3, "memory.paged_out", "memory.paging", "Written to disks", "Data written from memory to disks.", pageKB),
			event(4, "memory.faults", "memory.faults", "Page requests", "How often programs touch memory for the first time."),
			event(5, "memory.major_faults", "memory.faults", "Page requests from disk", "How often a program has to wait because its memory must be read from disk."),
			killed,
			event(7, "memory.direct_reclaim", "memory.reclaim", "Urgent searches for memory", "Pages checked while a program waits for memory. More than 0 means memory is tight."),
			event(8, "memory.reclaim", "memory.reclaim", "Memory given back", "Pages freed in the background."),
		}}
}

func zram(r *reader) (out []*source) {
	for _, file := range r.glob("/sys/block/zram*/mm_stat") {
		if r.number(file) == 0 && r.number(path.Dir(file)+"/disksize") == 0 {
			continue
		}
		dev := path.Base(path.Dir(file))
		out = append(out, &source{name: file, size: 3, defs: instance([]def{
			{Metric: Metric{ID: "stored", Title: "stored data", Help: "Swapped data before compression.", Unit: bytesUnit, ChartTitle: "before and after compression"}, slot: 0},
			{Metric: Metric{ID: "used", Title: "memory needed", Help: "Memory the compressed data takes.", Unit: bytesUnit, ChartTitle: "before and after compression"}, slot: 2},
			{Metric: Metric{ID: "ratio", Title: "compressed to", Help: "Size after compression in relation to before.", Unit: percent, Chart: "ratio", Max: 100}, calc: part, slot: 2, per: 0, scale: 100},
		}, "memory", "swap."+slug(dev), "Compressed swap "+dev, 0), read: func(r *reader, now []float64) {
			r.lines(file, func(line []byte) { numbers(line, now) })
		}})
	}
	return out
}

// eccSources shows errors of memory modules that can detect them.
func eccSources(r *reader) (out []*source) {
	for _, dir := range r.glob("/sys/devices/system/edac/mc/mc[0-9]*") {
		mc := path.Base(dir)
		for _, k := range []struct{ file, id, title, help string }{
			{"ce_count", "corrected", "corrected errors", "Memory errors the hardware repaired since the start. A growing number announces a failing module."},
			{"ue_count", "uncorrected", "uncorrected errors", "Memory errors that could not be repaired since the start. Replace the module."},
		} {
			if file := dir + "/" + k.file; r.readable(file) {
				out = append(out, &source{name: file, size: 1, read: single(file), defs: instance([]def{
					{Metric: Metric{ID: k.id, Title: k.title, Help: k.help, Unit: count, ChartTitle: "errors", Warn: 1}},
				}, "memory", "memory."+mc, "Memory controller "+mc[2:], 0)})
			}
		}
	}
	return out
}

// Pressure is time lost to waiting, from the total counters in microseconds.
func readPressure(file string) func(*reader, []float64) {
	return func(r *reader, now []float64) {
		r.lines(file, func(line []byte) {
			i := bytes.LastIndexByte(line, '=')
			switch {
			case i < 0:
			case bytes.HasPrefix(line, []byte("some")):
				now[0] = number(line[i+1:])
			case bytes.HasPrefix(line, []byte("full")):
				now[1] = number(line[i+1:])
			}
		})
	}
}

func pressureSources(r *reader) (out []*source) {
	for _, p := range []struct{ id, group, what, some, full string }{
		{"cpu", "cpu", "processor", "Share of time in which at least one program waited for a free core.", ""},
		{"memory", "memory", "memory", "Share of time in which at least one program waited for memory.", "Share of time in which all programs waited for memory and nothing got done."},
		{"io", "disk", "disks", "Share of time in which at least one program waited for a disk.", "Share of time in which all programs waited for disks and nothing got done."},
		{"irq", "cpu", "interrupts", "", "Share of time lost to interrupts."},
	} {
		file := "/proc/pressure/" + p.id
		if !r.lines(file, func([]byte) {}) {
			continue
		}
		s := &source{name: file, size: 2, read: readPressure(file)}
		if p.some != "" {
			s.defs = append(s.defs, def{Metric: Metric{ID: "pressure." + p.id, Group: p.group, Title: "Waiting for " + p.what, Help: p.some, Unit: percent, Chart: "pressure", Max: 100, Warn: 40}, calc: rate, scale: 1e-4})
		}
		if p.full != "" {
			s.defs = append(s.defs, def{Metric: Metric{ID: "pressure." + p.id + ".full", Group: p.group, Title: "Everything waits for " + p.what, Help: p.full, Unit: percent, Chart: "pressure", Max: 100, Warn: 20, Default: p.id != "irq", Virtual: p.id != "irq"}, calc: rate, slot: 1, scale: 1e-4})
		}
		out = append(out, s)
	}
	return out
}
