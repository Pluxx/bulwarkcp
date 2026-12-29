package metrics

import (
	"encoding/json"
	"fmt"
	"math"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"
	"time"
)

// server is a small tree of kernel files.
type server struct {
	t    testing.TB
	root string
}

func (s server) write(path, content string) {
	s.t.Helper()
	full := filepath.Join(s.root, path)
	if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
		s.t.Fatal(err)
	}
	if err := os.WriteFile(full, []byte(content+"\n"), 0o644); err != nil {
		s.t.Fatal(err)
	}
}

func newServer(t testing.TB) server {
	s := server{t, t.TempDir()}
	for path, content := range map[string]string{
		"/proc/stat": "cpu  100 0 50 800 50 0 0 0 0 0\ncpu0 100 0 50 300 50 0 0 0 0 0\ncpu1 0 0 0 500 0 0 0 0 0 0\nintr 1000 " + strings.Repeat("0 ", 40000) +
			"\nctxt 5000\nbtime 1\nprocesses 100\nprocs_running 2\nprocs_blocked 1\nsoftirq 10 1 2",
		"/proc/loadavg":                                            "0.50 1.25 2.00 3/456 789",
		"/proc/meminfo":                                            "MemTotal:  1000 kB\nMemFree: 100 kB\nMemAvailable:  400 kB\nSwapTotal: 200 kB\nSwapFree: 150 kB\nHugePages_Total: 0",
		"/proc/vmstat":                                             "pswpin 1\npswpout 2\noom_kill 0",
		"/proc/pressure/cpu":                                       "some avg10=0.00 avg60=0.00 avg300=0.00 total=1000000\nfull avg10=0.00 avg60=0.00 avg300=0.00 total=0",
		"/proc/diskstats":                                          "   7       0 loop0 9 9 9 9 9 9 9 9 9 9 9\n   8       0 sda 100 0 2000 50 10 0 4000 100 1 500 700 0 0 0 0 5 10\n   8      16 sdb 1 0 8 1 0 0 0 0 0 0 0 0 0 0 0 0 0",
		"/sys/block/loop0/size":                                    "100",
		"/sys/block/sda/size":                                      "100",
		"/sys/block/sda/device/x":                                  "",
		"/sys/block/sdb/size":                                      "100",
		"/sys/block/sdb/device/x":                                  "",
		"/sys/block/sr0/size":                                      "100",
		"/sys/block/sr0/device/x":                                  "",
		"/sys/block/md0/size":                                      "100",
		"/sys/block/md0/md/degraded":                               "1",
		"/proc/net/dev":                                            "Inter-| Receive\n face |bytes\n    lo: 9 9 9 9 9 9 9 9 9 9 9 9 9 9 9 9\n  eth0:1000 10 0 0 0 0 0 0 2000 20 0 0 0 0 0 0",
		"/sys/class/net/lo/uevent":                                 "INTERFACE=lo",
		"/sys/class/net/veth1/uevent":                              "INTERFACE=veth1",
		"/sys/class/net/eth0/speed":                                "1000",
		"/proc/net/snmp":                                           "Tcp: RtoMin CurrEstab RetransSegs\nTcp: 200 7 40\nUdp: InDatagrams\nUdp: 11",
		"/proc/net/sockstat":                                       "sockets: used 290\nTCP: inuse 5 orphan 1 tw 2 alloc 8 mem 3\nUDP: inuse 4 mem 0",
		"/proc/net/tcp":                                            "  sl  local_address rem_address   st tx_queue rx_queue tr tm->when retrnsmt   uid\n   0: 0100007F:0CEA 00000000:0000 0A 00000000:00000000 00:00000000 00000000     0        0 1\n   1: 0100007F:0CEA 0100007F:1000 08 00000000:00000000 00:00000000 00000000     0        0 1",
		"/proc/net/softnet_stat":                                   "00000010 00000002 0000000a 0\n00000010 00000001 00000000 0",
		"/sys/class/hwmon/hwmon0/name":                             "nvme",
		"/sys/class/hwmon/hwmon0/temp1_input":                      "41850",
		"/sys/class/hwmon/hwmon0/temp1_label":                      "Composite",
		"/sys/class/hwmon/hwmon0/temp1_max":                        "81850",
		"/sys/class/hwmon/hwmon1/name":                             "coretemp",
		"/sys/class/hwmon/hwmon1/temp1_input":                      "50000",
		"/sys/class/hwmon/hwmon1/temp1_label":                      "Package id 0",
		"/sys/class/hwmon/hwmon1/temp2_input":                      "48000",
		"/sys/class/hwmon/hwmon1/temp2_label":                      "Core 0",
		"/sys/class/hwmon/hwmon2/name":                             "nct6798",
		"/sys/class/hwmon/hwmon2/fan1_input":                       "1200",
		"/sys/class/hwmon/hwmon2/fan2_input":                       "0",
		"/sys/class/hwmon/hwmon2/in0_input":                        "1016",
		"/sys/class/thermal/thermal_zone0/type":                    "x86_pkg_temp",
		"/sys/class/thermal/thermal_zone0/temp":                    "50000",
		"/sys/class/powercap/intel-rapl:0/name":                    "package-0",
		"/sys/class/powercap/intel-rapl:0/energy_uj":               "1000000",
		"/proc/uptime":                                             "3600.55 7000.00",
		"/proc/42/stat":                                            "42 (a) b) Z 1",
		"/proc/43/stat":                                            "43 (nginx) S 1",
		"/etc/passwd":                                              "root:x:0:0::/:/bin/sh\nc_game:x:1005:1005::/srv/stacks/game:/bin/false",
		"/sys/fs/cgroup/system.slice/nginx.service/memory.current": "4096",
		"/sys/fs/cgroup/system.slice/nginx.service/cpu.stat":       "usage_usec 1000000\nuser_usec 600000",
		"/sys/fs/cgroup/system.slice/nginx.service/io.stat":        "8:0 rbytes=100 wbytes=200 rios=1 wios=2 dbytes=0 dios=0\n8:16 rbytes=1 wbytes=2 rios=1 wios=2",
		"/sys/fs/cgroup/bulwarkcpsite.slice/bulwarkcpsite-shop.slice/memory.current":                  "8192",
		"/sys/fs/cgroup/user.slice/user-1005.slice/pids.current":                                      "12",
		"/sys/fs/cgroup/system.slice/system-postgresql.slice/postgresql@16-main.service/pids.current": "6",
	} {
		s.write(path, content)
	}
	return s
}

