package metrics

import (
	"bytes"
	"path"
	"strings"
)

// Columns of /proc/net/dev: eight for each direction.
const (
	netInBytes = iota
	netInPackets
	netInErrors
	netInDrops
	_
	_
	_
	netMulticast
	netOutBytes
	netOutPackets
	netOutErrors
	netOutDrops
	_
	netCollisions
	_
	_
	netSlots
)

var linkMetrics = []def{
	{Metric: Metric{ID: "in", Title: "received", Help: "Data received.", Unit: bytesPerSec}, calc: rate, slot: netInBytes},
	{Metric: Metric{ID: "out", Title: "sent", Help: "Data sent.", Unit: bytesPerSec}, calc: rate, slot: netOutBytes},
	{Metric: Metric{ID: "packets_in", Title: "packets received", Help: "Packets received per second.", Unit: perSecond, Chart: "packets"}, calc: rate, slot: netInPackets},
	{Metric: Metric{ID: "packets_out", Title: "packets sent", Help: "Packets sent per second.", Unit: perSecond, Chart: "packets"}, calc: rate, slot: netOutPackets},
	{Metric: Metric{ID: "multicast", Title: "multicast packets", Help: "Packets sent to many receivers at once.", Unit: perSecond, Chart: "packets"}, calc: rate, slot: netMulticast},
	{Metric: Metric{ID: "errors_in", Title: "receive errors", Help: "Damaged packets. More than a few point to a bad cable or port.", Unit: perSecond, Chart: "errors", Warn: 1}, calc: rate, slot: netInErrors},
	{Metric: Metric{ID: "errors_out", Title: "send errors", Help: "Packets that could not be sent.", Unit: perSecond, Chart: "errors", Warn: 1}, calc: rate, slot: netOutErrors},
	{Metric: Metric{ID: "drops_in", Title: "received and dropped", Help: "Packets thrown away, because the server was too slow or nobody wanted them.", Unit: perSecond, Chart: "errors"}, calc: rate, slot: netInDrops},
	{Metric: Metric{ID: "drops_out", Title: "dropped before sending", Help: "Packets thrown away because the queue was full.", Unit: perSecond, Chart: "errors"}, calc: rate, slot: netOutDrops},
	{Metric: Metric{ID: "collisions", Title: "collisions", Help: "Two senders at the same time. It should be 0 on modern networks.", Unit: perSecond, Chart: "errors"}, calc: rate, slot: netCollisions},
}

var allLinksMetrics = []def{
	{Metric: Metric{ID: "net.in", Title: "Network: received", Help: "Data received from the network.", Unit: bytesPerSec, Chart: "net", Default: true}, calc: rate, slot: netInBytes},
	{Metric: Metric{ID: "net.out", Title: "Network: sent", Help: "Data sent to the network.", Unit: bytesPerSec, Chart: "net", Default: true}, calc: rate, slot: netOutBytes},
	{Metric: Metric{ID: "net.packets_in", Title: "Network: packets received", Help: "Packets received per second.", Unit: perSecond, Chart: "net.packets"}, calc: rate, slot: netInPackets},
	{Metric: Metric{ID: "net.packets_out", Title: "Network: packets sent", Help: "Packets sent per second.", Unit: perSecond, Chart: "net.packets"}, calc: rate, slot: netOutPackets},
}

// linkKind is 2 for a network card, 1 for a link built on one, and 0 for the rest: loopback, containers and bridges.
func linkKind(r *reader, dir string) int {
	name := path.Base(dir)
	if r.exists(dir+"/device") || strings.HasPrefix(name, "eth") || strings.HasPrefix(name, "en") {
		return 2
	}
	kind := 0
	r.lines(dir+"/uevent", func(line []byte) {
		switch string(line) {
		case "DEVTYPE=bond", "DEVTYPE=vlan", "DEVTYPE=wireguard":
			kind = 1
		}
	})
	return kind
}

