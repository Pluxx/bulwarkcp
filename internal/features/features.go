// Package features lists the optional parts of the panel. All are off until someone switches them on.
package features

import (
	"context"
	"slices"

	"bulwarkcp/internal/costs"
	"bulwarkcp/internal/store"
	"bulwarkcp/internal/store/db"
)

type Feature struct {
	Name, Title, Summary, Cost string
	// Needs lists agent components installed when the feature is switched on.
	Needs []string
}

var All = []Feature{
	{"databases", "Databases and LDB", "MariaDB or PostgreSQL for your sites, with LDB as the web tool.", "About " + costs.Database + " for the database server. LDB runs only while someone uses it.", nil},
	{"docker", "Docker", "Containers, Compose projects and game servers, each isolated under its own user.", "About " + costs.Docker + " per stack for its own Docker daemon, plus the containers.", []string{"docker"}},
	{"traffic", "Traffic statistics", "Requests, errors and top pages per site, counted from the server's logs. No cookies, no stored addresses.", "A few MB of disk per site.", nil},
	{"uptime", "Uptime checks", "Calls your sites regularly and alerts you when one is down.", "Almost nothing.", nil},
	{"terminal", "Site terminal", "A shell in the browser that runs as the user of one site, never as root. Opening it needs a confirmed identity.", "About 5 MB of memory while a terminal is open.", nil},
	{"coding", "Coding agents", "Claude Code, Codex, OpenCode, Antigravity, Mistral Vibe and Pi in permanent consoles, each workspace under a user of its own. You install only the ones you want, and sign in with your own account.", "Nothing until a console is awake, then about 110 to 370 MB of memory for the agent and more for what it starts.", []string{"tmux"}},
	{"ssh", "SSH for sites", "A shell over SSH that runs as the user of one site, never as root. The key decides which site it opens. SFTP works without it.", "Nothing until somebody signs in, then about 6 MB of memory for each open shell.", nil},
	{"cloud", "Cloud storage for backups", "Google Drive and OneDrive as places for backups, and ZIP files on S3 and Backblaze B2. You need an app of your own at Google or Microsoft.", "Memory only while a backup runs, and 85 MB of disk space for rclone.", []string{"rclone"}},
	{"drives", "Cloud drives in the file manager", "People connect their own Google Drive or OneDrive and copy files into sites and workspaces. Read-only, and nobody else sees the files. Whoever takes over this server could read connected drives.", "Memory only while a folder is opened or a file is copied, and 85 MB of disk space for rclone.", []string{"rclone"}},
	{"assistant", "AI assistant", "Explains logs and errors, drafts configs, proposes changes you approve. Sends the data you ask about to the AI provider you choose. Needs the LLM Module.", "Almost nothing here; usage is billed by the provider.", nil},
	{"logcheck", "Log check", "Counts sign-ins, errors and attacks in the logs, compares them with earlier days and warns you. No line of a log is stored or sent.", "A few seconds of work once a day or every six hours, and a few MB of disk.", nil},
	{"errors", "Error overview", "Collects the errors of PHP, nginx and your apps once an hour, counts equal ones together and warns about new ones. Values and addresses in the messages are masked.", "A few seconds of work every hour, and a few MB of disk.", nil},
	{"diskhealth", "Disk health", "Reads once a day what the disks report about wear and errors, and warns before one fails. Of use only with real disks: those of a virtual server report nothing.", "A few seconds of work once a day. Nothing keeps running.", []string{"smartmontools"}},
	{"attackmap", "Attack map", "A world map of the countries from which strangers try to sign in or search your websites for holes, and country flags in the audit log. Counted on this server from its own logs; no address is sent anywhere.", "Nothing keeps running. A few seconds of work when you open the map, and a few MB of disk.", nil},
	{"vpn", "VPN", "Your phone and laptop reach this server through an encrypted tunnel (WireGuard), also the panel while it stays closed to the internet. On request all their traffic goes through the server.", "No process runs: the kernel does it. Under 1 MB of disk.", []string{"wireguard"}},
	{"mail", "Mail for sites", "Your sites send messages through your mail provider without seeing its password, each with a limit for an hour.", "Nothing between messages, about 10 MB of memory while one is sent.", nil},
	{"quota", "Storage limits in the file system", "The files of a customer's sites can't grow past the storage of the account, also over SFTP. Without this, the panel only counts and warns.", "Nothing keeps running. Switching it on counts all files of the sites once.", nil},
	{"agents", "AI agent access (MCP)", "Lets external AI agents use a limited set of tools with approvals.", "Almost nothing.", nil},
}

func key(name string) string { return "feature." + name }

func Known(name string) bool {
	return slices.ContainsFunc(All, func(f Feature) bool { return f.Name == name })
}

// Enabled is false for unknown features and on errors.
func Enabled(ctx context.Context, s *store.Store, name string) bool {
	return EnabledIn(ctx, s.Queries, name)
}

// EnabledIn is Enabled inside a transaction.
func EnabledIn(ctx context.Context, q *db.Queries, name string) bool {
	v, err := q.GetSetting(ctx, key(name))
	return err == nil && v == "1" && Known(name)
}

func List(ctx context.Context, s *store.Store) []string {
	on := []string{}
	for _, f := range All {
		if Enabled(ctx, s, f.Name) {
			on = append(on, f.Name)
		}
	}
	return on
}

func Set(ctx context.Context, s *store.Store, name string, on bool) error {
	return SetIn(ctx, s.Queries, name, on)
}

// SetIn is Set inside a transaction.
func SetIn(ctx context.Context, q *db.Queries, name string, on bool) error {
	v := "0"
	if on {
		v = "1"
	}
	return q.SetSetting(ctx, db.SetSettingParams{Key: key(name), Value: v})
}
