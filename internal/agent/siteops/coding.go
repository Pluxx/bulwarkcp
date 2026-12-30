package siteops

import (
	"fmt"
	"slices"
	"strings"

	"bulwarkcp/internal/coding"
)

// CodingSlice holds all consoles of coding agents. WorkspaceSlice is a part of it, by its name.
const CodingSlice = "bulwarkcpcoding.slice"

// A hyphen would make "a-b" a part of "a", which then ends with it, so a dot stands for it: no name has one.
func WorkspaceSlice(workspace string) string {
	return "bulwarkcpcoding-" + strings.ReplaceAll(workspace, "-", ".") + ".slice"
}

// SliceWorkspace is the workspace of such a slice.
func SliceWorkspace(slice string) string {
	return strings.ReplaceAll(strings.TrimSuffix(strings.TrimPrefix(slice, "bulwarkcpcoding-"), ".slice"), ".", "-")
}

// WorkspaceDir belongs to root; its user owns "home", with the sign-ins of the tools, and "work" below it.
func WorkspaceDir(workspace string) string { return "/srv/agents/" + workspace }

// WorkspaceSandbox is for programs that do what some text tells them: they see their workspace and nothing else that is hosted here.
// What they reach over the network is up to local-ports.tmpl.
func WorkspaceSandbox(workspace string, limits coding.Limits) []string {
	return append([]string{
		"User=a_" + workspace,
		"Slice=" + WorkspaceSlice(workspace),
		"TemporaryFileSystem=/srv:ro",
		"BindPaths=" + WorkspaceDir(workspace),
		"ReadWritePaths=" + WorkspaceDir(workspace),
		hiddenSettings,
		fmt.Sprintf("MemoryHigh=%dM", limits.High),
		fmt.Sprintf("MemoryMax=%dM", limits.Max),
		"TasksMax=1024",
		"CPUWeight=50",
		// When memory runs out, agents go before sites, and one of their commands before the agent.
		"OOMScoreAdjust=500",
		"OOMPolicy=continue",
		"TimeoutStopSec=10",
	}, isolation...)
}

// WorkspaceReading is for work that only looks at the projects of a workspace, but may start programs that a project names, such as the
// filters of Git. Nobody confirms it, so these programs get nothing beyond the files of the projects: no sign-ins and keys, no network,
// and nothing to change. Without the capability of the other programs of the workspace they can't look into those either, see isolation.
func WorkspaceReading(workspace string, limits coding.Limits) []string {
	dir := WorkspaceDir(workspace)
	props := slices.DeleteFunc(WorkspaceSandbox(workspace, limits), func(prop string) bool {
		return prop == "BindPaths="+dir || prop == "ReadWritePaths="+dir || strings.HasPrefix(prop, "CapabilityBoundingSet=") || strings.HasPrefix(prop, "AmbientCapabilities=")
	})
	return append(props, "BindReadOnlyPaths="+dir+"/work", "PrivateNetwork=yes", "CapabilityBoundingSet=", "AmbientCapabilities=")
}

// TaskFile is below the home folder of a workspace.
func TaskFile(console int64) string { return fmt.Sprintf(".consoles/%d.task", console) }
