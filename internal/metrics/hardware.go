package metrics

import (
	"bytes"
	"path"
	"slices"
	"strconv"
	"strings"

	"golang.org/x/sys/unix"
)

// Hardware is what the server is made of, as far as it can be read without rights. Unknown values stay empty or 0.
type Hardware struct {
	OS, Kernel, Arch, Machine string
	Virtual                   bool
	BootedAt                  int64
	CPU                       CPU
	MemoryTotal, MemoryUsed   int64
	SwapTotal, SwapUsed       int64
	Disks                     []Disk
	Spaces                    []Space
	Networks                  []Network
}

type CPU struct {
	Model                   string
	Sockets, Cores, Threads int
	MaxMHz                  int
	Temperature             float64 // 0 without a sensor, as in virtual machines
}

// Disk has the type nvme, ssd, hdd, virtual or raid. Raids names the arrays it is part of.
type Disk struct {
	Name, Model, Type string
	Raids             []string
	Bytes             int64
	Temperature       float64
}

// Space is a file system. Disk is the one disk or RAID it lies on, empty if there are several or none is known.
type Space struct {
	Path, FileSystem, Disk string
	Total, Used            int64
}

// Network is a network card. Mbps is 0 when unknown.
type Network struct {
	Name string
	Up   bool
	Mbps int
}

// ReadHardware reads everything anew; it is meant for a page that somebody opens.
func ReadHardware(root string) Hardware {
	r := &reader{root: root, buf: make([]byte, 32<<10)}
	h := Hardware{OS: r.osName(), CPU: r.cpu(), Disks: r.disks(), Spaces: r.spaces(), Networks: r.networks()}
	h.Machine, h.Virtual = r.machine()
	var uts unix.Utsname
	if unix.Uname(&uts) == nil {
		h.Kernel, h.Arch = unix.ByteSliceToString(uts.Release[:]), unix.ByteSliceToString(uts.Machine[:])
	}
	r.lines("/proc/stat", func(line []byte) {
		if key, rest := field(line); string(key) == "btime" {
			value, _ := field(rest)
			h.BootedAt = whole(number(value))
		}
	})
	const kib = 1024
	memory := make([]float64, 4)
	keyed("/proc/meminfo", "MemTotal", "MemAvailable", "SwapTotal", "SwapFree")(r, memory)
	h.MemoryTotal, h.MemoryUsed = whole(memory[0]*kib), whole((memory[0]-memory[1]-r.zfsCache())*kib)
	h.SwapTotal, h.SwapUsed = whole(memory[2]*kib), whole((memory[2]-memory[3])*kib)
	return h
}

// whole turns a missing value into 0.
func whole(v float64) int64 {
	if v > 0 {
		return int64(v)
	}
	return 0
}

func (r *reader) osName() (name string) {
	r.lines("/etc/os-release", func(line []byte) {
		if value, ok := bytes.CutPrefix(line, []byte("PRETTY_NAME=")); ok {
			name = string(bytes.Trim(value, `"`))
		}
	})
	return name
}

// machine leaves out the placeholders that some makers never replaced.
func (r *reader) machine() (name string, virtual bool) {
	r.lines("/proc/cpuinfo", func(line []byte) {
		if bytes.HasPrefix(line, []byte("flags")) && bytes.Contains(line, []byte(" hypervisor")) {
			virtual = true
		}
	})
	var parts []string
	for _, file := range []string{"sys_vendor", "product_name"} {
		text := r.text("/sys/class/dmi/id/" + file)
		switch strings.ToLower(text) {
		case "", "system manufacturer", "system product name", "to be filled by o.e.m.", "default string", "not specified", "o.e.m.":
			continue
		}
		if len(parts) == 0 || !strings.HasPrefix(text, parts[0]) {
			parts = append(parts, text)
		} else {
			parts[0] = text
		}
	}
	name = strings.Join(parts, " ")
	virtual = virtual || madeByHypervisor(name)
	return name, virtual
}

func madeByHypervisor(name string) bool {
	return slices.ContainsFunc([]string{"QEMU", "KVM", "VMware", "Virtual", "Xen", "Amazon Elastic Block", "Msft", "PersistentDisk", "BHYVE"}, func(maker string) bool {
		return strings.Contains(name, maker)
	})
}

