package metrics

import (
	"path"
	"strings"

	"golang.org/x/sys/unix"
)

// Columns of /proc/diskstats after the name, see Documentation/admin-guide/iostats.rst.
const (
	ioReads = iota
	_
	ioReadSectors
	ioReadMillis
	ioWrites
	_
	ioWriteSectors
	ioWriteMillis
	ioInFlight
	ioBusyMillis
	ioWaitMillis
	ioDiscards
	_
	ioDiscardSectors
	_
	ioFlushes
	ioFlushMillis
	diskSlots
)

const sector = 512

var diskMetrics = []def{
	{Metric: Metric{ID: "read", Title: "read", Help: "Data read from the disk.", Unit: bytesPerSec}, calc: rate, slot: ioReadSectors, scale: sector},
	{Metric: Metric{ID: "write", Title: "write", Help: "Data written to the disk.", Unit: bytesPerSec}, calc: rate, slot: ioWriteSectors, scale: sector},
	{Metric: Metric{ID: "reads", Title: "reads", Help: "Read operations per second.", Unit: perSecond, Chart: "ops"}, calc: rate, slot: ioReads},
	{Metric: Metric{ID: "writes", Title: "writes", Help: "Write operations per second.", Unit: perSecond, Chart: "ops"}, calc: rate, slot: ioWrites},
	{Metric: Metric{ID: "busy", Title: "busy", Help: "Share of time with at least one operation in progress. SSDs can do more even at 100 %.", Unit: percent, Chart: "busy", Max: 100}, calc: rate, slot: ioBusyMillis, scale: 0.1},
	{Metric: Metric{ID: "read_time", Title: "time per read", Help: "How long a read takes on average.", Unit: millis, Chart: "time", Virtual: true}, calc: share, slot: ioReadMillis, per: ioReads},
	{Metric: Metric{ID: "write_time", Title: "time per write", Help: "How long a write takes on average.", Unit: millis, Chart: "time", Virtual: true}, calc: share, slot: ioWriteMillis, per: ioWrites},
	{Metric: Metric{ID: "queue", Title: "queue", Help: "Operations waiting or in progress, on average.", Unit: count, Chart: "queue"}, calc: rate, slot: ioWaitMillis, scale: 1e-3},
	{Metric: Metric{ID: "in_flight", Title: "in progress", Help: "Operations in progress at this moment.", Unit: count, Chart: "queue"}, slot: ioInFlight},
	{Metric: Metric{ID: "discard", Title: "released", Help: "Space an SSD was told is free again.", Unit: bytesPerSec, Chart: "discard"}, calc: rate, slot: ioDiscardSectors, scale: sector},
	{Metric: Metric{ID: "flushes", Title: "flushes", Help: "How often data had to be on the disk for good at once. Databases do this for each change.", Unit: perSecond, Chart: "flushes"}, calc: rate, slot: ioFlushes},
	{Metric: Metric{ID: "flush_time", Title: "time per flush", Help: "How long such a flush takes on average.", Unit: millis, Chart: "time"}, calc: share, slot: ioFlushMillis, per: ioFlushes},
}

var allDisksMetrics = []def{
	{Metric: Metric{ID: "disk.read", Title: "Disks: read", Help: "Data read from all disks.", Unit: bytesPerSec, Chart: "disk", Default: true}, calc: rate, slot: ioReadSectors, scale: sector},
	{Metric: Metric{ID: "disk.write", Title: "Disks: write", Help: "Data written to all disks.", Unit: bytesPerSec, Chart: "disk", Default: true}, calc: rate, slot: ioWriteSectors, scale: sector},
	{Metric: Metric{ID: "disk.reads", Title: "Disks: reads", Help: "Read operations of all disks per second.", Unit: perSecond, Chart: "disk.ops"}, calc: rate, slot: ioReads},
	{Metric: Metric{ID: "disk.writes", Title: "Disks: writes", Help: "Write operations of all disks per second.", Unit: perSecond, Chart: "disk.ops"}, calc: rate, slot: ioWrites},
}

// diskSources covers real disks and Linux RAIDs. Loop, memory and mapped devices are left out.
func diskSources(r *reader) []*source {
	at := map[string]int{} // readings of a disk; those of all disks together come first
	physical := map[string]bool{}
	defs := grouped("disk", allDisksMetrics)
	size := diskSlots
	var raids []*source
	for _, dir := range r.glob("/sys/block/*") {
		dev := path.Base(dir)
		raid := r.exists(dir + "/md")
		if real := r.exists(dir + "/device"); (!real && !raid) || strings.HasPrefix(dev, "sr") || r.number(dir+"/size") == 0 || r.number(dir+"/hidden") == 1 {
			continue
		}
		physical[dev] = !raid
		at[dev] = size
		defs = append(defs, instance(diskMetrics, "disk", "disk."+slug(dev), "Disk activity ("+dev+")", size)...)
		size += diskSlots
		if file := dir + "/md/degraded"; raid && r.readable(file) {
			raids = append(raids, &source{name: file, size: 1, read: single(file), defs: []def{
				{Metric: Metric{ID: "raid." + slug(dev) + ".degraded", Group: "disk", Title: "RAID " + dev + ": missing disks", Help: "Disks that failed or were removed. Replace them soon, the RAID may not survive another failure.", Unit: count, Warn: 1, Default: true}},
			}})
		}
	}
	if len(at) == 0 {
		return nil
	}
	return append(raids, &source{name: "diskstats", size: size, defs: defs, read: func(r *reader, now []float64) {
		sum := now[:diskSlots]
		clear(sum)
		r.lines("/proc/diskstats", func(line []byte) {
			_, line = field(line)
			_, line = field(line)
			name, rest := field(line)
			first, ok := at[string(name)]
			if !ok {
				return
			}
			disk := now[first : first+diskSlots]
			numbers(rest, disk)
			if physical[string(name)] {
				for i, v := range disk {
					sum[i] += v
				}
			}
		})
	}})
}