func linkSource(r *reader) *source {
	at, card := map[string]int{}, map[string]bool{}
	size := netSlots
	defs := grouped("network", allLinksMetrics)
	for _, dir := range r.glob("/sys/class/net/*") {
		kind, name := linkKind(r, dir), path.Base(dir)
		if kind == 0 {
			continue
		}
		at[name], card[name] = size, kind == 2
		link := instance(linkMetrics, "network", "net."+slug(name), "Network ("+name+")", size)
		if mbit := r.number(dir + "/speed"); mbit > 0 { // -1 or an error without a cable
			link[0].Max, link[1].Max = mbit*1e6/8, mbit*1e6/8
		}
		defs = append(defs, link...)
		size += netSlots
	}
	if len(at) == 0 {
		return nil
	}
	return &source{name: "netdev", size: size, defs: defs, read: func(r *reader, now []float64) {
		sum := now[:netSlots]
		clear(sum)
		r.lines("/proc/net/dev", func(line []byte) {
			name, rest, ok := bytes.Cut(line, []byte(":"))
			first, known := at[string(bytes.TrimSpace(name))]
			if !ok || !known {
				return
			}
			link := now[first : first+netSlots]
			numbers(rest, link)
			if card[string(bytes.TrimSpace(name))] {
				for i, v := range link {
					sum[i] += v
				}
			}
		})
	}}
}

