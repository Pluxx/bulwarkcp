package server

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"

	"bulwarkcp/internal/agent/exec"
	"bulwarkcp/internal/agent/ops"
	"bulwarkcp/internal/agent/proto"
	"bulwarkcp/internal/agent/validate"
	"bulwarkcp/internal/kernel"
)

const (
	diskPatience  = 25 * time.Second // a dying disk may take minutes for an answer
	diskCheckTime = 10 * time.Minute // for all of them, well below the time of the operation
	maxDiskTalk   = 1 << 20
	maxDisks      = 64
	diskAsleep    = 3 // the exit code chosen for a disk in standby, which none of smartctl's own bits give
)

type realDisk struct {
	name, model string
	spins, usb  bool
}

// realDisks leaves out what a hypervisor shows as a disk, and arrays: their parts are listed on their own.
func realDisks(root string) ([]realDisk, error) {
	entries, err := os.ReadDir(filepath.Join(root, "sys/block"))
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("list the disks: %w", err)
	}
	var disks []realDisk
	for _, e := range entries {
		dir := filepath.Join(root, "sys/block", e.Name())
		text := func(file string) string {
			data, _ := os.ReadFile(filepath.Join(dir, file)) // not every disk has every file
			return strings.TrimSpace(string(data))
		}
		d := realDisk{name: e.Name(), model: text("device/model"), spins: text("queue/rotational") == "1", usb: onUSB(dir)}
		virtual := strings.HasPrefix(d.name, "vd") || strings.HasPrefix(d.name, "xvd") || kernel.MadeByHypervisor(text("device/vendor")+" "+d.model)
		if virtual || validate.DiskName(d.name) != nil || !exists(filepath.Join(dir, "device")) || text("size") == "0" || text("hidden") == "1" {
			continue
		}
		if disks = append(disks, d); len(disks) == maxDisks {
			break
		}
	}
	return disks, nil
}

// onUSB looks at the way to the device: ../devices/pci0000:00/0000:00:14.0/usb2/2-1/2-1:1.0/host6/…
func onUSB(dir string) bool {
	target, _ := os.Readlink(dir)
	return strings.Contains(target, "/usb")
}

// errNotAsked means that smartctl itself didn't run, which says nothing about the disk.
var errNotAsked = errors.New("smartctl did not run")

// smartctl reads what the firmware of a disk says, so it runs with nothing but that disk.
func smartctl(ctx context.Context, disk string, args ...string) (report smartReport, code int, err error) {
	ctx, cancel := context.WithTimeout(ctx, diskPatience)
	defer cancel()
	device := "/dev/" + disk
	answer := &limitedBuffer{max: maxDiskTalk}
	args = append([]string{"--json=c", "--quietmode=noserial", "--nocheck=standby," + strconv.Itoa(diskAsleep)}, args...)
	_, err = exec.Host(ctx, exec.Cmd{Bin: exec.Smartctl, Args: append(args, device), Stdout: answer},
		"DevicePolicy=closed", "DeviceAllow="+device+" rw", "CapabilityBoundingSet=CAP_SYS_RAWIO CAP_SYS_ADMIN", "NoNewPrivileges=yes",
		"PrivateNetwork=yes", "RestrictAddressFamilies=AF_UNIX", "ProtectSystem=strict", "ProtectHome=yes", "PrivateTmp=yes", "ProtectKernelModules=yes",
		"ProtectKernelLogs=yes", "ProtectControlGroups=yes", "RestrictNamespaces=yes", "LockPersonality=yes",
		"SystemCallArchitectures=native", "MemoryMax=64M", "TasksMax=8", "LimitCORE=0")
	var exit *exec.Error
	if err != nil && !errors.As(err, &exit) {
		return report, 0, err
	}
	if exit != nil {
		if code = exit.Code; code < 0 {
			return report, code, err
		}
	}
	if code == diskAsleep {
		return report, code, nil
	}
	if len(answer.Bytes()) == 0 {
		return report, code, errors.Join(errNotAsked, err)
	}
	// The code is a set of bits, most of which describe the disk and not the call. What counts is whether there is an answer.
	if json.Unmarshal(answer.Bytes(), &report) != nil {
		return report, code, fmt.Errorf("smartctl gave no answer that can be read (exit %d)", code)
	}
	return report, code, nil
}

func (a *Agent) DiskHealth(ctx context.Context, _ ops.DiskHealthIn) (out ops.DiskHealthOut, err error) {
	disks, err := a.disksToAsk()
	if err != nil {
		return out, err
	}
	unlock, err := a.locks.lock(ctx, "disks")
	if err != nil {
		return out, err
	}
	defer unlock()
	out.Disks = []ops.DiskReport{}
	end := time.Now().Add(diskCheckTime)
	var failure error
	for _, d := range disks {
		if time.Now().After(end) { // so many don't answer that this has to stop
			out.Disks = append(out.Disks, silentDisk(d))
			continue
		}
		report, code, err := smartctl(ctx, d.name, "--info", "--health", "--attributes", "--capabilities", "--log=selftest")
		if ctx.Err() != nil {
			return out, fmt.Errorf("read the disk %s: %w", d.name, ctx.Err())
		}
		if errors.Is(err, errNotAsked) {
			failure = err
		}
		if err != nil { // the others are still worth asking
			progress(ctx, "%s: %v", d.name, err)
		}
		out.Disks = append(out.Disks, diskAnswer(d, report, code, err))
	}
	if failure != nil && !slices.ContainsFunc(out.Disks, func(d ops.DiskReport) bool { return d.State != "unknown" }) {
		return out, failure
	}
	return out, nil
}

func (a *Agent) disksToAsk() ([]realDisk, error) {
	if !exists(exec.Smartctl.String()) {
		return nil, proto.Errorf("not_found", "smartmontools is not installed. Switch disk health off and on again")
	}
	if exists(containerFile) { // it sees the disks of the host, but may not ask them
		return nil, nil
	}
	return realDisks("/")
}

func (a *Agent) DiskTest(ctx context.Context, in ops.DiskTestIn) (out ops.DiskTestOut, err error) {
	disks, err := a.disksToAsk()
	if err != nil {
		return out, err
	}
	if !slices.ContainsFunc(disks, func(d realDisk) bool { return d.name == in.Name }) {
		return out, proto.Errorf("not_found", "there is no disk %s that can be tested", in.Name)
	}
	unlock, err := a.locks.lock(ctx, "disks")
	if err != nil {
		return out, err
	}
	defer unlock()
	before, code, err := smartctl(ctx, in.Name, "--log=selftest", "--capabilities")
	if err == nil && code != diskAsleep {
		if before.test() == testRunning { // another one would cancel it
			return out, nil
		}
		if !before.canTest() {
			return out, proto.Errorf("conflict", "the disk %s can't test itself", in.Name)
		}
		_, code, err = smartctl(ctx, in.Name, "--test=short")
	}
	switch {
	case err != nil:
		return out, fmt.Errorf("test the disk %s: %w", in.Name, err)
	case code == diskAsleep:
		return out, proto.Errorf("conflict", "the disk %s is asleep. The test would wake it up, so try again while it is in use", in.Name)
	case code&0b111 != 0: // it could not be opened, or it refused the command
		return out, proto.Errorf("conflict", "the disk %s can't test itself", in.Name)
	}
	return out, nil
}
