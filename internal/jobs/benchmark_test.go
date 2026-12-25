package jobs

import (
	"reflect"
	"testing"
)

func TestReadBenchmark(t *testing.T) {
	got, err := readBenchmark(`{"version":"v2026-12-24","mem":{"disk":null},"partition":"/dev/sda2","fio":[
		{"bs":"4k","speed_r":100500,"iops_r":25125,"speed_w":100600.5,"iops_w":25150.2,"speed_rw":201100.5,"iops_rw":50275.2,"speed_units":"KBps"}],
		"iperf":[{"mode":"IPv4","provider":"Clouvider","loc":"London, UK (10G)","send":"9.41 Gbits/sec","recv":"busy ","latency":"10.5 ms"},
		{"mode":"IPv6","provider":"Eranium","loc":"Amsterdam, NL (100G)","send":"812 Mbits/sec","recv":"1.5 Kbits/sec","latency":"--"}],
		"geekbench":[{"version":6,"single":2105,"multi":7803,"url":"https://browser.geekbench.com/v6/cpu/1"}],"runtime":{"start":1,"end":2,"elapsed":1}}`)
	want := Benchmark{
		Disk: []BenchmarkDisk{{Block: "4k", Read: 102_912_000, Write: 103_014_912, ReadOps: 25125, WriteOps: 25150}},
		Network: []BenchmarkNetwork{
			{Provider: "Clouvider", Place: "London, UK (10G)", Protocol: "IPv4", Send: 9_410_000_000, Latency: 10.5},
			{Provider: "Eranium", Place: "Amsterdam, NL (100G)", Protocol: "IPv6", Send: 812_000_000, Receive: 1500},
		},
		Processor: &BenchmarkScore{Single: 2105, Multi: 7803, URL: "https://browser.geekbench.com/v6/cpu/1"},
	}
	if err != nil || !reflect.DeepEqual(got, want) {
		t.Errorf("got %+v, %v", got, err)
	}
	for _, raw := range []string{
		"", `{"version":"v1","fio":[`, `{"version":"v1","geekbench":[]}`,
		`{"version":"v1","geekbench":[{"version":6,"single":1,"multi":1,"url":"javascript:alert(1)"}]}`,
	} {
		if _, err := readBenchmark(raw); err == nil {
			t.Errorf("%q was accepted", raw)
		}
	}
}
