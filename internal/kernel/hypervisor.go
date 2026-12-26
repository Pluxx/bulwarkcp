package kernel

import (
	"slices"
	"strings"
)

// MadeByHypervisor recognises virtual machines and disks by the name of their maker or model.
func MadeByHypervisor(name string) bool {
	if strings.HasPrefix(name, "Amazon EC2") {
		return !strings.Contains(name, ".metal")
	}
	return slices.ContainsFunc([]string{"QEMU", "KVM", "VMware", "Virtual", "Xen", "Amazon Elastic Block", "Msft", "PersistentDisk", "BHYVE", "Google Compute Engine", "vServer", "OpenStack", "Droplet"}, func(maker string) bool {
		return strings.Contains(name, maker)
	})
}
