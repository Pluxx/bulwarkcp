// Package costs says what the optional parts of the panel need. The numbers live only here: the UI, the features, the
// security report and the setup command take them from this package.
package costs

import "strings"

// Memory while the program runs.
const (
	Database = "80 to 150 MB of memory"
	Docker   = "100 MB of memory" // for each stack
	CrowdSec = "60 to 100 MB of memory"
	Fail2ban = "20 to 30 MB of memory"
)

const forSites = "Runs only for sites that switch it on, with the memory you set there. "

// Disk space: what apt reports on Ubuntu 24.04 with nginx installed, or the size of the files. December 2026.
var components = map[string]string{
	"mariadb":       "About " + Database + " while it runs, and 200 MB of disk space.",
	"postgresql":    "About " + Database + " while it runs, and 230 MB of disk space.",
	"ldb":           "Memory only while someone uses it, and 5 MB of disk space.",
	"docker":        "About " + Docker + " for each stack, and 410 MB of disk space without the apps.",
	"crowdsec":      "About " + CrowdSec + " all the time, and 370 MB of disk space.",
	"fail2ban":      "About " + Fail2ban + " all the time, and 5 MB of disk space.",
	"frankenphp8.5": "About 50 MB of memory for each site that switches it on, while it has visitors, and 230 MB of disk space.",
	"memcached":     forSites + "About 2 MB of disk space.",
	"redis":         forSites + "About 8 MB of disk space.",
	"restic":        "Memory only while a backup runs, and 22 MB of disk space.",
	"rclone":        "Memory only while a backup runs or a cloud drive is read, and 85 MB of disk space.",
	"tmux":          "About 2 MB of memory for each console that is awake, and 2 MB of disk space.",
	"wireguard":     "No memory of its own, since the kernel does the work, and under 1 MB of disk space.",
	"smartmontools": "Memory only while the panel looks at the disks, and 3 MB of disk space.",
	"nginx":         "Always there as the web server of all sites. About 5 MB of memory.",
	"ssh":           "Always there for access to the server and for SFTP. About 5 MB of memory.",
	"git":           "Always there for deployments. About 25 MB of disk space.",
	"composer":      "About 4 MB of disk space.",
	"wp-cli":        "About 6 MB of disk space.",
}

// Component describes one of the agent's components, or returns "" for an unknown one.
func Component(id string) string {
	switch {
	case strings.HasPrefix(id, "php"):
		return "About 130 MB of disk space. Memory only once a site uses this version."
	case strings.HasPrefix(id, "node"):
		return "About 210 MB of disk space. Memory only once a site uses this version."
	}
	return components[id]
}