func networkSources(r *reader) (out []*source) {
	if s := linkSource(r); s != nil {
		out = append(out, s)
	}
	for _, s := range []*source{
		counters("/proc/net/snmp",
			counter{"Tcp:CurrEstab", Metric{ID: "tcp.established", Title: "Open connections", Help: "Connections in use right now.", Unit: count, Chart: "tcp.states"}},
			counter{"Tcp:PassiveOpens", Metric{ID: "tcp.accepted", Title: "Connections accepted", Help: "New connections to this server.", Unit: perSecond, Chart: "tcp.opened"}},
			counter{"Tcp:ActiveOpens", Metric{ID: "tcp.opened", Title: "Connections made", Help: "New connections from this server to others or itself.", Unit: perSecond, Chart: "tcp.opened"}},
			counter{"Tcp:AttemptFails", Metric{ID: "tcp.failed", Title: "Failed connections", Help: "Connections that could not be set up.", Unit: perSecond, Chart: "tcp.trouble"}},
			counter{"Tcp:EstabResets", Metric{ID: "tcp.resets", Title: "Broken connections", Help: "Connections that ended abruptly.", Unit: perSecond, Chart: "tcp.trouble"}},
			counter{"Tcp:RetransSegs", Metric{ID: "tcp.retransmits", Title: "Repeated packets", Help: "Packets sent again because no answer came. Many mean a bad network.", Unit: perSecond, Chart: "tcp.trouble", Virtual: true}},
			counter{"Tcp:InErrs", Metric{ID: "tcp.errors", Title: "Damaged TCP packets", Help: "Packets received with errors.", Unit: perSecond, Chart: "tcp.trouble"}},
			counter{"Tcp:InSegs", Metric{ID: "tcp.in", Title: "TCP packets received", Help: "TCP packets received per second.", Unit: perSecond, Chart: "tcp.packets"}},
			counter{"Tcp:OutSegs", Metric{ID: "tcp.out", Title: "TCP packets sent", Help: "TCP packets sent per second.", Unit: perSecond, Chart: "tcp.packets"}},
			counter{"Udp:InDatagrams", Metric{ID: "udp.in", Title: "UDP packets received", Help: "UDP carries DNS, HTTP/3 and many games.", Unit: perSecond, Chart: "udp"}},
			counter{"Udp:OutDatagrams", Metric{ID: "udp.out", Title: "UDP packets sent", Help: "UDP carries DNS, HTTP/3 and many games.", Unit: perSecond, Chart: "udp"}},
			counter{"Udp:NoPorts", Metric{ID: "udp.no_port", Title: "UDP to closed ports", Help: "UDP packets nobody listens for, often from port scans.", Unit: perSecond, Chart: "udp.trouble"}},
			counter{"Udp:RcvbufErrors", Metric{ID: "udp.overflows", Title: "UDP packets lost", Help: "UDP packets lost because a program read them too slowly.", Unit: perSecond, Chart: "udp.trouble"}},
			counter{"Icmp:InMsgs", Metric{ID: "icmp.in", Title: "ICMP received", Help: "Pings and error messages received.", Unit: perSecond, Chart: "icmp"}},
			counter{"Icmp:OutMsgs", Metric{ID: "icmp.out", Title: "ICMP sent", Help: "Pings and error messages sent.", Unit: perSecond, Chart: "icmp"}},
			counter{"Ip:ForwDatagrams", Metric{ID: "ip.forwarded", Title: "Packets passed on", Help: "Packets forwarded, for example to containers.", Unit: perSecond}},
		),
		counters("/proc/net/netstat",
			counter{"TcpExt:ListenOverflows", Metric{ID: "tcp.overflows", Title: "Connections turned away", Help: "New connections lost because a program accepted them too slowly.", Unit: perSecond, Chart: "tcp.trouble", Warn: 1}},
			counter{"TcpExt:TCPTimeouts", Metric{ID: "tcp.timeouts", Title: "Timeouts", Help: "How often TCP waited in vain for an answer.", Unit: perSecond, Chart: "tcp.trouble"}},
			counter{"TcpExt:SyncookiesSent", Metric{ID: "tcp.syncookies", Title: "Flood protection", Help: "Answers without reserving memory. More than 0 means a flood of new connections.", Unit: perSecond, Warn: 1}},
		),
	} {
		if r.exists(s.name) {
			out = append(out, s)
		}
	}
	if r.exists("/proc/net/sockstat") {
		out = append(out, &source{name: "sockstat", size: 6, read: readSockstat, defs: grouped("network", []def{
			{Metric: Metric{ID: "sockets.used", Title: "Sockets", Help: "All network and local sockets.", Unit: count, Chart: "sockets"}, slot: 0},
			{Metric: Metric{ID: "tcp.sockets", Title: "TCP sockets", Help: "TCP sockets in use, IPv4.", Unit: count, Chart: "sockets"}, slot: 1},
			{Metric: Metric{ID: "tcp.orphans", Title: "Orphaned connections", Help: "Connections no program owns any more.", Unit: count, Chart: "tcp.states"}, slot: 2},
			{Metric: Metric{ID: "tcp.time_wait", Title: "Recently closed", Help: "Closed connections kept for a minute in case late packets arrive.", Unit: count, Chart: "tcp.states"}, slot: 3},
			{Metric: Metric{ID: "tcp.memory", Title: "Memory for TCP", Help: "Memory of all TCP buffers.", Unit: bytesUnit}, slot: 4, scale: 4096},
			{Metric: Metric{ID: "udp.sockets", Title: "UDP sockets", Help: "UDP sockets in use, IPv4.", Unit: count, Chart: "sockets"}, slot: 5},
		})})
	}
	if r.exists("/proc/net/tcp") {
		out = append(out, tcpStates())
	}
	if r.exists("/proc/net/softnet_stat") {
		out = append(out, &source{name: "softnet", size: 2, read: readSoftnet, defs: grouped("network", []def{
			{Metric: Metric{ID: "net.backlog_drops", Title: "Packets lost to a busy processor", Help: "Packets dropped because no core had time for them.", Unit: perSecond, Chart: "net.backlog", Warn: 1}, calc: rate, slot: 0},
			{Metric: Metric{ID: "net.backlog_squeezed", Title: "Network work put off", Help: "How often a core had to stop handling packets because its time was up.", Unit: perSecond, Chart: "net.backlog"}, calc: rate, slot: 1},
		})})
	}
	const tracked = "/proc/sys/net/netfilter/nf_conntrack_count"
	if r.readable(tracked) {
		out = append(out, &source{name: tracked, size: 2, defs: grouped("network", []def{
			{Metric: Metric{ID: "conntrack.used", Title: "Firewall table", Help: "Share of the connections the firewall can remember. When it is full, new connections fail.", Unit: percent, Chart: "conntrack", Max: 100, Warn: 80, Default: true, Virtual: true}, calc: part, slot: 0, per: 1, scale: 100},
			{Metric: Metric{ID: "conntrack.count", Title: "Connections in the firewall table", Help: "Connections the firewall remembers.", Unit: count}, slot: 0},
		}), read: func(r *reader, now []float64) {
			now[0], now[1] = r.number(tracked), r.number("/proc/sys/net/netfilter/nf_conntrack_max")
		}})
	}
	return out
}

