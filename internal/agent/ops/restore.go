package ops

import "regexp"

// RestoredCopy is the folder in a site's files that backup.restore unpacks a snapshot into. Files shows it, and nginx serves nothing
// hidden.
func RestoredCopy(snapshot string) string { return ".restore-" + snapshot[:8] }

var restoredCopy = regexp.MustCompile(`\.restore-[0-9a-f]{8}\b`)

func IsRestoredCopy(name string) bool { return name != "" && FindRestoredCopy(name) == name }

// FindRestoredCopy returns the first such folder that a text names, or "".
func FindRestoredCopy(text string) string { return restoredCopy.FindString(text) }
