// Package distro knows the supported distributions. Every other package treats them alike.
package distro

import (
	"os"
	"strings"
)

type Release struct {
	ID, Version, Codename string
}

// php is the version each distribution maintains itself; the others come from an extra repository.
var php = map[string]string{"ubuntu24.04": "8.3", "ubuntu26.04": "8.5", "debian13": "8.4"}

func (r Release) PHP() string { return php[r.ID+r.Version] }

func (r Release) Name() string {
	if r.ID == "debian" {
		return "Debian"
	}
	return "Ubuntu"
}

// Current reads the server's own release. Without the file the fields are empty.
func Current() Release {
	data, _ := os.ReadFile("/etc/os-release")
	return parse(string(data))
}

func parse(text string) Release {
	fields := map[string]string{}
	for line := range strings.Lines(text) {
		if key, value, ok := strings.Cut(strings.TrimSpace(line), "="); ok {
			fields[key] = strings.Trim(value, `"'`)
		}
	}
	return Release{ID: fields["ID"], Version: fields["VERSION_ID"], Codename: fields["VERSION_CODENAME"]}
}
