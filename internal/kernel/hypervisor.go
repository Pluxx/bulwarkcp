package kernel

import (
	"slices"
	"strings"
)

// MadeByHypervisor recognises virtual machines and disks by the name of their maker or model.
func MadeByHypervisor(name string) bool {
	return slices.ContainsFunc([]string{"QEMU", "KVM", "VMware", "Virtual", "Xen", "Amazon Elastic Block", "Msft", "PersistentDisk", "BHYVE"}, func(maker string) bool {
		return strings.Contains(name, maker)
	})
}
