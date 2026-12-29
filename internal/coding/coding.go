// Package coding knows the coding agents that run in workspaces, see ADR 044. A new one needs an entry in Tools; one that isn't on npm
// also needs a source in internal/agent/server/coding_tools.go.
package coding

import "slices"

// Tool is one program that a console can run.
type Tool struct {
	ID, Name, Vendor, License string
	// Command starts it and Continue takes up the last conversation of its folder. Words may not contain spaces.
	Command, Continue []string
	// Npm is where it comes from; nil: from its vendor's apt repository.
	Npm *NpmPackage
	// DiskMB and MemoryMB are measured, the second one at the start screen. December 2026.
	DiskMB, MemoryMB int
}

// NpmPackage has the program ready to run for each architecture of Go. No npm, Node.js or install script is involved.
type NpmPackage struct {
	Builds map[string]NpmBuild
	// Strip is how many folders of the archive lie above bin.
	Strip int
	// MaxMB is the limit of the download.
	MaxMB int
}

type NpmBuild struct {
	Package string
	// Suffix follows the version where one package holds the builds of all systems.
	Suffix string
	// Baseline is the package for processors without AVX2.
	Baseline string
}

// Shell is always there: it brings projects into a workspace.
const Shell = "shell"

// ToolsDir has a folder for each tool from npm; "current" in it points to the version in use.
const ToolsDir = "/opt/bulwarkcp/coding/"

func program(id, name string) string { return ToolsDir + id + "/current/bin/" + name }

const claude = "/usr/bin/claude"

// The tools' own updaters stay off: files of root can't be changed from a workspace. Telemetry is off where that is possible.
var (
	claudeCommand = []string{"env", "DISABLE_UPDATES=1", "DISABLE_TELEMETRY=1", "DISABLE_ERROR_REPORTING=1", claude}
	// Its rules for sandbox and approval stay as they are: turning them off is up to the person at the console.
	codexOptions    = []string{"-c", "check_for_update_on_startup=false", "-c", "analytics.enabled=false"}
	opencodeCommand = []string{"env", "OPENCODE_DISABLE_AUTOUPDATE=1", program("opencode", "opencode"), "--standalone"}
)

var Tools = []Tool{
	{ID: Shell, Name: "Shell", Command: []string{"/bin/bash"}, MemoryMB: 5},
	{
		ID: "claude-code", Name: "Claude Code", Vendor: "Anthropic", License: "proprietary", DiskMB: 312, MemoryMB: 136,
		Command: claudeCommand, Continue: slices.Concat(claudeCommand, []string{"--continue"}),
	},
	{
		ID: "codex", Name: "Codex", Vendor: "OpenAI", License: "Apache-2.0", DiskMB: 436, MemoryMB: 110,
		Command:  slices.Concat([]string{program("codex", "codex")}, codexOptions),
		Continue: slices.Concat([]string{program("codex", "codex"), "resume", "--last"}, codexOptions),
		Npm: &NpmPackage{Strip: 3, MaxMB: 400, Builds: map[string]NpmBuild{
			"amd64": {Package: "@openai/codex", Suffix: "-linux-x64"}, "arm64": {Package: "@openai/codex", Suffix: "-linux-arm64"},
		}},
	},
	{
		ID: "opencode", Name: "OpenCode", Vendor: "OpenCode", License: "MIT", DiskMB: 275, MemoryMB: 371,
		Command: opencodeCommand, Continue: slices.Concat(opencodeCommand, []string{"--continue"}),
		Npm: &NpmPackage{Strip: 1, MaxMB: 300, Builds: map[string]NpmBuild{
			"amd64": {Package: "@opencode/cli-linux-x64", Baseline: "@opencode/cli-linux-x64-baseline"}, "arm64": {Package: "@opencode/cli-linux-arm64"},
		}},
	},
}

func Find(id string) (Tool, bool) {
	i := slices.IndexFunc(Tools, func(t Tool) bool { return t.ID == id })
	if i < 0 {
		return Tool{}, false
	}
	return Tools[i], true
}

// Limits divide the memory of a server, in MB, so that sites and databases keep at least half of it.
type Limits struct {
	All     int // for all consoles together
	High    int // from here on, a console is slowed down and has to give memory back
	Max     int // from here on, programs in it are ended
	Reserve int // must be free before another one starts
	Awake   int // consoles that may run at the same time
}

// MinMemory is what a server needs, in MB. Those sold with 2 GB report a little less.
const MinMemory = 1800

func LimitsFor(totalMB int) Limits {
	most := min(totalMB/4, 4096)
	return Limits{All: totalMB / 2, High: most * 3 / 4, Max: most, Reserve: most * 3 / 4, Awake: max(1, totalMB/2/max(most, 1))}
}