const (
	spaceTotal = iota
	spaceUsed
	spaceUsable // used and what users without rights can still get, like df
	spaceFree
	inodesTotal
	inodesUsed
	spaceSlots
)

var mountMetrics = []def{
	{Metric: Metric{ID: "used", Title: "space used", Help: "Share of the space in use.", Unit: percent, ChartTitle: "how full it is", Max: 100, Warn: 85, Default: true}, calc: part, slot: spaceUsed, per: spaceUsable, scale: 100},
	{Metric: Metric{ID: "inodes", Title: "file entries used", Help: "Share of the possible number of files. When it is full, no file can be created even with free space.", Unit: percent, ChartTitle: "how full it is", Max: 100, Warn: 85, Default: true}, calc: part, slot: inodesUsed, per: inodesTotal, scale: 100},
	{Metric: Metric{ID: "used_bytes", Title: "used", Help: "Space in use.", Unit: bytesUnit, Chart: "bytes"}, slot: spaceUsed},
	{Metric: Metric{ID: "free", Title: "free", Help: "Space that is still free.", Unit: bytesUnit, Chart: "bytes"}, slot: spaceFree},
	{Metric: Metric{ID: "files", Title: "files", Help: "Number of files and folders.", Unit: count, Chart: "files"}, slot: inodesUsed},
}

var diskFS = index([]string{"ext2", "ext3", "ext4", "xfs", "btrfs", "f2fs", "zfs", "bcachefs", "jfs", "reiserfs", "vfat", "exfat", "ntfs3"})

type mount struct{ point, device, kernelName string }

// mounts lists local file systems once each, at their shortest path. Inside a systemd sandbox there are many extra
// bind mounts of the same file system, and hidden folders have an empty one on top.
func mounts(r *reader) []mount {
	top := map[string]mount{} // by path; the last one is on top
	r.lines("/proc/self/mountinfo", func(line []byte) {
		before, after, ok := strings.Cut(string(line), " - ")
		f, g := strings.Fields(before), strings.Fields(after)
		if !ok || len(f) < 5 || len(g) < 2 {
			return
		}
		m := mount{point: unescape(f[4])}
		if _, local := diskFS[g[0]]; local {
			m.device, m.kernelName = g[1], f[2]
		}
		top[m.point] = m
	})
	byDevice := map[string]mount{}
	for _, m := range top {
		if best, seen := byDevice[m.device]; m.device != "" && (!seen || len(m.point) < len(best.point) || (len(m.point) == len(best.point) && m.point < best.point)) {
			byDevice[m.device] = m
		}
	}
	return sortedValues(byDevice, func(m mount) string { return m.point })
}

// unescape undoes the octal escapes of blanks in mount paths.
func unescape(s string) string {
	return strings.NewReplacer(`\040`, " ", `\011`, "\t", `\012`, "\n", `\134`, `\`).Replace(s)
}

func mountSources(r *reader) (out []*source) {
	seen := map[string]bool{}
	for _, m := range mounts(r) {
		name := slug(m.point)
		if name == "" {
			name = "root"
		}
		if seen[name] {
			continue
		}
		seen[name] = true
		id := "space." + name
		defs := instance(mountMetrics, "disk", id, "Disk "+m.point, 0)
		for i := range defs {
			defs[i].Default = defs[i].Default && m.point == "/"
		}
		var st unix.Statfs_t
		if unix.Statfs(r.root+m.point, &st) != nil || st.Blocks == 0 {
			continue
		}
		total := float64(st.Blocks) * float64(st.Bsize)
		defs[2].Max, defs[3].Max = total, total
		if st.Files == 0 { // btrfs and vfat have no fixed number
			defs = append(defs[:1], defs[2:4]...)
		}
		out = append(out, &source{name: "statfs " + m.point, size: spaceSlots, defs: defs, read: func(r *reader, now []float64) {
			var st unix.Statfs_t
			if unix.Statfs(r.root+m.point, &st) != nil {
				return
			}
			block := float64(st.Bsize)
			now[spaceTotal] = float64(st.Blocks) * block
			now[spaceUsed] = float64(st.Blocks-st.Bfree) * block
			now[spaceFree] = float64(st.Bavail) * block
			now[spaceUsable] = now[spaceUsed] + now[spaceFree]
			now[inodesTotal] = float64(st.Files)
			now[inodesUsed] = float64(st.Files - st.Ffree)
		}})
		file := "/sys/fs/ext4/" + r.link("/sys/dev/block/"+m.kernelName) + "/errors_count"
		if r.readable(file) {
			out = append(out, &source{name: file, size: 1, read: single(file), defs: []def{
				{Metric: Metric{ID: id + ".errors", Group: "disk", Title: "Disk " + m.point + ": file system errors", Help: "Errors the file system noticed since its last check. More than 0 needs a file system check and a look at the disk.", Unit: count, Chart: id + ".errors", Warn: 1}},
			}})
		}
	}
	return out
}