func everything(o Options, c *Collector) Options {
	c.Discover(o)
	o.Selected = []string{}
	for _, m := range c.Catalog() {
		o.Selected = append(o.Selected, m.ID)
	}
	return o
}

func values(c *Collector) map[string]float64 {
	out := map[string]float64{}
	c.Values(func(m Metric, v float64) { out[m.ID] = v })
	return out
}

func TestSample(t *testing.T) {
	s := newServer(t)
	c := New(s.root)
	c.Discover(everything(Options{Sites: []Site{{7, "shop"}, {8, "asleep"}}, Stacks: []string{"game", "gone"}}, c))
	start := time.Unix(1000, 0)
	c.Sample(start)
	first := values(c)
	for id, want := range map[string]float64{
		"load.5": 1.25, "system.threads": 456, "memory.used": 60, "memory.used_bytes": 600 * 1024, "swap.used": 25, "system.running": 2,
		"raid.md0.degraded": 1, "tcp.established": 7, "tcp.memory": 3 * 4096, "tcp.time_wait": 2, "tcp.close_wait": 1, "tcp.listening": 1, "udp.sockets": 4,
		"temp.nvme.composite": 41.85, "temp.cpu": 50, "temp.coretemp.core-0": 48, "fan.nct6798.fan1": 1200, "volt.nct6798": 1.016, "system.uptime": 3600.55,
		"system.processes": 2, "system.zombies": 1, "service.nginx.memory": 4096, "site.shop.memory": 8192, "stack.game.tasks": 12, "service.postgresql-16-main.tasks": 6, "disk.sda.in_flight": 1,
	} {
		if got, ok := first[id]; !ok || math.Abs(got-want) > 1e-9 {
			t.Errorf("%s: %v %v, want %v", id, got, ok, want)
		}
	}
	for _, id := range []string{"cpu.used", "disk.read", "net.in", "service.nginx.cpu"} {
		if _, ok := first[id]; ok {
			t.Errorf("%s has a value after one sample", id)
		}
	}
	for id := range first {
		if strings.Contains(id, "loop") || strings.Contains(id, "sr0") || strings.Contains(id, "net.lo") || strings.Contains(id, "veth") || strings.Contains(id, "asleep") {
			t.Errorf("%s should not be measured", id)
		}
	}

	s.write("/proc/stat", "cpu  150 0 50 840 60 0 0 0 0 0\ncpu0 150 0 50 300 50 0 0 0 0 0\ncpu1 0 0 0 540 10 0 0 0 0 0\nctxt 6000")
	s.write("/proc/diskstats", "   8       0 sda 110 0 4000 150 10 0 4000 100 1 5500 700 0 0 0 0 5 10") // sdb is gone
	s.write("/proc/net/dev", "h\nh\n  eth0: 500 20 0 0 0 0 0 0 12000 30 0 0 0 0 0 0")                   // the received bytes wrapped
	s.write("/proc/net/softnet_stat", "00000010 0000000c 0000000a 0")
	s.write("/proc/pressure/cpu", "some avg10=0.00 avg60=0.00 avg300=0.00 total=2000000")
	s.write("/sys/class/powercap/intel-rapl:0/energy_uj", "251000000")
	s.write("/sys/fs/cgroup/system.slice/nginx.service/cpu.stat", "usage_usec 6000000")
	s.write("/sys/fs/cgroup/system.slice/nginx.service/io.stat", "8:0 rbytes=1100 wbytes=200 rios=1 wios=2")
	if err := os.RemoveAll(filepath.Join(s.root, "/sys/class/hwmon/hwmon0")); err != nil {
		t.Fatal(err)
	}
	c.Sample(start.Add(10 * time.Second))
	second := values(c)
	for id, want := range map[string]float64{
		"cpu.used": 50, "cpu.core0.used": 100, "cpu.core1.used": 0, "cpu.iowait": 10, "system.context_switches": 100,
		"disk.sda.read": 2000 * 512 / 10, "disk.sda.reads": 1, "disk.sda.read_time": 10, "disk.sda.write_time": 0, "disk.sda.busy": 50,
		"net.eth0.out": 1000, "net.out": 1000, "net.backlog_drops": 0.9, "pressure.cpu": 10, "power.rapl-0": 25, "service.nginx.cpu": 50, "service.nginx.read": 99.9,
	} {
		if got, ok := second[id]; !ok || math.Abs(got-want) > 1e-9 {
			t.Errorf("%s: %v %v, want %v", id, got, ok, want)
		}
	}
	for _, id := range []string{"net.eth0.in", "net.in", "disk.sdb.read", "temp.nvme.composite"} {
		if v, ok := second[id]; ok {
			t.Errorf("%s: %v, want no value", id, v)
		}
	}
}

