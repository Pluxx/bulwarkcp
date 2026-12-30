package metrics

import (
	"slices"
	"testing"
	"time"
)

func TestCountTraffic(t *testing.T) {
	s := newServer(t)
	at := func(day int) time.Time { return time.Date(2026, time.December, day, 12, 0, 0, 0, time.UTC) }
	look := func(boot, dev string) {
		s.write("/proc/sys/kernel/random/boot_id", boot)
		s.write("/proc/net/dev", "Inter-| Receive\n face |bytes\n    lo: 9 9 9 9 9 9 9 9 9 9 9 9 9 9 9 9\n"+dev)
	}
	eth := func(in, out string) string { return "  eth0:" + in + " 1 0 0 0 0 0 0 " + out + " 1 0 0 0 0 0 0\n" }
	c, m := New(s.root), TrafficMonths{}
	last := func(received, sent int64) {
		t.Helper()
		if got := m.Months[len(m.Months)-1]; got.Received != received || got.Sent != sent {
			t.Errorf("%+v, want %d and %d", got, received, sent)
		}
	}

	look("a", eth("1000", "2000"))
	c.CountTraffic(&m, 1, at(10))
	last(0, 0) // what came before isn't known to belong to this month
	if m.Months[0].Start != time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC).Unix() || m.Months[0].Since != at(10).Unix() {
		t.Errorf("%+v", m.Months[0])
	}
	look("a", eth("1500", "2100"))
	c.CountTraffic(&m, 1, at(11))
	last(500, 100)
	look("b", eth("40", "4000")+"  veth1:7 1 0 0 0 0 0 0 7 1 0 0 0 0 0 0\n") // a restart: also a counter that is higher now began at 0
	c.CountTraffic(&m, 1, at(12))
	last(540, 4100)
	look("b", eth("30", "4000")) // the driver was loaded again
	c.CountTraffic(&m, 1, at(12))
	last(570, 8100)

	c.CountTraffic(&m, 1, at(31).Add(13*time.Hour))
	if len(m.Months) != 2 || m.Months[1].Since != m.Months[1].Start {
		t.Errorf("%+v", m.Months)
	}
	last(0, 0)
	var moved TrafficMonths
	c.CountTraffic(&moved, 1, at(10))
	c.CountTraffic(&moved, 1, at(30))
	c.CountTraffic(&moved, 15, at(30).Add(time.Minute)) // another first day: what came since the 15th is in the month before
	if got := moved.Months[len(moved.Months)-1]; len(moved.Months) != 2 || got.Since != at(30).Add(time.Minute).Unix() {
		t.Errorf("%+v", moved.Months)
	}
	for month := range 20 {
		c.CountTraffic(&m, 1, at(1).AddDate(0, month+2, 0))
	}
	if len(m.Months) != keepMonths {
		t.Errorf("%d months", len(m.Months))
	}
}

func TestMonthStart(t *testing.T) {
	at := func(text string) time.Time { v, _ := time.Parse(time.DateTime, text); return v }
	for _, c := range []struct {
		now  string
		day  int
		want string
	}{
		{"2026-12-26 10:00:00", 1, "2026-12-01 00:00:00"}, {"2026-12-26 10:00:00", 28, "2026-11-28 00:00:00"},
		{"2026-12-28 00:00:00", 28, "2026-12-28 00:00:00"}, {"2027-01-05 10:00:00", 15, "2026-12-15 00:00:00"}, {"2026-03-01 10:00:00", 28, "2026-02-28 00:00:00"},
	} {
		if got := monthStart(at(c.now), c.day); !got.Equal(at(c.want)) {
			t.Errorf("%s with day %d: %s", c.now, c.day, got)
		}
	}
	// Another time zone moves the start by hours. That is no new month.
	s := newServer(t)
	m := TrafficMonths{Cards: map[string][2]int64{}, Months: []TrafficMonth{{Start: at("2026-12-01 00:00:00").Unix(), Sent: 5}}}
	New(s.root).CountTraffic(&m, 1, at("2026-12-26 10:00:00").In(time.FixedZone("west", -8*3600)))
	if len(m.Months) != 1 {
		t.Errorf("%+v", m.Months)
	}
}

func TestDefaultsOfAVirtualServer(t *testing.T) {
	defaults := func(s server) (all, marked []string) {
		c := New(s.root)
		c.Discover(Options{})
		for _, m := range c.Catalog() {
			if m.Default != m.Enabled {
				t.Errorf("%s: default %v, enabled %v", m.ID, m.Default, m.Enabled)
			}
			if m.Default {
				all = append(all, m.ID)
			}
			if m.Virtual {
				marked = append(marked, m.ID)
			}
		}
		return all, marked
	}
	everywhere := []string{"memory.oom_kills", "conntrack.used", "pressure.io.full", "pressure.memory.full"}
	virtual := append([]string{"cpu.steal", "swap.in", "disk.sda.write_time", "tcp.retransmits"}, everywhere...)
	files := func(more map[string]string) server {
		s := newServer(t)
		for _, kind := range []string{"io", "memory"} {
			s.write("/proc/pressure/"+kind, "some avg10=0.00 avg60=0.00 avg300=0.00 total=1\nfull avg10=0.00 avg60=0.00 avg300=0.00 total=0")
		}
		s.write("/proc/sys/net/netfilter/nf_conntrack_count", "1")
		for path, content := range more {
			s.write(path, content)
		}
		return s
	}
	all, marked := defaults(files(map[string]string{"/sys/class/dmi/id/sys_vendor": "Dell Inc."}))
	for _, id := range virtual {
		if slices.Contains(all, id) != slices.Contains(everywhere, id) {
			t.Errorf("a server of its own: %s", id)
		}
	}
	if len(marked) > 0 {
		t.Errorf("a server of its own has %v", marked)
	}
	for name, more := range map[string]map[string]string{
		"x86": {"/proc/cpuinfo": "flags : fpu hypervisor aes"}, "ARM": {"/sys/class/dmi/id/sys_vendor": "Hetzner", "/sys/class/dmi/id/product_name": "vServer"},
		"container": {"/run/systemd/container": "lxc"}, "EC2": {"/sys/class/dmi/id/sys_vendor": "Amazon EC2", "/sys/class/dmi/id/product_name": "t4g.small"},
	} {
		all, marked := defaults(files(more))
		for _, id := range virtual {
			if !slices.Contains(all, id) || !slices.Contains(marked, id) {
				t.Errorf("%s: %s is off or not marked", name, id)
			}
		}
	}
	if _, marked := defaults(files(map[string]string{"/sys/class/dmi/id/sys_vendor": "Amazon EC2", "/sys/class/dmi/id/product_name": "m7g.metal"})); len(marked) > 0 {
		t.Error("EC2 without a hypervisor counts as virtual")
	}
}
