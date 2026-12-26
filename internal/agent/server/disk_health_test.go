package server

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"testing"

	"bulwarkcp/internal/agent/ops"
)

const (
	nvmeAnswer = `{"json_format_version":[1,0],"smartctl":{"version":[7,4],"exit_status":0},"device":{"name":"/dev/nvme0n1","type":"nvme","protocol":"NVMe"},
		"model_name":"SAMSUNG MZVL21T0HCLR-00B00","smart_support":{"available":true,"enabled":true},"smart_status":{"passed":true,"nvme":{"value":0}},
		"nvme_smart_health_information_log":{"critical_warning":0,"temperature":38,"available_spare":100,"available_spare_threshold":10,"percentage_used":12,"media_errors":0,"data_units_read":340282366920938463463374607431768211455},
		"temperature":{"current":38},"power_on_time":{"hours":9120},
		"nvme_self_test_log":{"current_self_test_operation":{"value":0,"string":"No self-test in progress"},"table":[null,{"self_test_code":{"value":1,"string":"Short"},"self_test_result":{"value":2,"string":"Aborted: Controller Reset"}},{"self_test_code":{"value":1},"self_test_result":{"value":0,"string":"Completed without error"},"power_on_hours":9100}]}}`
	nvmeFailing = `{"smartctl":{"exit_status":8},"smart_support":{"available":true,"enabled":true},"smart_status":{"passed":false,"nvme":{"value":5}},
		"nvme_smart_health_information_log":{"critical_warning":5,"available_spare":3,"available_spare_threshold":10,"percentage_used":118,"media_errors":7},"temperature":{"current":55},"power_on_time":{"hours":40000}}`
	nvmeHot = `{"smartctl":{"exit_status":8},"smart_status":{"passed":false,"nvme":{"value":2}},
		"nvme_smart_health_information_log":{"critical_warning":2,"available_spare":100,"available_spare_threshold":10,"percentage_used":1,"media_errors":0},"temperature":{"current":84},"power_on_time":{"hours":5}}`
	sataSSD = `{"smartctl":{"exit_status":0},"device":{"type":"sat","protocol":"ATA"},"model_name":"Samsung SSD 870 EVO 1TB","rotation_rate":0,
		"smart_support":{"available":true,"enabled":true},"smart_status":{"passed":true},"ata_smart_data":{"self_test":{"status":{"value":0,"string":"completed without error","passed":true}}},
		"ata_smart_attributes":{"table":[
			{"id":5,"name":"Reallocated_Sector_Ct","value":100,"worst":100,"thresh":10,"when_failed":"","flags":{"prefailure":true},"raw":{"value":0,"string":"0"}},
			{"id":177,"name":"Wear_Leveling_Count","value":94,"worst":94,"thresh":0,"when_failed":"","flags":{"prefailure":true},"raw":{"value":95,"string":"95"}}]},
		"power_on_time":{"hours":18211},"temperature":{"current":29},"ata_smart_self_test_log":{"standard":{"revision":1,"count":0}}}`
	hddWarning = `{"smartctl":{"exit_status":64},"model_name":"ST8000NM000A-2KE101","rotation_rate":7200,"smart_support":{"available":true,"enabled":true},"smart_status":{"passed":true},
		"ata_smart_data":{"self_test":{"status":{"value":0,"passed":true}}},"ata_smart_attributes":{"table":[
			{"id":5,"name":"Reallocated_Sector_Ct","value":100,"when_failed":"","flags":{"prefailure":true},"raw":{"value":12884901900,"string":"12 (0 3)"}},
			{"id":197,"name":"Current_Pending_Sector","value":100,"when_failed":"","raw":{"value":4,"string":"4"}},
			{"id":198,"name":"Offline_Uncorrectable","value":100,"when_failed":"","raw":{"value":4,"string":"4"}},
			{"id":202,"name":"Percent_Lifetime_Remain","value":1,"when_failed":"","raw":{"value":0,"string":"0"}}]},
		"power_on_time":{"hours":31400},"temperature":{"current":34},
		"ata_smart_self_test_log":{"standard":{"count":2,"table":[{"status":{"value":25,"string":"Aborted by host"}},{"status":{"value":0,"passed":true}}]}}}`
	hddFailing = `{"smartctl":{"exit_status":216},"model_name":"WDC WD40EFRX","rotation_rate":5400,"smart_support":{"available":true,"enabled":true},"smart_status":{"passed":false},
		"ata_smart_data":{"self_test":{"status":{"value":121,"passed":false}}},"ata_smart_attributes":{"table":[
			{"id":5,"name":"Reallocated_Sector_Ct","value":1,"thresh":140,"when_failed":"now","flags":{"prefailure":true},"raw":{"value":1990,"string":"1990"}}]},
		"power_on_time":{"hours":61000},"temperature":{"current":61},"ata_smart_self_test_log":{"standard":{"count":1,"table":[{"status":{"value":121,"string":"Completed: read failure","passed":false}}]}}}`
	hddTesting = `{"smartctl":{"exit_status":0},"rotation_rate":5400,"smart_support":{"available":true,"enabled":true},"smart_status":{"passed":true},
		"ata_smart_data":{"self_test":{"status":{"value":249,"string":"in progress, 90% remaining","remaining_percent":90}}},"ata_smart_attributes":{"table":[]}}`
	sasDisk = `{"smartctl":{"exit_status":0},"device":{"type":"scsi","protocol":"SCSI"},"scsi_model_name":"SEAGATE ST4000NM0025","rotation_rate":7200,"smart_support":{"available":true,"enabled":true},
		"smart_status":{"passed":true},"temperature":{"current":31},"power_on_time":{"hours":22000},"scsi_grown_defect_list":3}`
	usbBridge   = `{"smartctl":{"version":[7,4],"messages":[{"string":"/dev/sdb: Unknown USB bridge [0x0bda:0x9210 (0x2001)]","severity":"error"}],"exit_status":1}}`
	raidVolume  = `{"smartctl":{"exit_status":4},"model_name":"DELL PERC H730","smart_support":{"available":false}}`
	smartIsOff  = `{"smartctl":{"exit_status":4},"model_name":"X","smart_support":{"available":true,"enabled":false},"smart_status":{"passed":true}}`
	oddFirmware = `{"smart_status":{"passed":true},"temperature":{"current":-5},"power_on_time":{"hours":"many"},"ata_smart_attributes":{"table":[{"id":5,"name":"x","value":253,"raw":{"string":"-1"}},{"id":197,"raw":{"string":"99999999999999"}}]}}`
)