func TestDiscoverKeepsCounters(t *testing.T) {
	s := newServer(t)
	c := New(s.root)
	c.Discover(Options{})
	c.Sample(time.Unix(1000, 0))
	c.Discover(Options{Sites: []Site{{1, "new"}}})
	s.write("/proc/net/dev", "h\nh\n  eth0: 11000 20 0 0 0 0 0 0 2000 30 0 0 0 0 0 0")
	c.Sample(time.Unix(1010, 0))
	if got := values(c)["net.in"]; got != 1000 {
		t.Fatalf("rate after a new discovery: %v", got)
	}
}

func TestOnlyNeededSourcesAreRead(t *testing.T) {
	c := New(newServer(t).root)
	c.Discover(Options{Selected: []string{"load.1"}})
	var read []string
	for _, s := range c.sources {
		if s.active {
			read = append(read, s.name)
		}
	}
	if len(read) != 1 || read[0] != "loadavg" {
		t.Fatalf("active sources: %v", read)
	}
}

func TestSitesAreSeparate(t *testing.T) {
	c := New(newServer(t).root)
	c.Discover(Options{Sites: []Site{{7, "shop"}}, Selected: []string{"site.shop.memory", "load.1"}})
	c.Sample(time.Unix(1000, 0))
	for want, got := range map[string][]byte{
		`{"load.1":0.5}`: c.AppendJSON(nil, 0, false), `{"site.shop.memory":8192}`: c.AppendJSON(nil, 7, false),
		`{"load.1":0.5,"site.shop.memory":8192}`: c.AppendJSON(nil, 0, true), `{}`: c.AppendJSON(nil, 8, false),
	} {
		if string(got) != want {
			t.Errorf("got %s, want %s", got, want)
		}
	}
}

