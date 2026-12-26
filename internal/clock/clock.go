// Package clock tells the time in the server's time zone of right now. Go reads the zone once, when a program starts, so time.Now
// would keep the old one after somebody has changed it. Use this wherever an hour or a day that people chose counts.
package clock

import (
	"os"
	"strings"
	"sync/atomic"
	"time"
)

var file = "/etc/localtime" // a link into the database of time zones

type known struct {
	target string
	zone   *time.Location
}

var last atomic.Pointer[known]

// Zone falls back to the one the program started with.
func Zone() *time.Location {
	target, err := os.Readlink(file)
	if err != nil {
		return time.Local
	}
	if k := last.Load(); k != nil && k.target == target {
		return k.zone
	}
	_, name, found := strings.Cut(target, "/zoneinfo/")
	zone, err := time.LoadLocation(name)
	if !found || err != nil {
		return time.Local
	}
	last.Store(&known{target, zone})
	return zone
}

func Now() time.Time { return time.Now().In(Zone()) }

// At is the moment of a Unix time.
func At(seconds int64) time.Time { return time.Unix(seconds, 0).In(Zone()) }
