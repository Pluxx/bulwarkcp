// Package sshports keeps the ports of SSH where the panel can read them without asking the agent, which writes the file.
package sshports

import (
	"os"
	"slices"
	"strconv"
	"strings"
)

// FirstHigh is the first port that any program may listen on.
const FirstHigh = 1024

// Owner names it in messages about a port that is taken.
const Owner = "the SSH server"

// File also has the ports that a waiting change would go back to.
var File = "/etc/bulwarkcp/firewall/ssh-ports"

func Format(ports []int) string {
	var out strings.Builder
	for _, p := range ports {
		out.WriteString(strconv.Itoa(p) + "\n")
	}
	return out.String()
}

// Read returns nothing without a file: the agent refuses a taken port anyway.
func Read() []int {
	text, _ := os.ReadFile(File)
	var ports []int
	for _, field := range strings.Fields(string(text)) {
		if p, err := strconv.Atoi(field); err == nil && p > 0 && p <= 65535 {
			ports = append(ports, p)
		}
	}
	return ports
}

// High are those that a site or stack could take while sshd lets them go.
func High(ports []int) []int {
	return slices.DeleteFunc(slices.Clone(ports), func(p int) bool { return p < FirstHigh })
}