func TestCatalog(t *testing.T) {
	for name, c := range map[string]*Collector{"fixture": New(newServer(t).root), "this machine": New("")} {
		c.Discover(Options{Sites: []Site{{7, "shop"}}, Stacks: []string{"game"}})
		all := c.Catalog()
		if len(all) < 40 {
			t.Errorf("%s: only %d metrics", name, len(all))
		}
		seen := map[string]bool{}
		id := regexp.MustCompile(`^[a-z0-9_-]+(\.[a-z0-9_-]+)+$`)
		defaults := 0
		for _, m := range all {
			if seen[m.ID] || !id.MatchString(m.ID) || m.Group == "" || m.Title == "" || m.Help == "" || m.Unit == "" {
				t.Errorf("%s: bad entry %+v", name, m)
			}
			seen[m.ID] = true
			if m.Default {
				defaults++
			}
		}
		if defaults > 20 {
			t.Errorf("%s: %d metrics are on by default", name, defaults)
		}
		t.Logf("%s: %d metrics, %d by default", name, len(all), defaults)
	}
}

func TestMounts(t *testing.T) {
	s := newServer(t)
	s.write("/proc/self/mountinfo", strings.Join([]string{
		`1 0 8:1 / / rw - ext4 /dev/sda1 rw`,
		`2 1 8:1 /var/lib/bulwarkcp /var/lib/bulwarkcp rw - ext4 /dev/sda1 rw`, // a bind mount of the sandbox
		`3 1 8:2 / /home rw - ext4 /dev/sda2 rw`,
		`4 3 0:50 / /home ro - tmpfs tmpfs rw`, // hidden by ProtectHome
		`5 1 8:3 / /mnt/my\040data rw shared:1 - xfs /dev/sdb1 rw`,
		`6 1 0:9 / /proc rw - proc proc rw`,
	}, "\n"))
	var got []string
	for _, m := range mounts(&New(s.root).reader) {
		got = append(got, m.point)
	}
	if fmt.Sprint(got) != "[/ /mnt/my data]" {
		t.Fatalf("mounts: %v", got)
	}
}

func TestNumber(t *testing.T) {
	for in, want := range map[string]float64{"0": 0, "42": 42, "-7": -7, "3.25": 3.25, "18446744073709551615": 18446744073709551615, "0.05": 0.05} {
		if got := number([]byte(in)); math.Abs(got-want) > 1e-9 {
			t.Errorf("%s: %v", in, got)
		}
	}
	for _, in := range []string{"", "-", "max", "1x", "1.2.3"} {
		if got := number([]byte(in)); !math.IsNaN(got) {
			t.Errorf("%q: %v", in, got)
		}
	}
}

func TestListeners(t *testing.T) {
	s := newServer(t)
	s.write("/proc/net/tcp6", "  sl  local\n   0: 00000000000000000000000001000000:0050 00000000000000000000000000000000:0000 0A 00000000:00000000 00:00000000 00000000     0        0 1")
	got := Listeners(s.root)
	if len(got) != 2 || got[0] != (Listener{"tcp", "::1", "root", 80}) || got[1] != (Listener{"tcp", "127.0.0.1", "root", 3306}) {
		t.Fatalf("%+v", got)
	}
}

func TestConnectedPorts(t *testing.T) {
	s := newServer(t)
	s.write("/proc/net/tcp", "  sl  local\n   0: 0100007F:20FB 0100007F:1000 01 00000000:00000000 00:00000000 00000000     0        0 1\n"+
		"   1: 050200C0:08AE 076433C6:C350 01 00000000:00000000 00:00000000 00000000     0        0 1\n"+
		"   2: 00000000:0016 00000000:0000 0A 00000000:00000000 00:00000000 00000000     0        0 1")
	if got := ConnectedPorts(s.root); len(got) != 1 || !got[2222] {
		t.Fatalf("%v", got)
	}
}

