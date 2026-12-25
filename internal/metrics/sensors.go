package metrics

import (
	"path"
	"slices"
	"strconv"
	"strings"
)

// chipNames explains the drivers people meet most.
var chipNames = map[string]string{
	"coretemp": "Processor", "k10temp": "Processor", "zenpower": "Processor", "cpu_thermal": "Processor", "nvme": "NVMe disk", "drivetemp": "Disk", "jc42": "Memory module",
	"spd5118": "Memory module", "acpitz": "Mainboard", "amdgpu": "Graphics", "nouveau": "Graphics", "pch_cannonlake": "Chipset", "x86_pkg_temp": "Processor",
}

type sensor struct {
	id, title, file string
	chip, label     string
	warn            float64
}

var sensorKinds = []struct {
	prefix, id, group, noun, unit, help string
	files                               []string
	scale                               float64
}{
	{"temp", "temp", "temperature", "temperature", celsius, "Temperature reported by the hardware.", []string{"temp*_input"}, 1e-3},
	{"fan", "fan", "temperature", "fan speed", rpm, "Speed of a fan. 0 means it stands still or isn't connected.", []string{"fan*_input"}, 1},
	{"in", "volt", "power", "voltage", volts, "Voltage reported by the hardware.", []string{"in*_input"}, 1e-3},
	{"power", "power", "power", "power", watts, "Power drawn right now.", []string{"power*_average", "power*_input"}, 1e-6},
}

func sensorSources(r *reader) (out []*source) {
	var temps []sensor
	used := map[string]bool{}
	add := func(kind int, s sensor) {
		k := sensorKinds[kind]
		base := s.id
		for n := 2; used[s.id]; n++ {
			s.id = base + "-" + strconv.Itoa(n)
		}
		used[s.id] = true
		out = append(out, &source{name: s.file, size: 1, read: single(s.file), defs: []def{
			{Metric: Metric{ID: s.id, Group: k.group, Title: s.title, Help: k.help, Unit: k.unit, Chart: k.id, Warn: s.warn}, scale: k.scale},
		}})
		if k.id == "temp" {
			temps = append(temps, s)
		}
	}

	chips := r.glob("/sys/class/hwmon/hwmon*")
	names := map[string]int{}
	for _, dir := range chips {
		names[r.text(dir+"/name")]++
	}
	zones := map[string]bool{} // thermal zones that also appear as a chip
	for _, dir := range chips {
		name := r.text(dir + "/name")
		zones[name] = true
		id, title := slug(name), chipNames[name]
		if title == "" {
			title = name
		}
		if names[name] > 1 { // the number of hwmonN changes between starts, the device behind it doesn't
			device := r.link(dir + "/device")
			id, title = id+"-"+slug(device), title+" "+device
		}
		for kind, k := range sensorKinds {
			for _, pattern := range k.files {
				for _, file := range r.glob(dir + "/" + pattern) {
					if !r.readable(file) {
						continue
					}
					channel, _, _ := strings.Cut(path.Base(file), "_")
					label := r.text(dir + "/" + channel + "_label")
					title := title + " " + k.noun
					s := sensor{id: k.id + "." + id, title: title, file: file, chip: name, label: label}
					switch {
					case label != "":
						s.id, s.title = s.id+"."+slug(label), title+": "+label
					case len(r.glob(dir+"/"+pattern)) > 1:
						s.id, s.title = s.id+"."+channel, title+": "+channel
					}
					if k.id == "temp" {
						s.warn = r.temperatureLimit(dir + "/" + channel)
					}
					add(kind, s)
				}
			}
		}
	}
	for _, dir := range r.glob("/sys/class/thermal/thermal_zone*") {
		name, file := r.text(dir+"/type"), dir+"/temp"
		if name == "" || zones[name] || !r.readable(file) {
			continue
		}
		title := chipNames[name]
		if title == "" {
			title = name
		}
		add(0, sensor{id: "temp." + slug(name), title: title + " temperature", file: file, chip: name})
	}
	if s := processorSensor(temps); s != nil {
		out = append(out, s)
	}
	return append(out, raplSources(r)...)
}

// temperatureLimit returns the limit the maker sets, or 0. Some chips report nonsense such as 0 or 65262 degrees.
func (r *reader) temperatureLimit(channel string) float64 {
	for _, limit := range []string{"_max", "_crit"} {
		if v := r.number(channel+limit) / 1000; v >= 40 && v <= 120 {
			return v
		}
	}
	return 0
}

// processorSensor adds temp.cpu, which has the same name on every server.
func processorSensor(temps []sensor) *source {
	best, rank := sensor{}, 0
	for _, s := range temps {
		n := 0
		switch {
		case s.chip == "coretemp" && strings.HasPrefix(s.label, "Package"), slices.Contains([]string{"k10temp", "zenpower"}, s.chip) && s.label == "Tctl":
			n = 3
		case s.chip == "k10temp", s.chip == "zenpower", s.chip == "x86_pkg_temp", strings.HasPrefix(s.chip, "cpu"):
			n = 2
		case s.chip == "coretemp":
			n = 1
		}
		if n > rank {
			best, rank = s, n
		}
	}
	if rank == 0 {
		return nil
	}
	if best.warn == 0 {
		best.warn = 85
	}
	return &source{name: "temp.cpu", size: 1, read: single(best.file), defs: []def{
		{Metric: Metric{ID: "temp.cpu", Group: "temperature", Title: "Processor temperature", Help: "Above the limit the processor slows itself down.", Unit: celsius, Chart: "temp", Warn: best.warn, Default: true}, scale: 1e-3},
	}}
}

// raplSources reads the energy counters of the processor. The kernel lets only root read them unless told otherwise.
func raplSources(r *reader) (out []*source) {
	for _, dir := range r.glob("/sys/class/powercap/intel-rapl:*") {
		file := dir + "/energy_uj"
		if !r.readable(file) {
			continue
		}
		zone := strings.TrimPrefix(path.Base(dir), "intel-rapl:")
		name := r.text(dir + "/name")
		out = append(out, &source{name: file, size: 1, read: single(file), defs: []def{
			{Metric: Metric{ID: "power.rapl-" + slug(zone), Group: "power", Title: "Processor power: " + name, Help: "Power this part of the processor draws.", Unit: watts, Chart: "power"}, calc: rate, scale: 1e-6},
		}})
	}
	return out
}
