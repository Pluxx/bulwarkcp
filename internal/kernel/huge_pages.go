package kernel

import (
	"os"
	"strings"
)

// HugePagesFile is applied by systemd at every start. Its content is the setting, so there is no second copy to disagree with.
const HugePagesFile = "/etc/tmpfiles.d/bulwarkcp-memory.conf"

const (
	// HugePagesSwitch says when programs get memory in blocks of 2 MB: always, or only when they ask (madvise).
	HugePagesSwitch = "/sys/kernel/mm/transparent_hugepage/enabled"
	hugePagesHeader = "# Managed by BulwarkCP."
)

// hugePagesMode is what the kernel gets. Debian's default is "always"; MariaDB then holds tens of MB that it never fills.
func hugePagesMode(saveMemory bool) string {
	if saveMemory {
		return "madvise"
	}
	return "always"
}

func HugePagesConfig(saveMemory bool) string {
	return hugePagesHeader + ` Change it in the panel under Settings, or delete this line: BulwarkCP then leaves the file alone.
w ` + HugePagesSwitch + " - - - - " + hugePagesMode(saveMemory) + "\n"
}

// SavesMemory reads the setting. It is nil on servers where BulwarkCP doesn't manage it.
func SavesMemory() *bool {
	content, err := os.ReadFile(HugePagesFile)
	if err != nil {
		return nil
	}
	return savesMemory(string(content))
}

func savesMemory(content string) *bool {
	for _, on := range []bool{true, false} {
		if content == HugePagesConfig(on) {
			return &on
		}
	}
	return nil
}

// WantsHugePages is true when the kernel hands them out unasked and nobody chose that at the boot prompt.
func WantsHugePages(state, commandLine string) bool {
	return strings.Contains(state, "[always]") && !strings.Contains(commandLine, "transparent_hugepage=")
}