func TestLineBreakInAProcessName(t *testing.T) {
	s := newServer(t)
	s.write("/proc/4242/stat", "4242 (a) \n(b\x1b) S 1 1 1 0 -1 0 0 0 0 0 7 5 0 0 20 0 1 0 1 1000 3")
	var got []Process
	(&reader{root: s.root, buf: make([]byte, 4096)}).scan(func(p Process) {
		if p.PID == 4242 {
			got = append(got, p)
		}
	})
	if len(got) != 1 || got[0].Command != "a)  (b?" || got[0].CPU != 12 {
		t.Fatalf("%+v", got)
	}
}

func TestFullNameWithoutArguments(t *testing.T) {
	for line, want := range map[string]string{
		"/usr/bin/bulwarkcp-worker\x00--token\x00x\x00":                                         "bulwarkcp-worker",
		"/usr/bin/python3\x00/usr/share/x/unattended-upgrade-shutdown\x00--wait-for-signal\x00": "unattended-upgrade-shutdown",
		"postgres: secret-user secret-db":                                                       "a-long-name-cut",
		"/x\x00-p\x00a\x00a-long-name-cut-secret\x00":                                           "a-long-name-cut",
		"/x\x00a-long-name-cut=secret\x00":                                                      "a-long-name-cut",
		"":                                                                                      "a-long-name-cut",
	} {
		short := want[:min(len(want), kernelName)]
		if got := fullName(short, []byte(line)); got != want {
			t.Errorf("%q: %s", line, got)
		}
	}
}

func TestTopProcesses(t *testing.T) {
	list, err := TopProcesses(t.Context(), "", 20*time.Millisecond)
	if err != nil || len(list) == 0 {
		t.Fatalf("%v %v", list, err)
	}
	for _, p := range list {
		if p.PID == os.Getpid() && (p.Memory == 0 || p.User == "" || !strings.HasPrefix(p.Command, "metrics")) {
			t.Fatalf("this process: %+v", p)
		}
	}
}

// Reads the real files of the machine the test runs on.
func BenchmarkSample(b *testing.B) {
	for _, all := range []bool{false, true} {
		b.Run(map[bool]string{false: "default", true: "everything"}[all], func(b *testing.B) {
			c := New("")
			c.Discover(Options{})
			if all {
				c.Discover(everything(Options{}, c))
			}
			n, buf := 0, []byte(nil)
			c.Sample(time.Now())
			b.ReportAllocs()
			for b.Loop() {
				c.Sample(time.Now())
				buf = c.AppendJSON(buf[:0], 0, true)
			}
			c.Values(func(Metric, float64) { n++ })
			b.ReportMetric(float64(n), "metrics")
			if !json.Valid(buf) {
				b.Fatalf("not JSON: %s", buf)
			}
		})
	}
}

func BenchmarkDiscover(b *testing.B) {
	c := New("")
	b.ReportAllocs()
	for b.Loop() {
		c.Discover(Options{})
	}
}

// The UI shows several metrics of one chart and unit under the name of the chart.
func TestChartTitles(t *testing.T) {
	c := New(newServer(t).root)
	c.Discover(everything(Options{Sites: []Site{{7, "asleep"}}, Stacks: []string{"game"}}, c))
	charts := map[string][]Metric{}
	for _, m := range c.Catalog() {
		if m.Help == "" {
			t.Errorf("%s isn't explained", m.ID)
		}
		if m.Chart != "" {
			key := m.Group + " " + m.Chart + " " + m.Unit
			charts[key] = append(charts[key], m)
		}
	}
	for key, metrics := range charts {
		for _, m := range metrics {
			if len(metrics) > 1 && m.ChartTitle == "" {
				t.Errorf("%s: the chart of %s has no title", key, m.ID)
			}
		}
	}
	for id, want := range map[string]string{"site.asleep.oom_kills": "asleep: limits reached", "disk.sda.read": "Disk activity (sda): read and written", "net.eth0.in": "Network (eth0): received and sent"} {
		if i := slices.IndexFunc(c.Catalog(), func(m Metric) bool { return m.ID == id }); i < 0 || c.Catalog()[i].ChartTitle != want {
			t.Errorf("%s: want %q", id, want)
		}
	}
}
