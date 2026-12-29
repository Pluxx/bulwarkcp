package metrics

import (
	"os"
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
		"/sys/block/md0/md/level": "raid1", "/sys/block/nvme0n1/nvme0n1p2/holders/md0/x": "", "/sys/class/net/eth0/device/x": "", "/sys/class/net/eth0/operstate": "up",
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
		{Name: "md0", Model: "RAID1", Type: "raid", Bytes: 51200}, {Name: "nvme0n1", Type: "nvme", Raids: []string{"md0"}, Bytes: 102400, Temperature: 41.85},
		{Name: "sda", Model: "ST4000", Type: "hdd", Bytes: 51200}, {Name: "sdb", Model: "HARDDISK", Type: "virtual", Bytes: 51200},
	}; !reflect.DeepEqual(h.Disks, want) {
		t.Errorf("disks %+v", h.Disks)
	}
	if want := []Network{{Name: "eth0", Up: true, Mbps: 1000}}; !reflect.DeepEqual(h.Networks, want) {
		t.Errorf("network cards %+v", h.Networks)
	}
}

func TestDiskOfAFileSystem(t *testing.T) {
	s := newServer(t)
	for path, content := range map[string]string{
		"/sys/block/sda/sda2/partition": "2", "/sys/block/sdb/sdb1/partition": "1", "/sys/block/dm-0/slaves/dm-1/x": "", "/sys/block/dm-1/slaves/sda2/x": "",
		"/sys/block/dm-2/slaves/sda2/x": "", "/sys/block/dm-2/slaves/sdb1/x": "", "/sys/dev/block/x": "",
	} {
		s.write(path, content)
	}
	for number, name := range map[string]string{"8:2": "sda2", "9:0": "md0", "253:0": "dm-0", "253:2": "dm-2"} {
		if err := os.Symlink("../../block/"+name, s.root+"/sys/dev/block/"+number); err != nil {
			t.Fatal(err)
		}
	}
	r := &reader{root: s.root, buf: make([]byte, 4096)}
	for _, c := range []struct{ about, device, number, want string }{
		{"partition", "/dev/root", "8:2", "sda"}, {"RAID", "/dev/md0", "9:0", "md0"}, {"LVM on LUKS", "/dev/mapper/vg-root", "253:0", "sda"},
		{"LVM over two disks", "/dev/mapper/vg-data", "253:2", ""}, {"btrfs", "/dev/sdb1", "0:42", "sdb"},
	} {
		if got := r.diskOf(mount{device: c.device, kernelName: c.number}); got != c.want {
			t.Errorf("%s: %q, want %q", c.about, got, c.want)
		}
	}
}

// The file cache of ZFS is given back on demand, except for its smallest size. Sockets without a number count as one.
func TestReadHardwareOnZFSAndOddProcessors(t *testing.T) {
	s := newServer(t)
	s.write(arcstats, "13 1 0x01 123 33456 1 2\nname type data\nc_min 4 102400\nsize 4 409600\ndata_size 4 999999")
	for _, cpu := range []string{"cpu0", "cpu1"} {
		s.write("/sys/devices/system/cpu/"+cpu+"/topology/physical_package_id", "")
		s.write("/sys/devices/system/cpu/"+cpu+"/topology/core_id", "0")
	}
	h := ReadHardware(s.root)
	if h.MemoryUsed != 300<<10 {
		t.Errorf("used memory %d", h.MemoryUsed)
	}
	if h.CPU.Sockets != 1 || h.CPU.Cores != 1 || h.CPU.Threads != 2 {
		t.Errorf("processor %+v", h.CPU)
	}
}

func TestProvider(t *testing.T) {
	for want, dmi := range map[string][4]string{
		"netcup VPS Lite 2 G12s": {"netcup", "KVM Server", "VPS Lite 2 G12s"}, "Hetzner": {"Hetzner", "vServer", "20171111"}, "DigitalOcean": {"DigitalOcean", "Droplet", ""},
		"Scaleway DEV1-S": {"Scaleway", "DEV1-S", ""}, "Amazon EC2 t3.micro": {"Amazon EC2", "t3.micro", ""}, "Google Cloud": {"Google", "Google Compute Engine", ""},
		"Microsoft Azure": {"Microsoft Corporation", "Virtual Machine", "7.0", azureTag}, "": {"QEMU", "Standard PC (i440FX + PIIX, 1996)", "pc-i440fx-9.0"},
	} {
		s := newServer(t)
		for i, file := range []string{"sys_vendor", "product_name", "product_version", "chassis_asset_tag"} {
			s.write("/sys/class/dmi/id/"+file, dmi[i])
		}
		if got := ReadHardware(s.root).Provider; got != want {
			t.Errorf("%q, want %q", got, want)
		}
	}
}
