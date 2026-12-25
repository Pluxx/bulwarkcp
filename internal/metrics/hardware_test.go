package metrics

import (
	"reflect"
	"testing"
)

func TestReadHardware(t *testing.T) {
	s := newServer(t)
	for path, content := range map[string]string{
		"/etc/os-release": "NAME=x\nPRETTY_NAME=\"Debian 13\"", "/proc/cpuinfo": "processor : 0\nmodel name : EPYC 7443P\nflags : fpu aes",
		"/sys/class/dmi/id/sys_vendor": "Dell Inc.", "/sys/class/dmi/id/product_name": "To Be Filled By O.E.M.",
		"/sys/devices/system/cpu/cpu0/topology/physical_package_id": "0", "/sys/devices/system/cpu/cpu0/topology/core_id": "0",
		"/sys/devices/system/cpu/cpu1/topology/physical_package_id": "0", "/sys/devices/system/cpu/cpu1/topology/core_id": "0",
		"/sys/devices/system/cpu/cpu2/topology/physical_package_id": "0", "/sys/devices/system/cpu/cpu2/topology/core_id": "1",
		"/sys/devices/system/cpu/cpu3/online": "0", "/sys/devices/system/cpu/cpu0/cpufreq/cpuinfo_max_freq": "4000000",
		"/sys/block/sda/queue/rotational": "1", "/sys/block/sda/device/model": "ST4000 ",
		"/sys/block/sdb/device/vendor": "QEMU", "/sys/block/sdb/device/model": "HARDDISK",
		"/sys/block/nvme0n1/size": "200", "/sys/block/nvme0n1/device/hwmon1/temp1_input": "41850",
		"/sys/block/md0/md/level": "raid1", "/sys/class/net/eth0/device/x": "", "/sys/class/net/eth0/operstate": "up",
	} {
		s.write(path, content)
	}
	h := ReadHardware(s.root)
	if want := (CPU{Model: "EPYC 7443P", Sockets: 1, Cores: 2, Threads: 3, MaxMHz: 4000, Temperature: 50}); h.CPU != want {
		t.Errorf("processor %+v", h.CPU)
	}
	if h.OS != "Debian 13" || h.Machine != "Dell Inc." || h.Virtual || h.BootedAt != 1 || h.MemoryTotal != 1000<<10 || h.MemoryUsed != 600<<10 || h.SwapUsed != 50<<10 {
		t.Errorf("server %+v", h)
	}
	if want := []Disk{
		{Name: "md0", Model: "RAID1", Type: "raid", Bytes: 51200}, {Name: "nvme0n1", Type: "nvme", Bytes: 102400, Temperature: 41.85},
		{Name: "sda", Model: "ST4000", Type: "hdd", Bytes: 51200}, {Name: "sdb", Model: "HARDDISK", Type: "virtual", Bytes: 51200},
	}; !reflect.DeepEqual(h.Disks, want) {
		t.Errorf("disks %+v", h.Disks)
	}
	if want := []Network{{Name: "eth0", Up: true, Mbps: 1000}}; !reflect.DeepEqual(h.Networks, want) {
		t.Errorf("network cards %+v", h.Networks)
	}
}
