// Package metrics measures the server by reading /proc, /sys and cgroups. It needs no rights and starts no program.
//
// A source reads one file, or a few that belong together, into a row of numbers. Metrics are entries in tables that say
// which of these numbers they show and how. Only sources with a metric that is switched on are read.
package metrics

import (
	"math"
	"slices"
	"strconv"
	"strings"
	"time"
)

const (
	percent     = "percent"
	bytesUnit   = "bytes"
	bytesPerSec = "bytes_per_second"
	perSecond   = "per_second"
	count       = "count"
	celsius     = "celsius"
	rpm         = "rpm"
	watts       = "watts"
	volts       = "volts"
	megahertz   = "megahertz"
	seconds     = "seconds"
	millis      = "milliseconds"
)

// Metric is one entry of the catalog. Metrics with the same Chart belong into one chart. Max and Warn are 0 when unknown.
type Metric struct {
	ID, Group, Title, Help, Unit, Chart string
	ChartTitle                          string // for charts that can show several metrics
	Max, Warn                           float64
	Default, Enabled                    bool
	Virtual                             bool  // recorded by default only on a virtual server, where Discover keeps the mark
	SiteID                              int64 // set for metrics of a site
}

// Rate reports whether the value is an amount per second.
func (m Metric) Rate() bool { return m.Unit == bytesPerSec || m.Unit == perSecond }

type calc uint8

const (
	gauge calc = iota // the reading
	part              // the reading in relation to the reading per
	rate              // growth per second
	share             // growth in relation to the growth of the reading per
)

// def says how a metric follows from the readings of its source.
type def struct {
	Metric
	calc      calc
	slot, per int
	scale     float64 // 0 means 1
	value     float64
}

// source fills now with readings; those it leaves out stay NaN.
type source struct {
	name      string
	size      int
	read      func(r *reader, now []float64)
	defs      []def
	active    bool
	now, prev []float64
	at        time.Time
	elapsed   float64 // seconds between prev and now, 0 without prev
}

// Collector measures. It is not safe for concurrent use.
type Collector struct {
	reader  reader
	sources []*source
	virtual *bool // doesn't change while the server runs
}

// New returns a collector for the file system below root; "" is the server itself.
func New(root string) *Collector {
	return &Collector{reader: reader{root: root, buf: make([]byte, 32<<10)}}
}

// Discover looks for everything that can be measured now. Counters of known sources carry on.
func (c *Collector) Discover(o Options) {
	old := map[string]*source{}
	for _, s := range c.sources {
		old[s.name] = s
	}
	c.sources = c.sources[:0:0]
	r := &c.reader
	if c.virtual == nil {
		_, virtual := r.machine()
		c.virtual = &virtual
	}
	for _, family := range [][]*source{
		cpuSources(r), memorySources(r), diskSources(r), mountSources(r), networkSources(r), pressureSources(r), sensorSources(r), systemSources(r),
		serviceSources(r), siteSources(r, o.Sites), stackSources(r, o.Stacks),
	} {
		c.sources = append(c.sources, family...)
	}
	for _, s := range c.sources {
		for i := range s.defs {
			d := &s.defs[i]
			d.value = math.NaN()
			if d.ChartTitle == "" {
				d.ChartTitle = chartTitles[d.Chart]
			}
			d.Virtual = d.Virtual && *c.virtual
			d.Default = d.Default || d.Virtual
			d.Enabled = o.enabled(d.Metric)
			s.active = s.active || d.Enabled
		}
		if before := old[s.name]; before != nil && s.sameLayout(before) {
			s.now, s.prev, s.at = before.now, before.prev, before.at
		}
	}
}

func (s *source) sameLayout(o *source) bool {
	return s.size == o.size && slices.EqualFunc(s.defs, o.defs, func(a, b def) bool { return a.ID == b.ID })
}

// Catalog lists every metric of this server.
func (c *Collector) Catalog() []Metric {
	var all []Metric
	for _, s := range c.sources {
		for _, d := range s.defs {
			all = append(all, d.Metric)
		}
	}
	return all
}

// Sample reads the active sources. Rates need two samples.
func (c *Collector) Sample(now time.Time) {
	for _, s := range c.sources {
		if s.active {
			s.sample(&c.reader, now)
		}
	}
}

// Reset forgets the last sample, so that the next one doesn't show the mean of a long pause.
func (c *Collector) Reset() {
	for _, s := range c.sources {
		s.at = time.Time{}
	}
}

