package server

import (
	"cmp"
	"encoding/json"
	"errors"
	"math"
	"slices"
	"strconv"
	"strings"

	"bulwarkcp/internal/agent/ops"
)

// smartReport is a part of what smartctl 7.4 prints with --json. Fields that a kind of disk doesn't have stay empty.
type smartReport struct {
	Device struct {
		Protocol string `json:"protocol"`
	} `json:"device"`
	Model        string       `json:"model_name"`
	SCSIModel    string       `json:"scsi_model_name"`
	RotationRate int          `json:"rotation_rate"`
	Support      *smartFlags  `json:"smart_support"`
	Status       *smartPassed `json:"smart_status"`
	PowerOn      struct {
		Hours diskNumber `json:"hours"`
	} `json:"power_on_time"`
	Temperature struct {
		Current diskNumber `json:"current"`
	} `json:"temperature"`
	Endurance *struct { // from 7.5 on
		Percent diskNumber `json:"current_percent"`
	} `json:"endurance_used"`
	Attributes struct {
		Table []smartAttribute `json:"table"`
	} `json:"ata_smart_attributes"`
	ATAData struct {
		SelfTest struct {
			Status smartValue `json:"status"`
		} `json:"self_test"`
		Capabilities struct {
			SelfTests *bool `json:"self_tests_supported"`
		} `json:"capabilities"`
	} `json:"ata_smart_data"`
	ATATests struct {
		Standard struct {
			Table []struct {
				Status smartValue `json:"status"`
			} `json:"table"`
		} `json:"standard"`
	} `json:"ata_smart_self_test_log"`
	NVMe      *nvmeHealth `json:"nvme_smart_health_information_log"`
	NVMeTests *struct {
		Current smartValue  `json:"current_self_test_operation"`
		Table   []*struct { // with null for unused places
			Result smartValue `json:"self_test_result"`
		} `json:"table"`
	} `json:"nvme_self_test_log"`
	Grown diskNumber `json:"scsi_grown_defect_list"`
}

type smartFlags struct {
	Available bool  `json:"available"`
	Enabled   *bool `json:"enabled"`
}

type smartPassed struct {
	Passed *bool `json:"passed"`
}

type smartValue struct {
	Value int `json:"value"`
}

type smartAttribute struct {
	ID         int    `json:"id"`
	Name       string `json:"name"`
	Value      int    `json:"value"` // 100 or more is new, and it goes down
	WhenFailed string `json:"when_failed"`
	Flags      struct {
		Prefailure bool `json:"prefailure"`
	} `json:"flags"`
	Raw struct {
		Text string `json:"string"`
	} `json:"raw"`
}

type nvmeHealth struct {
	Warning     int        `json:"critical_warning"`
	Spare       diskNumber `json:"available_spare"`
	SpareNeeded diskNumber `json:"available_spare_threshold"`
	Used        diskNumber `json:"percentage_used"`
	MediaErrors diskNumber `json:"media_errors"`
}

// diskNumber takes whatever a broken firmware counts; NVMe has numbers of 128 bits.
type diskNumber int64

func (n *diskNumber) UnmarshalJSON(raw []byte) error {
	value, err := strconv.ParseFloat(string(raw), 64)
	if err != nil || math.IsNaN(value) || value < 0 {
		*n = 0
		return nil //nolint:nilerr // one odd number must not hide the rest
	}
	*n = diskNumber(min(value, 1<<53))
	return nil
}

var _ json.Unmarshaler = (*diskNumber)(nil)

const (
	testRunning = "running"
	testPassed  = "passed"
	testFailed  = "failed"

	wornOut = 90 // percent of what the maker promises

	attributeReallocated   = 5
	attributePending       = 197
	attributeUncorrectable = 198
)

// Bits of an NVMe disk's critical warning. What is left out here, such as a weak backup battery, counts as failed.
const (
	nvmeSpare = 1 << iota
	nvmeTemperature
)

// diskWear names attributes whose value is what is left, in percent.
var diskWear = []string{"SSD_Life_Left", "Wear_Leveling_Count", "Media_Wearout_Indicator", "Percent_Lifetime_Remain", "Remaining_Lifetime_Perc"}

const (
	smartNoDevice = 1 << 1 // smartctl's bits for a disk that couldn't be opened or identified
	smartNoResult = 1 << 2 // and for a command that failed
)

// silentDisk has a reason unless it is asleep or wasn't asked.
func silentDisk(d realDisk, reasons ...string) ops.DiskReport {
	return ops.DiskReport{Name: d.name, Model: diskModel(d, smartReport{}), Removable: d.usb, State: "unknown", Reasons: append([]string{}, reasons...), WearPercent: -1}
}

func diskAnswer(d realDisk, r smartReport, code int, err error) ops.DiskReport {
	switch {
	case errors.Is(err, errNotAsked):
		return silentDisk(d)
	case err != nil:
		return silentDisk(d, "no_answer")
	case code == diskAsleep:
		return silentDisk(d)
	case code&(smartNoDevice|smartNoResult) != 0 && r.silent() && !r.without():
		return silentDisk(d, "no_answer")
	}
	return judgeDisk(d, r)
}

