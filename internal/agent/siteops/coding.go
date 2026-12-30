package siteops

import (
	"fmt"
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

// TaskFile is below the home folder of a workspace.
func TaskFile(console int64) string { return fmt.Sprintf(".consoles/%d.task", console) }