func TestJudgeDisk(t *testing.T) {
	nvme, ssd, hdd := realDisk{name: "nvme0n1"}, realDisk{name: "sda"}, realDisk{name: "sdb", model: "From the kernel", spins: true}
	for name, c := range map[string]struct {
		disk   realDisk
		answer string
		want   ops.DiskReport
		code   int
		err    error
	}{
		"NVMe":            {nvme, nvmeAnswer, ops.DiskReport{Model: "SAMSUNG MZVL21T0HCLR-00B00", State: "ok", Hours: 9120, Temperature: 38, WearPercent: 12, Test: "passed"}, 0, nil},
		"NVMe failing":    {nvme, nvmeFailing, ops.DiskReport{State: "failing", Reasons: []string{"failed", "spare", "media_errors", "wear"}, Hours: 40000, Temperature: 55, WearPercent: 118}, 0, nil},
		"NVMe only hot":   {nvme, nvmeHot, ops.DiskReport{State: "warning", Reasons: []string{"temperature"}, Hours: 5, Temperature: 84, WearPercent: 1}, 0, nil},
		"SATA SSD":        {ssd, sataSSD, ops.DiskReport{Model: "Samsung SSD 870 EVO 1TB", State: "ok", Hours: 18211, Temperature: 29, WearPercent: 6}, 0, nil},
		"HDD warning":     {hdd, hddWarning, ops.DiskReport{Model: "ST8000NM000A-2KE101", State: "warning", Reasons: []string{"reallocated", "pending"}, Hours: 31400, Temperature: 34, WearPercent: -1, BadSectors: 16, Test: "passed"}, 0, nil},
		"HDD failing":     {hdd, hddFailing, ops.DiskReport{Model: "WDC WD40EFRX", State: "failing", Reasons: []string{"failed", "test_failed", "reallocated", "temperature"}, Hours: 61000, Temperature: 61, WearPercent: -1, BadSectors: 1990, Test: "failed"}, 0, nil},
		"test runs":       {hdd, hddTesting, ops.DiskReport{Model: "From the kernel", State: "ok", WearPercent: -1, Test: "running"}, 0, nil},
		"SAS":             {hdd, sasDisk, ops.DiskReport{Model: "SEAGATE ST4000NM0025", State: "warning", Reasons: []string{"reallocated"}, Hours: 22000, Temperature: 31, WearPercent: -1, BadSectors: 3}, 0, nil},
		"USB bridge":      {hdd, usbBridge, ops.DiskReport{Model: "From the kernel", State: "unknown", Reasons: []string{"unsupported"}, WearPercent: -1}, 0, nil},
		"RAID controller": {ssd, raidVolume, ops.DiskReport{Model: "DELL PERC H730", State: "unknown", Reasons: []string{"unsupported"}, WearPercent: -1}, 0, nil},
		"SMART off":       {ssd, smartIsOff, ops.DiskReport{Model: "X", State: "unknown", Reasons: []string{"unsupported"}, WearPercent: -1}, 0, nil},
		"no answer":       {ssd, `{}`, ops.DiskReport{State: "unknown", Reasons: []string{"unsupported"}, WearPercent: -1}, 0, nil},
		"odd firmware":    {ssd, oddFirmware, ops.DiskReport{State: "ok", WearPercent: -1}, 0, nil},
		"timeout":         {ssd, `{}`, ops.DiskReport{State: "unknown", Reasons: []string{"no_answer"}, WearPercent: -1}, 0, context.DeadlineExceeded},
		"no identity":     {hdd, `{"smartctl":{"exit_status":2}}`, ops.DiskReport{Model: "From the kernel", State: "unknown", Reasons: []string{"no_answer"}, WearPercent: -1}, 2, nil},
		"says it can't":   {ssd, raidVolume, ops.DiskReport{Model: "DELL PERC H730", State: "unknown", Reasons: []string{"unsupported"}, WearPercent: -1}, 4, nil},
		"failing, with 4": {hdd, sasDisk, ops.DiskReport{Model: "SEAGATE ST4000NM0025", State: "warning", Reasons: []string{"reallocated"}, Hours: 22000, Temperature: 31, WearPercent: -1, BadSectors: 3}, 4, nil},
		"not asked":       {ssd, `{}`, ops.DiskReport{State: "unknown", WearPercent: -1}, 1, errNotAsked},
	} {
		var r smartReport
		if err := json.Unmarshal([]byte(c.answer), &r); err != nil {
			t.Errorf("%s: %v", name, err)
			continue
		}
		got := diskAnswer(c.disk, r, c.code, c.err)
		if !slices.Equal(got.Reasons, c.want.Reasons) {
			t.Errorf("%s: reasons %q, want %q", name, got.Reasons, c.want.Reasons)
		}
		c.want.Name, c.want.Reasons, got.Reasons = c.disk.name, nil, nil
		if a, b := asJSON(t, got), asJSON(t, c.want); a != b {
			t.Errorf("%s:\n got %s\nwant %s", name, a, b)
		}
	}
	if got := diskAnswer(hdd, smartReport{}, diskAsleep, nil); got.State != "unknown" || len(got.Reasons) != 0 || got.Reasons == nil {
		t.Errorf("asleep: %+v", got)
	}
}