func (r *reader) cpu() (c CPU) {
	r.lines("/proc/cpuinfo", func(line []byte) {
		if key, value, ok := bytes.Cut(line, []byte(":")); ok && c.Model == "" && string(bytes.TrimSpace(key)) == "model name" {
			c.Model = string(bytes.TrimSpace(value))
		}
	})
	sockets, cores := map[float64]bool{}, map[[2]float64]bool{}
	for _, dir := range r.glob("/sys/devices/system/cpu/cpu[0-9]*") {
		if !r.exists(dir + "/topology") { // switched off
			continue
		}
		socket := r.number(dir + "/topology/physical_package_id")
		c.Threads++
		sockets[float64(whole(socket))] = true // unknown counts as one
		cores[[2]float64{float64(whole(socket)), r.number(dir + "/topology/core_id")}] = true
		c.MaxMHz = max(c.MaxMHz, int(whole(r.number(dir+"/cpufreq/cpuinfo_max_freq")/1000)))
	}
	c.Sockets, c.Cores = len(sockets), len(cores)
	c.Temperature = r.processorTemperature()
	return c
}

func (r *reader) processorTemperature() float64 {
	for _, s := range sensorSources(r) {
		if s.name == "temp.cpu" {
			now := []float64{0}
			s.read(r, now)
			return degrees(now[0])
		}
	}
	return 0
}

func degrees(thousandths float64) float64 { return float64(whole(thousandths)) / 1000 }

func (r *reader) disks() []Disk {
	out := []Disk{}
	for _, dir := range r.glob("/sys/block/*") {
		d := Disk{Name: path.Base(dir), Bytes: whole(r.number(dir+"/size") * sector)}
		raid := r.exists(dir + "/md")
		if real := r.exists(dir + "/device"); !real && !raid || strings.HasPrefix(d.Name, "sr") || d.Bytes == 0 || r.number(dir+"/hidden") == 1 {
			continue
		}
		d.Model = strings.TrimSpace(r.text(dir + "/device/model"))
		vendor := r.text(dir + "/device/vendor")
		switch {
		case raid:
			d.Type, d.Model = "raid", strings.ToUpper(r.text(dir+"/md/level"))
		case strings.HasPrefix(d.Name, "vd"), strings.HasPrefix(d.Name, "xvd"), madeByHypervisor(vendor + " " + d.Model):
			d.Type = "virtual"
		case strings.HasPrefix(d.Name, "nvme"):
			d.Type = "nvme"
		case r.number(dir+"/queue/rotational") == 1:
			d.Type = "hdd"
		default:
			d.Type = "ssd"
		}
		for _, file := range append(r.glob(dir+"/device/hwmon*/temp1_input"), r.glob(dir+"/device/hwmon/hwmon*/temp1_input")...) {
			d.Temperature = degrees(r.number(file))
		}
		for _, md := range append(r.glob(dir+"/holders/md*"), r.glob(dir+"/"+d.Name+"*/holders/md*")...) {
			if name := path.Base(md); !slices.Contains(d.Raids, name) {
				d.Raids = append(d.Raids, name)
			}
		}
		out = append(out, d)
	}
	return out
}

// diskOf follows partitions and mappings (LVM, LUKS) down to the disk or RAID.
func (r *reader) diskOf(m mount) string {
	name := r.link("/sys/dev/block/" + m.kernelName)
	if name == "" { // btrfs has a device number of its own
		name = path.Base(m.device)
	}
	for range 8 {
		if whole := r.glob("/sys/block/*/" + name + "/partition"); len(whole) == 1 {
			name = path.Base(path.Dir(path.Dir(whole[0])))
		}
		if !strings.HasPrefix(name, "dm-") {
			break
		}
		below := r.glob("/sys/block/" + name + "/slaves/*")
		if len(below) != 1 {
			return ""
		}
		name = path.Base(below[0])
	}
	return name
}

func (r *reader) spaces() []Space {
	types := map[string]string{} // by device number
	r.lines("/proc/self/mountinfo", func(line []byte) {
		before, after, ok := strings.Cut(string(line), " - ")
		if f, g := strings.Fields(before), strings.Fields(after); ok && len(f) > 2 && len(g) > 0 {
			types[f[2]] = g[0]
		}
	})
	out := []Space{}
	for _, m := range mounts(r) {
		var st unix.Statfs_t
		if unix.Statfs(r.root+m.point, &st) != nil || st.Blocks == 0 || strings.HasPrefix(m.point, "/boot") {
			continue
		}
		block := st.Frsize
		// Without the blocks only root can fill, as df counts.
		used := int64(st.Blocks-st.Bfree) * block
		out = append(out, Space{Path: m.point, FileSystem: types[m.kernelName], Disk: r.diskOf(m), Total: used + int64(st.Bavail)*block, Used: used})
	}
	return out
}

// networks lists cards, not the bridges and tunnels that programs create.
func (r *reader) networks() []Network {
	out := []Network{}
	for _, dir := range r.glob("/sys/class/net/*") {
		if !r.exists(dir + "/device") {
			continue
		}
		n := Network{Name: path.Base(dir), Up: r.text(dir+"/operstate") == "up"}
		if speed, err := strconv.Atoi(r.text(dir + "/speed")); err == nil && speed > 0 && n.Up {
			n.Mbps = speed
		}
		out = append(out, n)
	}
	return out
}
