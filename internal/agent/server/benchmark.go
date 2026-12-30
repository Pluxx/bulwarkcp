package server

import (
	"context"
	"errors"
	"strings"

	"golang.org/x/sys/unix"

	"bulwarkcp/internal/agent/exec"
	"bulwarkcp/internal/agent/ops"
	"bulwarkcp/internal/agent/proto"
	"bulwarkcp/internal/agent/siteops"
)

const (
	yabsFile         = "/usr/share/bulwarkcp/yabs.sh"
	benchmarkFolder  = "/var/tmp"
	benchmarkSpaceGB = 5 // the test file has 2 GB, Geekbench about 1
	yabsResult       = `{"version":"`
)

// SystemBenchmark runs the copy of YABS from the package, never one from the internet.
func (a *Agent) SystemBenchmark(ctx context.Context, in ops.SystemBenchmarkIn) (out ops.SystemBenchmarkOut, err error) {
	flags, err := yabsFlags(in)
	if err != nil {
		return out, err
	}
	var disk unix.Statfs_t
	if err := unix.Statfs(benchmarkFolder, &disk); err != nil {
		return out, err
	}
	if disk.Bavail*uint64(disk.Bsize) < benchmarkSpaceGB<<30 { //nolint:gosec // a block size is never negative
		return out, proto.Errorf("conflict", "the benchmark needs %d GB of free disk space", benchmarkSpaceGB)
	}
	unlock, err := a.locks.lock(ctx, "benchmark")
	if err != nil {
		return out, err
	}
	defer unlock()
	resolvers, err := nameServers()
	if err != nil {
		return out, err
	}
	addresses, err := ownAddresses(ctx)
	if err != nil {
		return out, err
	}
	var own []string
	for _, a := range addresses {
		own = append(own, a.String())
	}
	text, err := exec.Host(ctx, exec.Cmd{
		Bin: exec.Bash, Args: append([]string{yabsFile}, flags...), Dir: benchmarkFolder, Env: []string{"HOME=" + benchmarkFolder},
		Log: func(line string) {
			if line = yabsLine(line); line != "" {
				progress(ctx, "%s", line)
			}
		},
	}, siteops.BenchmarkSandbox(resolvers, own)...)
	if err != nil {
		return out, err
	}
	for line := range strings.Lines(text) {
		if strings.HasPrefix(line, yabsResult) {
			out.Result = strings.TrimSpace(line)
			return out, nil
		}
	}
	return out, errors.New("the benchmark ended without a result")
}

// yabsFlags always skips the lookup of the server's address at ip-api.com, which goes there unencrypted.
func yabsFlags(in ops.SystemBenchmarkIn) ([]string, error) {
	if !in.Disk && !in.Network && !in.Processor {
		return nil, proto.Errorf("invalid", "choose at least one test")
	}
	flags := []string{"-j", "-n"}
	for _, test := range []struct {
		wanted bool
		skip   string
	}{{in.Disk, "-f"}, {in.Network, "-i"}, {in.Processor, "-g"}} {
		if !test.wanted {
			flags = append(flags, test.skip)
		}
	}
	return flags, nil
}

// yabsLine is what a terminal would show of a line that overwrites itself. The result isn't for people.
func yabsLine(line string) string {
	line = strings.TrimRight(line, "\r\n ")
	line = line[strings.LastIndexByte(line, '\r')+1:]
	if strings.HasPrefix(line, yabsResult) {
		return ""
	}
	return strings.TrimSpace(strings.Join(outputLines(line), ""))
}
