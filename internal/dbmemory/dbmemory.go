// Package dbmemory knows how much memory a database server gets for its data. The API names the numbers before a change,
// the agent writes them.
package dbmemory

import (
	"fmt"

	"golang.org/x/sys/unix"
)

// Small is what MariaDB and PostgreSQL take by themselves, so that profile needs no config.
const Small = "small"

const (
	smallMB = 128
	stepMB  = 128 // InnoDB rounds to this
)

type Option struct {
	Profile string
	MB      int
}

// Options lists the profiles for a server, without those that would bring nothing over the one before.
func Options(serverMB int) []Option {
	out := []Option{{Small, smallMB}}
	for _, o := range []Option{{"medium", min(serverMB/8, 4096)}, {"large", min(serverMB/4, 16384)}} {
		o.MB -= o.MB % stepMB
		if o.MB > out[len(out)-1].MB {
			out = append(out, o)
		}
	}
	return out
}

// Find returns false for a profile that this server is too small for.
func Find(serverMB int, profile string) (mb int, ok bool) {
	for _, o := range Options(serverMB) {
		if o.Profile == profile {
			return o.MB, true
		}
	}
	return 0, false
}

func ServerMB() (int, error) {
	var info unix.Sysinfo_t
	if err := unix.Sysinfo(&info); err != nil {
		return 0, fmt.Errorf("read the memory of the server: %w", err)
	}
	return int(uint64(info.Totalram) * uint64(info.Unit) >> 20), nil //nolint:gosec,unconvert // the fields differ by architecture
}
