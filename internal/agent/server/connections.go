package server

import (
	"context"
	"fmt"
	"os"
	"strconv"
	"strings"

	"bulwarkcp/internal/agent/exec"
	"bulwarkcp/internal/agent/fsx"
)

// The firewall remembers each connection. When its table is full, the kernel drops new visitors, and on a small server a simple flood
// is enough for that: it gets 8192 places with 1 GB of memory.
const (
	connectionsFile   = "/etc/sysctl.d/61-bulwarkcp-connections.conf"
	connectionsModule = "/etc/modules-load.d/bulwarkcp.conf" // sysctl.d is read before the firewall would load the module
	connectionsMax    = "/proc/sys/net/netfilter/nf_conntrack_max"
	connectionsRows   = "/proc/sys/net/netfilter/nf_conntrack_buckets"
)

// connectionsFor takes 64 places for each MB. One takes about 320 bytes while it is used, so a full table has 2 % of the memory.
func connectionsFor(memoryMB int) int { return min(max(memoryMB*64, 32768), 1<<20) }

// setupConnections only ever raises the limit.
func setupConnections(ctx context.Context) error {
	if !exists("/etc/sysctl.d") || !exists("/etc/modules-load.d") {
		return nil
	}
	_, _ = exec.Run(ctx, exec.Cmd{Bin: exec.Modprobe, Args: []string{"nf_conntrack"}}) // without it, the file below doesn't exist
	now := kernelNumber(connectionsMax)
	memory, err := readMemory()
	if err != nil {
		return err
	}
	want := connectionsFor(int(memory.total >> 20))
	if now == 0 || now >= want {
		return nil
	}
	rows := max(want/4, kernelNumber(connectionsRows))
	content := fmt.Sprintf("# Managed by BulwarkCP: room for more connections at the same time. A full table takes 2 %% of the memory.\n"+
		"net.netfilter.nf_conntrack_max = %d\nnet.netfilter.nf_conntrack_buckets = %d\n", want, rows)
	if err := fsx.WriteFile(connectionsModule, []byte("# Managed by BulwarkCP, for "+connectionsFile+"\nnf_conntrack\n"), 0o644, 0); err != nil {
		return err
	}
	if err := fsx.WriteFile(connectionsFile, []byte(content), 0o644, 0); err != nil {
		return err
	}
	for path, value := range map[string]int{connectionsMax: want, connectionsRows: rows} {
		if err := os.WriteFile(path, []byte(strconv.Itoa(value)), 0); err != nil { //nolint:forbidigo // a switch of the kernel
			fmt.Printf("%s stays as it is: %v\n", path, err) // a container
		}
	}
	return nil
}

// kernelNumber is 0 when the kernel doesn't have it.
func kernelNumber(path string) int {
	raw, _ := os.ReadFile(path)
	n, _ := strconv.Atoi(strings.TrimSpace(string(raw)))
	return n
}
