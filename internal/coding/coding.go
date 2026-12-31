// Package coding knows the coding agents that run in workspaces, see ADR 044. A new one needs an entry in Tools; one that isn't on npm
// also needs a source in internal/agent/server/coding_tools.go.
package coding

import (
	"errors"
	"fmt"
	"path"
	"slices"
	"strings"
)

// Tool is one program that a console can run.
type Tool struct {
	ID, Name, Vendor, License string
	// Command starts it and Continue takes up the last conversation of its folder. Words may not contain spaces.
	Command, Continue []string
	// Task comes before the first task of a new conversation; most tools take it as it is.
	Task string
	// AnyModel: it comes from nobody who makes models, and the person chooses the provider.
	AnyModel bool
	// Npm, Direct, Github or Python is where it comes from; all nil: from its vendor's apt repository.
	Npm    *NpmPackage
	Direct *DirectPackage
	Github *GithubPackage
	Python *PythonPackage
	// EndOfTurn: the panel can tell that the tool waits for the next message and not for a choice, where Enter would accept the first one.
	EndOfTurn bool
	// Helper: other agents may ask it, because it was tried with hostile projects, see ADR 053.
	Helper bool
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

// DirectPackage comes from the vendor's own server, with nothing but its checksum and HTTPS to prove it. The archive holds the program alone.
type DirectPackage struct {
	// Manifests name the newest version, its address and its SHA-512, for each architecture of Go.
	Manifests map[string]string
	// Files is how that address has to begin.
	Files string
	MaxMB int
}

// Unpacked tells whether the panel keeps the program below ToolsDir.
func (t Tool) Unpacked() bool {
	return t.Npm != nil || t.Direct != nil || t.Github != nil || t.Python != nil
}

// GithubPackage is a file of the project's releases on GitHub, whose checksum GitHub names. One folder lies above the files.
type GithubPackage struct {
	Repo string
	// Files are the names for each architecture of Go.
	Files map[string]string
	MaxMB int
}

// PythonPackage comes from PyPI with everything it needs, also its own Python of the given version.
type PythonPackage struct{ Package, Version string }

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

// antigravityManifests is what https://antigravity.google/cli/install.sh asks.
const antigravityManifests = "https://antigravity-cli-auto-updater-974169037036.us-central1.run.app/manifests/"

// The tools' own updaters stay off: files of root can't be changed from a workspace. Telemetry is off where that is possible.
var (
	claudeCommand = []string{"env", "DISABLE_UPDATES=1", "DISABLE_TELEMETRY=1", "DISABLE_ERROR_REPORTING=1", claude, "--settings", "/usr/lib/bulwarkcp/coding/claude.json"}
	// Its rules for sandbox and approval stay as they are: turning them off is up to the person at the console.
	codexOptions    = []string{"-c", "check_for_update_on_startup=false", "-c", "analytics.enabled=false", "-c", "tui.notifications=true", "-c", "tui.notification_method=bel", "-c", "tui.notification_condition=always"}
	opencodeCommand = []string{"env", "OPENCODE_DISABLE_AUTOUPDATE=1", program("opencode", "opencode"), "--standalone"}
	// Each console has a server of its own, or the sleep of one would end the others.
	// Pi has no bell of its own. It asks for no permission before it runs a command: the user of the workspace is the limit.
	piCommand          = []string{"env", "PI_SKIP_VERSION_CHECK=1", ToolsDir + "pi/current/pi", "--extension", "/usr/lib/bulwarkcp/coding/pi.js"}
	vibeCommand        = []string{"env", "VIBE_ENABLE_AUTO_UPDATE=false", "VIBE_ENABLE_UPDATE_CHECKS=false", "VIBE_ENABLE_TELEMETRY=false", "VIBE_ENABLE_NOTIFICATIONS=true", ToolsDir + "mistral-vibe/current/tools/mistral-vibe/bin/vibe"}
	antigravityCommand = []string{"env", "AGY_CLI_DISABLE_AUTO_UPDATE=1", program("antigravity", "antigravity"), "--no-server", "--settings", "/usr/lib/bulwarkcp/coding/antigravity.json"}
)

var Tools = []Tool{
	{ID: Shell, Name: "Shell", Command: []string{"/bin/bash"}, MemoryMB: 5},
	{
		ID: "claude-code", Name: "Claude Code", Vendor: "Anthropic", License: "proprietary", EndOfTurn: true, Helper: true, DiskMB: 312, MemoryMB: 136,
		Command: claudeCommand, Continue: slices.Concat(claudeCommand, []string{"--continue"}),
	},
	{
		ID: "codex", Name: "Codex", Vendor: "OpenAI", License: "Apache-2.0", Helper: true, DiskMB: 436, MemoryMB: 110,
		Command:  slices.Concat([]string{program("codex", "codex")}, codexOptions),
		Continue: slices.Concat([]string{program("codex", "codex"), "resume", "--last"}, codexOptions),
		Npm: &NpmPackage{Strip: 3, MaxMB: 400, Builds: map[string]NpmBuild{
			"amd64": {Package: "@openai/codex", Suffix: "-linux-x64"}, "arm64": {Package: "@openai/codex", Suffix: "-linux-arm64"},
		}},
	},
	{
		ID: "opencode", Name: "OpenCode", Vendor: "OpenCode", License: "MIT", AnyModel: true, Helper: true, DiskMB: 275, MemoryMB: 371,
		Task: "--prompt", Command: opencodeCommand, Continue: slices.Concat(opencodeCommand, []string{"--continue"}),
		Npm: &NpmPackage{Strip: 1, MaxMB: 300, Builds: map[string]NpmBuild{
			"amd64": {Package: "@opencode/cli-linux-x64", Baseline: "@opencode/cli-linux-x64-baseline"}, "arm64": {Package: "@opencode/cli-linux-arm64"},
		}},
	},
	{
		ID: "antigravity", Name: "Antigravity", Vendor: "Google", License: "proprietary", Helper: true, DiskMB: 360, MemoryMB: 123,
		Task: "--prompt-interactive", Command: antigravityCommand, Continue: slices.Concat(antigravityCommand, []string{"--continue"}),
		Direct: &DirectPackage{MaxMB: 300, Files: "https://storage.googleapis.com/antigravity-public/antigravity-cli/", Manifests: map[string]string{
			"amd64": antigravityManifests + "linux_amd64.json", "arm64": antigravityManifests + "linux_arm64.json",
		}},
	},
	{
		ID: "mistral-vibe", Name: "Mistral Vibe", Vendor: "Mistral AI", License: "Apache-2.0", Helper: true, DiskMB: 600, MemoryMB: 240,
		Command: vibeCommand, Continue: slices.Concat(vibeCommand, []string{"--continue"}),
		Python: &PythonPackage{Package: "mistral-vibe", Version: "3.13"},
	},
	{
		ID: "pi", Name: "Pi", Vendor: "Earendil Works", License: "MIT", AnyModel: true, EndOfTurn: true, Helper: true, DiskMB: 126, MemoryMB: 114,
		Command: piCommand, Continue: slices.Concat(piCommand, []string{"--continue"}),
		Github: &GithubPackage{Repo: "earendil-works/pi", MaxMB: 200, Files: map[string]string{"amd64": "pi-linux-x64.tar.gz", "arm64": "pi-linux-arm64.tar.gz"}},
	},
}

// Program is the first absolute path of the command; words before it set variables. Empty: there is no such tool.
func Program(id string) string {
	tool, _ := Find(id)
	i := slices.IndexFunc(tool.Command, path.IsAbs)
	if i < 0 {
		return ""
	}
	return tool.Command[i]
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

// ReviewFocus is what a reviewer looks for unless a person says something else.
const ReviewFocus = `- Mistakes that make it work wrongly, also in rare cases and after errors
- Security holes, and missing checks of what comes from outside
- Data that gets lost or damaged
- Things that worked before and no longer do
Not style, names or taste.`

// HelperModel checks the form that a tool wants for a model. Empty is the default of the tool. One that works with any company would then
// take one for which it finds a key, so there the company has to be named.
func HelperModel(tool, model string) error {
	t, _ := Find(tool)
	provider, name, both := strings.Cut(model, "/")
	switch {
	case t.AnyModel && (!both || provider == "" || name == ""):
		return fmt.Errorf("%s needs a model with its company, such as deepseek/deepseek-flash", t.Name)
	case model == "":
	case tool == "claude-code" && !slices.Contains(Reviewers[0].Models, model) && !strings.HasPrefix(model, "claude-"):
		return errors.New("Claude Code takes sonnet, haiku, opus or a full name that begins with claude-") //nolint:staticcheck // for people, and it begins with a name
	}
	return nil
}
