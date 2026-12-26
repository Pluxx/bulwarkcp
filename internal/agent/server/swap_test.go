package server

import (
	"slices"
	"testing"

	"bulwarkcp/internal/agent/ops"
	"bulwarkcp/internal/agent/proto"
)

const mib = 1 << 20

func TestParseSwaps(t *testing.T) {
	got := parseSwaps("Filename\t\t\t\tType\t\tSize\t\tUsed\t\tPriority\n/dev/zram0                              partition\t1024\t\t512\t\t100\n/bulwarkcp.swap file 2048 0 -2\n/a\\040b file x 0 -2\n")
	if want := []swapArea{{"/dev/zram0", mib, mib / 2}, {swapFile, 2 * mib, 0}}; !slices.Equal(got, want) {
		t.Errorf("%+v", got)
	}
}

func TestSwapAllows(t *testing.T) {
	memory := memoryRoom{total: 2000 * mib, available: 600 * mib}
	disk := diskRoom{total: 40 << 30, free: 10 << 30} // 4 GB stay free
	for name, c := range map[string]struct {
		state swapState
		size  int64
		ok    bool
	}{
		"new":                              {swapState{disk: disk}, 6 << 30, true},
		"too large for the disk":           {swapState{disk: disk}, 6<<30 + 1, false},
		"small disk keeps 2 GB":            {swapState{disk: diskRoom{10 << 30, 3 << 30}}, 1<<30 + 1, false},
		"grows into its own room":          {swapState{disk: disk, size: 1 << 30, reserved: 1 << 30, active: true}, 7 << 30, true},
		"smaller on a full disk":           {swapState{disk: diskRoom{total: 40 << 30}, size: 2 << 30, reserved: 2 << 30, active: true}, 1 << 30, true},
		"a leftover without its room":      {swapState{disk: diskRoom{total: 40 << 30, free: 5 << 30}, size: 8 << 30, reserved: mib}, 8 << 30, false},
		"container":                        {swapState{disk: disk, problem: "container"}, 1 << 30, false},
		"btrfs":                            {swapState{disk: disk, problem: "filesystem"}, 1 << 30, false},
		"removing works with a problem":    {swapState{disk: disk, problem: "filesystem", size: mib, reserved: mib, active: true}, 0, true},
		"memory takes what is in it":       {swapState{disk: disk, size: 1 << 30, reserved: 1 << 30, active: true, used: 500 * mib}, 0, true},
		"memory is too full":               {swapState{disk: disk, size: 1 << 30, reserved: 1 << 30, active: true, used: 501 * mib}, 0, false},
		"too full to resize":               {swapState{disk: disk, size: 1 << 30, reserved: 1 << 30, active: true, used: 501 * mib}, 2 << 30, false},
		"nothing to do is always possible": {swapState{disk: disk, size: 1 << 30, reserved: 1 << 30, active: true, used: 900 * mib}, 1 << 30, true},
		"other swap takes the rest":        {swapState{disk: disk, size: 1 << 30, reserved: 1 << 30, active: true, used: 700 * mib, others: []swapArea{{"/dev/sda3", 300 * mib, 50 * mib}}}, 0, true},
	} {
		if err := c.state.allows(c.size, memory); (err == nil) != c.ok {
			t.Errorf("%s: %v", name, err)
		}
	}
}

func TestSwapProblem(t *testing.T) {
	const btrfs, zfs, overlay = 0x9123683E, 0x2FC12FC1, 0x794C7630
	for _, c := range []struct {
		container  bool
		fileSystem int64
		want       string
	}{{false, extMagic, ""}, {false, xfsMagic, ""}, {false, btrfs, "filesystem"}, {false, zfs, "filesystem"}, {false, overlay, "filesystem"}, {true, extMagic, "container"}} {
		if got := swapProblem(c.container, c.fileSystem); got != c.want {
			t.Errorf("%+v: %q", c, got)
		}
	}
}

func TestOwnPackagesAreNeverHeld(t *testing.T) {
	for _, name := range []string{"bulwarkcp", "bulwarkcp:amd64", "bulwarkcp-pack-llm"} {
		_, err := (&Agent{}).PackageHold(t.Context(), ops.PackageHoldIn{Name: name, Hold: true})
		if code := codeOf(err); code != "denied" {
			t.Errorf("%s: %v", name, err)
		}
	}
	if ownPackage("nginx") {
		t.Error("nginx belongs to the panel")
	}
}

func codeOf(err error) string {
	if e, ok := err.(*proto.Error); ok { //nolint:errorlint // returned as it is
		return e.Code
	}
	return ""
}

func TestOnlyHeld(t *testing.T) {
	plain := parseSimulation("Inst git [1] (2 Ubuntu:24.04/noble-updates [amd64])\n")
	all := parseSimulation("Inst curl [8.5.0] (8.5.1 Ubuntu:24.04/noble-security [amd64])\nInst libcurl4t64 [8.5.0] (8.5.1 Ubuntu:24.04/noble-security [amd64])\n" +
		"Inst libnew (1 Ubuntu:24.04/noble-updates [amd64])\nInst git [1] (2 Ubuntu:24.04/noble-updates [amd64])\n")
	got := onlyHeld(all, plain) // libcurl4t64 isn't held itself
	if len(got) != 2 || got[0].Name != "curl" || !got[0].Held || !got[0].Security || got[1].Name != "libcurl4t64" || !got[1].Held {
		t.Errorf("%+v", got)
	}
}
