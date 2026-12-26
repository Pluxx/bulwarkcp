package validate

import (
	"errors"
	"net/url"
	"path"
	"strings"
	"unicode/utf8"
)

const panelFolder = "panel"

// PanelRepository is where the panel's own backups are for a target with this address: a repository with a password of its own, because
// every admin may know that of the target. The command that brings the panel back derives it in the same way, so it must never change.
func PanelRepository(target string) string {
	kind, address, _ := strings.Cut(target, ":")
	address = strings.TrimRight(address, "/")
	switch {
	case kind == "b2" && strings.HasSuffix(address, ":"), kind == "b2" && !strings.Contains(address, ":"):
		return "b2:" + strings.TrimSuffix(address, ":") + ":" + panelFolder
	case kind == "rest" && deepRest(address):
		return target[:len(kind)+1] + address + "-" + panelFolder
	}
	return kind + ":" + address + "/" + panelFolder
}

// deepRest: restic's REST server takes at most two folders, and with --private-repos the first one must stay the user's.
func deepRest(address string) bool {
	u, err := url.Parse(address)
	return err == nil && strings.Contains(strings.Trim(path.Clean("/"+u.Path), "/"), "/")
}

// PanelRepositoryClash is true if one target lies where the panel would keep its backups for the other.
func PanelRepositoryClash(a, b string) bool {
	return within(a, PanelRepository(b)) || within(b, PanelRepository(a))
}

func within(repository, folder string) bool {
	repository, folder = samePlace(repository), samePlace(folder)
	return repository == folder || strings.HasPrefix(repository, folder+"/")
}

// samePlace gives addresses of the same place the same spelling, as far as the text shows it.
func samePlace(repository string) string {
	kind, address, _ := strings.Cut(repository, ":")
	switch kind {
	case "s3", "rest":
		if u, err := url.Parse(address); err == nil {
			address = strings.ToLower(strings.TrimSuffix(strings.TrimSuffix(u.Host, ":443"), ".")) + path.Clean("/"+u.Path)
		}
	case "b2":
		address = strings.Replace(address, ":", "/", 1)
	default: // OneDrive ignores the case, and local names have none
		address = strings.ToLower(address)
	}
	return kind + ":" + strings.TrimPrefix(path.Clean("/"+address), "/")
}

// PanelBackupPassword guards the key that opens all secrets of the panel, at a place that others can read.
func PanelBackupPassword(s string) error {
	if utf8.RuneCountInString(s) < 12 || len(s) > 512 || hasControl(s) || strings.TrimSpace(s) != s {
		return errors.New("use 12 to 512 characters without line breaks, and no spaces around them")
	}
	return nil
}

// BackupHost tells apart what several panels store in one repository.
func BackupHost(s string) error {
	return pattern(`bulwarkcp(-[0-9a-f]{8})?`, "not a name for the snapshots of a panel")(s)
}