func TestDiskCanTest(t *testing.T) {
	for answer, want := range map[string]bool{
		nvmeAnswer: true, sataSSD: true, `{"device":{"protocol":"NVMe"},"smartctl":{"exit_status":0}}`: false,
		`{"device":{"protocol":"ATA"},"ata_smart_data":{"capabilities":{"self_tests_supported":false}}}`: false,
	} {
		var r smartReport
		if err := json.Unmarshal([]byte(answer), &r); err != nil || r.canTest() != want {
			t.Errorf("%.80s: %v, %v", answer, !want, err)
		}
	}
}

func asJSON(t *testing.T, v any) string {
	t.Helper()
	raw, err := json.Marshal(v)
	if err != nil {
		t.Fatal(err)
	}
	return string(raw)
}

func TestRealDisks(t *testing.T) {
	root := t.TempDir()
	for name, files := range map[string]map[string]string{
		"sda":     {"size": "100", "device/model": "ST8000NM000A \n", "device/vendor": "ATA", "queue/rotational": "1"},
		"nvme0n1": {"size": "100", "device/model": "SAMSUNG", "queue/rotational": "0"},
		"sdb":     {"size": "100", "device/model": "QEMU HARDDISK", "device/vendor": "QEMU"},
		"sdc":     {"size": "0", "device/model": "Card reader"},
		"nvme1n1": {"size": "100", "device/model": "Amazon Elastic Block Store"},
		"nvme2c2": {"size": "100", "device/model": "hidden", "hidden": "1"},
		"vda":     {"size": "100", "device/vendor": "0x1af4"},
		"md0":     {"size": "100"}, "loop0": {"size": "100"}, "dm-0": {"size": "100"},
	} {
		for file, text := range files {
			path := filepath.Join(root, "sys/block", name, file)
			if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(path, []byte(text), 0o600); err != nil {
				t.Fatal(err)
			}
		}
	}
	usb := filepath.Join(root, "sys/devices/pci0000:00/usb2/2-1/block/sdd")
	if err := errors.Join(os.MkdirAll(filepath.Join(usb, "device"), 0o755), os.WriteFile(filepath.Join(usb, "device/model"), []byte("Stick"), 0o600),
		os.Symlink("../devices/pci0000:00/usb2/2-1/block/sdd", filepath.Join(root, "sys/block/sdd"))); err != nil {
		t.Fatal(err)
	}
	got, err := realDisks(root)
	want := []realDisk{{"nvme0n1", "SAMSUNG", false, false}, {"sda", "ST8000NM000A", true, false}, {"sdd", "Stick", false, true}}
	if err != nil || !slices.Equal(got, want) {
		t.Errorf("%+v, %v", got, err)
	}
	if got, err := realDisks(t.TempDir()); err != nil || len(got) != 0 {
		t.Errorf("without /sys/block: %v, %v", got, err)
	}
}