type counter struct {
	key    string
	metric Metric
}

// counters shows entries of a file with a line of names above each line of numbers.
func counters(file string, list ...counter) *source {
	s := &source{name: file, size: len(list)}
	at := map[string]int{}
	for i, c := range list {
		d := def{Metric: c.metric, slot: i}
		d.Group = "network"
		if d.Unit == perSecond {
			d.calc = rate
		}
		at[c.key] = i
		s.defs = append(s.defs, d)
	}
	columns := make([]int, 256)
	s.read = func(r *reader, now []float64) { headed(file, now, r, at, columns) }
	return s
}

// readSockstat parses "sockets: used 290" and "TCP: inuse 5 orphan 0 tw 2 alloc 8 mem 1".
func readSockstat(r *reader, now []float64) {
	r.lines("/proc/net/sockstat", func(line []byte) {
		kind, rest := field(line)
		for {
			var key, value []byte
			key, rest = field(rest)
			value, rest = field(rest)
			if len(value) == 0 {
				return
			}
			switch {
			case string(kind) == "sockets:" && string(key) == "used":
				now[0] = number(value)
			case string(kind) == "UDP:" && string(key) == "inuse":
				now[5] = number(value)
			case string(kind) != "TCP:":
			case string(key) == "inuse":
				now[1] = number(value)
			case string(key) == "orphan":
				now[2] = number(value)
			case string(key) == "tw":
				now[3] = number(value)
			case string(key) == "mem":
				now[4] = number(value)
			}
		}
	})
}

const connectionCost = " Looks at each connection, so it costs a little more on servers with many."

// tcpStates counts connections one by one, for the states no counter exists for.
func tcpStates() *source {
	state := func(slot int, id, title, help string) def {
		return def{Metric: Metric{ID: "tcp." + id, Group: "network", Title: title, Help: help + connectionCost, Unit: count, Chart: "tcp.states"}, slot: slot}
	}
	return &source{name: "tcp", size: 12, defs: []def{
		state(0x3, "syn_received", "Half-open", "Visitors who began to connect but didn't finish. Many mean an attack."),
		state(0x2, "syn_sent", "Connecting", "Connections this server is trying to open."),
		state(0x4, "fin_wait1", "Closing, step 1", "Closed here, not yet confirmed by the other side."),
		state(0x5, "fin_wait2", "Closing, step 2", "Closed here, waiting for the other side to close."),
		state(0x8, "close_wait", "Not closed by the program", "The visitor left, but the program here didn't close. A growing number is a bug in the program."),
		state(0x9, "last_ack", "Closing, last step", "Waiting for the last confirmation."),
		state(0xa, "listening", "Listening", "Ports open for connections."),
	}, read: func(r *reader, now []float64) {
		clear(now)
		for _, file := range []string{"/proc/net/tcp", "/proc/net/tcp6"} {
			r.lines(file, func(line []byte) {
				for range 3 {
					_, line = field(line)
				}
				if st, _ := field(line); len(st) == 2 {
					if n := int(hex(st)); n < len(now) {
						now[n]++
					}
				}
			})
		}
	}}
}

func hex(b []byte) (n uint64) {
	for _, c := range b {
		switch {
		case c >= '0' && c <= '9':
			n = n<<4 | uint64(c-'0')
		case c >= 'a' && c <= 'f', c >= 'A' && c <= 'F':
			n = n<<4 | uint64(c&0xf+9)
		}
	}
	return n
}

// readSoftnet adds up the hexadecimal columns of all cores: processed, dropped, squeezed.
func readSoftnet(r *reader, now []float64) {
	clear(now)
	r.lines("/proc/net/softnet_stat", func(line []byte) {
		_, line = field(line)
		dropped, rest := field(line)
		squeezed, _ := field(rest)
		now[0] += float64(hex(dropped))
		now[1] += float64(hex(squeezed))
	})
}
