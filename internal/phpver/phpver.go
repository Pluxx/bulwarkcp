// Package phpver knows which PHP versions still get security fixes. Source: https://www.php.net/supported-versions.php,
// read on 2026-12-24.
package phpver

import "time"

type Version struct {
	Name string
	// SecurityUntil is the last day with upstream support.
	SecurityUntil time.Time
}

func (v Version) EndOfLife(now time.Time) bool { return !now.Before(v.SecurityUntil.AddDate(0, 0, 1)) }

func until(year int, month time.Month, day int) time.Time {
	return time.Date(year, month, day, 0, 0, 0, 0, time.UTC)
}

// All lists the installable versions, newest first.
var All = []Version{
	{"8.6", until(2030, time.December, 31)},
	{"8.5", until(2029, time.December, 31)},
	{"8.4", until(2028, time.December, 31)},
	{"8.3", until(2027, time.December, 31)},
	{"8.2", until(2026, time.December, 31)},
	{"8.1", until(2025, time.December, 31)},
	{"8.0", until(2023, time.November, 26)},
	{"7.4", until(2022, time.November, 28)},
}

// Supported lists the versions to offer by default, newest first.
func Supported(now time.Time) []string {
	names := []string{}
	for _, v := range All {
		if !v.EndOfLife(now) {
			names = append(names, v.Name)
		}
	}
	return names
}

func Find(name string) (Version, bool) {
	for _, v := range All {
		if v.Name == name {
			return v, true
		}
	}
	return Version{}, false
}
