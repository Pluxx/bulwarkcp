package metrics

// chartTitles names the charts that show several metrics. A chart with one metric is named after it.
var chartTitles = map[string]string{
	"cpu.states": "What the processor does", "cpu.cores": "Load of each core", "cpu.frequencies": "Clock speed of each core", "load": "Load",
	"pressure": "Time spent waiting",
	"memory":   "Memory and swap", "memory.parts": "What memory is used for", "memory.kernel": "Smaller parts of memory", "memory.paging": "Traffic between memory and disks",
	"memory.faults": "Memory requested by programs", "memory.reclaim": "Freeing memory", "swap": "Swap", "swap.traffic": "Swap traffic",
	"disk": "Disk traffic", "disk.ops": "Disk operations",
	"net": "Network traffic", "net.packets": "Network packets", "net.backlog": "Packets the processor was too busy for",
	"tcp.states": "Connections by state", "tcp.opened": "New connections", "tcp.trouble": "Connection problems", "tcp.packets": "TCP packets",
	"udp": "UDP packets", "udp.trouble": "Lost UDP packets", "icmp": "Pings and error messages", "sockets": "Open sockets",
	"system.switches": "Interruptions of the processor", "system.queue": "Threads that work or wait", "system.processes": "Processes",
	"temp": "Temperatures", "fan": "Fans", "volt": "Voltages", "power": "Power drawn",
}

var unitCharts = map[string]string{
	"memory": "memory", "cpu": "processor", "limits": "limits reached", "io": "disk traffic", "ops": "disk operations", "wait": "time spent waiting",
}

// deviceCharts names the charts of one device, service, site or stack by group and Metric.Chart. The name goes in front.
var deviceCharts = map[string]map[string]string{
	"disk": {
		"": "read and written", "ops": "operations", "time": "time per operation", "queue": "operations under way", "bytes": "space",
	},
	"network":  {"": "received and sent", "packets": "packets", "errors": "errors and lost packets"},
	"services": unitCharts, "sites": unitCharts, "stacks": unitCharts,
}