// judgeDisk turns the answer into one of four states.
func judgeDisk(d realDisk, r smartReport) ops.DiskReport {
	out := silentDisk(d)
	out.Model = diskModel(d, r)
	if r.silent() {
		out.Reasons = append(out.Reasons, "unsupported")
		return out
	}
	out.Hours, out.Test = int64(r.PowerOn.Hours), r.test()
	if t := int(r.Temperature.Current); t < 200 {
		out.Temperature = t
	}
	reallocated, pending := r.badSectors()
	out.BadSectors, out.WearPercent = reallocated+pending, r.wear()

	out.State = "ok"
	find := func(found bool, state, reason string) {
		if !found || slices.Contains(out.Reasons, reason) {
			return
		}
		if out.Reasons = append(out.Reasons, reason); out.State != "failing" {
			out.State = state
		}
	}
	find(r.failed(), "failing", "failed")
	find(out.Test == testFailed, "failing", "test_failed")
	if n := r.NVMe; n != nil {
		find(n.Warning&nvmeSpare != 0 || n.Spare < n.SpareNeeded, "failing", "spare")
		find(n.MediaErrors > 0, "warning", "media_errors")
		find(n.Warning&nvmeTemperature != 0, "warning", "temperature")
	}
	find(reallocated > 0, "warning", "reallocated")
	find(pending > 0, "warning", "pending")
	find(out.WearPercent >= wornOut, "warning", "wear")
	find(out.Temperature >= d.tooHot(), "warning", "temperature")
	return out
}

// silent is true for a disk behind a USB adapter or RAID controller that keeps the answers to itself, and for one without SMART.
func (r smartReport) silent() bool {
	return r.without() || r.NVMe == nil && (r.Status == nil || r.Status.Passed == nil) && len(r.Attributes.Table) == 0
}

// without is true when the disk itself says that it has no SMART, or that it is off.
func (r smartReport) without() bool {
	s := r.Support
	return s != nil && (!s.Available || s.Enabled != nil && !*s.Enabled)
}

func (r smartReport) failed() bool {
	if r.NVMe != nil { // smartctl says "failed" for a disk that is only hot, too
		return r.NVMe.Warning&^(nvmeSpare|nvmeTemperature) != 0
	}
	if r.Status != nil && r.Status.Passed != nil && !*r.Status.Passed {
		return true
	}
	return slices.ContainsFunc(r.Attributes.Table, func(a smartAttribute) bool { return a.Flags.Prefailure && a.WhenFailed == "now" })
}

// badSectors counts those that were replaced and those that wait for it.
func (r smartReport) badSectors() (reallocated, pending int64) {
	reallocated = int64(r.Grown)
	for _, a := range r.Attributes.Table {
		switch a.ID {
		case attributeReallocated:
			reallocated = max(reallocated, a.count())
		case attributePending, attributeUncorrectable: // mostly the same sectors
			pending = max(pending, a.count())
		}
	}
	return reallocated, pending
}

// count takes the 12 of "12 (0 3)". The plain number has the other two in its upper bits.
func (a smartAttribute) count() int64 {
	digits, _, _ := strings.Cut(a.Raw.Text, " ")
	n, err := strconv.ParseUint(digits, 10, 32)
	if err != nil {
		return 0
	}
	return int64(n)
}

// wear is -1 when the disk doesn't say. It can be more than 100.
func (r smartReport) wear() int {
	switch {
	case r.NVMe != nil:
		return int(min(r.NVMe.Used, 255))
	case r.Endurance != nil:
		return int(min(r.Endurance.Percent, 255))
	case r.RotationRate > 0:
		return -1
	}
	for _, a := range r.Attributes.Table {
		if slices.Contains(diskWear, a.Name) && a.Value >= 0 && a.Value <= 100 {
			return 100 - a.Value
		}
	}
	return -1
}

// canTest needs the capabilities and the log of the tests. smartctl reports no error for an NVMe disk that can't do it.
func (r smartReport) canTest() bool {
	if r.Device.Protocol == "NVMe" {
		return r.NVMeTests != nil
	}
	return r.ATAData.Capabilities.SelfTests == nil || *r.ATAData.Capabilities.SelfTests
}

// test is the last short or long self-test that came to a result.
func (r smartReport) test() string {
	if r.ATAData.SelfTest.Status.Value>>4 == 0xf || r.NVMeTests != nil && r.NVMeTests.Current.Value&0xf != 0 {
		return testRunning
	}
	for _, t := range r.ATATests.Standard.Table { // the newest first
		switch result := t.Status.Value >> 4; { // 1 to 3 were cut off
		case result == 0:
			return testPassed
		case result >= 4 && result <= 8:
			return testFailed
		}
	}
	if r.NVMeTests == nil {
		return ""
	}
	for _, t := range r.NVMeTests.Table {
		switch {
		case t == nil:
		case t.Result.Value == 0:
			return testPassed
		case t.Result.Value == 6 || t.Result.Value == 7:
			return testFailed
		}
	}
	return ""
}

// tooHot is where makers end the range for work: about 60 °C for hard disks, 70 for SSDs and more for NVMe.
func (d realDisk) tooHot() int {
	switch {
	case strings.HasPrefix(d.name, "nvme"):
		return 80
	case d.spins:
		return 60
	}
	return 70
}

func diskModel(d realDisk, r smartReport) string {
	model := strings.TrimSpace(strings.Map(func(c rune) rune {
		if c < ' ' || c > '~' {
			return -1
		}
		return c
	}, cmp.Or(r.Model, r.SCSIModel, d.model)))
	return model[:min(len(model), 60)]
}
