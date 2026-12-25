package api

import (
	"cmp"
	"context"
	"slices"
	"strconv"
	"strings"
	"time"

	"bulwarkcp/internal/agent/ops"
	"bulwarkcp/internal/api/apigen"
	"bulwarkcp/internal/jobs"
	"bulwarkcp/internal/phpver"
)

var programNames = map[string]string{
	"nginx": "nginx", "mariadb": "MariaDB", "postgresql": "PostgreSQL", "docker": "Docker", "redis": "Redis", "memcached": "Memcached",
	"crowdsec": "CrowdSec", "fail2ban": "fail2ban", "ssh": "OpenSSH", "restic": "restic", "rclone": "rclone", "git": "Git", "composer": "Composer", "wp-cli": "WP-CLI", "frankenphp": "FrankenPHP",
}

// nodeSupport is the last day with security updates. Source: https://github.com/nodejs/release#release-schedule
var nodeSupport = map[string]time.Time{
	"20": time.Date(2026, time.April, 30, 0, 0, 0, 0, time.UTC), "22": time.Date(2027, time.April, 30, 0, 0, 0, 0, time.UTC),
	"24": time.Date(2028, time.April, 30, 0, 0, 0, 0, time.UTC), "26": time.Date(2029, time.April, 30, 0, 0, 0, 0, time.UTC),
}

// GetSoftware compares what is installed now with the last look for updates, so it asks nobody outside.
func (s *Server) GetSoftware(ctx context.Context, _ apigen.GetSoftwareRequestObject) (apigen.GetSoftwareResponseObject, error) {
	software, err := s.Agent.SoftwareVersions(ctx, ops.SoftwareVersionsIn{})
	if err != nil {
		return nil, err
	}
	updates, err := jobs.PendingUpdates(ctx, s.Store)
	if err != nil {
		return nil, err
	}
	release, err := jobs.GetPanelRelease(ctx, s.Store)
	if err != nil {
		return nil, err
	}
	panel := apigen.Program{ID: "panel", Name: "BulwarkCP", Installed: s.Version}
	if release.Offered != s.Version {
		panel.Offered, panel.Security = release.Offered, release.Security
	}
	programs := mapAll(software.Programs, func(p ops.Program) apigen.Program { return program(p, updates, time.Now()) })
	slices.SortFunc(programs, func(a, b apigen.Program) int { return cmp.Compare(strings.ToLower(a.Name), strings.ToLower(b.Name)) })
	return apigen.GetSoftware200JSONResponse{CheckedAt: updates.At, Programs: append([]apigen.Program{panel}, programs...)}, nil
}

func program(p ops.Program, updates jobs.Updates, now time.Time) apigen.Program {
	out := apigen.Program{ID: p.ID, Name: programNames[p.ID]}
	if php, ok := strings.CutPrefix(p.ID, "php"); ok {
		version, known := phpver.Find(php)
		out.Name, out.EndOfLife = "PHP "+php, known && version.EndOfLife(now)
	} else if major, ok := strings.CutPrefix(p.ID, "node"); ok {
		last, known := nodeSupport[major]
		out.Name, out.EndOfLife = "Node.js "+major, known && !now.Before(last.AddDate(0, 0, 1))
	}
	if p.Package == "" { // not from a package: its publisher named the newest version
		out.Installed = p.Version
		if newest := updates.Newest[p.ID]; newerVersion(newest, p.Version) {
			out.Offered, out.Security = newest, false
		}
		return out
	}
	out.Installed, _ = jobs.ShortVersions(p.Version, p.Version)
	// An update that was installed since the last look is none any more.
	if i := slices.IndexFunc(updates.Programs, func(u ops.Package) bool { return u.Name == p.Package && u.Current == p.Version }); i >= 0 {
		out.Installed, out.Offered = jobs.ShortVersions(p.Version, updates.Programs[i].Candidate)
		out.Security = updates.Programs[i].Security
	}
	return out
}

// newerVersion compares plain versions such as 22.21.1.
func newerVersion(a, b string) bool {
	parse := func(v string) (out []int) {
		for part := range strings.SplitSeq(v, ".") {
			n, err := strconv.Atoi(part)
			if err != nil {
				return nil
			}
			out = append(out, n)
		}
		return out
	}
	return slices.Compare(parse(a), parse(b)) > 0
}