func (s *source) sample(r *reader, at time.Time) {
	if s.now == nil {
		s.now, s.prev = make([]float64, s.size), make([]float64, s.size)
	}
	s.now, s.prev = s.prev, s.now
	for i := range s.now {
		s.now[i] = math.NaN()
	}
	s.read(r, s.now)
	s.elapsed = 0
	if !s.at.IsZero() {
		s.elapsed = at.Sub(s.at).Seconds()
	}
	s.at = at
	for i := range s.defs {
		if s.defs[i].Enabled {
			s.defs[i].value = s.derive(&s.defs[i])
		}
	}
}

// derive returns NaN for a missing reading and for a counter that went back, because it wrapped or its device is a new one.
func (s *source) derive(d *def) float64 {
	v := s.now[d.slot]
	switch d.calc {
	case part:
		v = ratio(v, s.now[d.per])
	case rate, share:
		if s.elapsed <= 0 {
			return math.NaN()
		}
		if v -= s.prev[d.slot]; v < 0 {
			return math.NaN()
		}
		if d.calc == rate {
			v /= s.elapsed
		} else {
			v = ratio(v, s.now[d.per]-s.prev[d.per])
		}
	}
	if d.scale != 0 {
		v *= d.scale
	}
	if d.Unit == percent && d.Max == 100 {
		v = min(v, 100)
	}
	return v
}

func ratio(a, b float64) float64 {
	switch {
	case b > 0:
		return a / b
	case b == 0:
		return 0
	}
	return math.NaN()
}

// Values calls fn with every metric that has a value.
func (c *Collector) Values(fn func(Metric, float64)) {
	for _, s := range c.sources {
		if !s.active {
			continue
		}
		for i := range s.defs {
			if d := &s.defs[i]; d.Enabled && !math.IsNaN(d.value) {
				fn(d.Metric, d.value)
			}
		}
	}
}

// AppendJSON adds the values of a site, or with 0 those of the server, as a JSON object of id to value.
// With all it adds everything.
func (c *Collector) AppendJSON(buf []byte, siteID int64, all bool) []byte {
	buf = append(buf, '{')
	first := true
	for _, s := range c.sources {
		if !s.active || (!all && s.defs[0].SiteID != siteID) {
			continue
		}
		for i := range s.defs {
			d := &s.defs[i]
			if !d.Enabled || math.IsNaN(d.value) {
				continue
			}
			if !first {
				buf = append(buf, ',')
			}
			first = false
			buf = append(buf, '"')
			buf = append(buf, d.ID...) // only a-z, 0-9, ".", "-" and "_", see slug
			buf = append(buf, '"', ':')
			buf = strconv.AppendFloat(buf, d.value, 'g', 5, 64)
		}
	}
	return append(buf, '}')
}

// instance copies the metrics of a kind of device for one device, whose readings start at offset.
func instance(defs []def, group, id, title string, offset int) []def {
	out := slices.Clone(defs)
	for i := range out {
		d := &out[i]
		d.Group = group
		d.ID = id + "." + d.ID
		d.Title = title + ": " + d.Title
		if d.ChartTitle == "" {
			d.ChartTitle = deviceCharts[group][d.Chart]
		}
		if d.ChartTitle != "" {
			d.ChartTitle = title + ": " + d.ChartTitle
		}
		d.Chart = strings.TrimSuffix(id+"."+d.Chart, ".")
		d.slot += offset
		d.per += offset
	}
	return out
}

func grouped(group string, defs []def) []def {
	out := slices.Clone(defs)
	for i := range out {
		out[i].Group = group
	}
	return out
}

// slug makes a name from the kernel usable in an id.
func slug(s string) string {
	out := strings.Map(func(c rune) rune {
		switch {
		case c >= 'a' && c <= 'z', c >= '0' && c <= '9', c == '_':
			return c
		case c >= 'A' && c <= 'Z':
			return c + 'a' - 'A'
		}
		return '-'
	}, s)
	return strings.Trim(out, "-")
}

// OfDevice tells whether a metric names a single disk, mount, network card or stack and so shows how the server is built and used.
func OfDevice(id string) bool {
	kind, rest, _ := strings.Cut(id, ".")
	switch kind {
	case "raid", "stack":
		return true
	case "space":
		return !strings.HasPrefix(rest, "root.")
	case "disk", "net": // disk.read is the sum of all, disk.sda.read isn't
		return strings.Contains(rest, ".")
	}
	return false
}
