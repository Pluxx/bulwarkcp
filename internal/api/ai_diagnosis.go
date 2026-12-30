package api

import (
	"cmp"
	"context"
	"fmt"
	"net/http"
	"path"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	"bulwarkcp/internal/agent/ops"
	"bulwarkcp/internal/api/apigen"
	"bulwarkcp/internal/jobs"
	"bulwarkcp/internal/store/db"
)

const (
	diagnosisLines = 25
	diagnosisJobs  = 5
	soonExpired    = 7 * 24 * time.Hour
)

// DiagnoseSite collects in one call what a person would look at first. A part that can't be read is named, not fatal.
func (s *Server) DiagnoseSite(ctx context.Context, in apigen.DiagnoseSiteRequestObject) (apigen.DiagnoseSiteResponseObject, error) {
	site, err := s.site(ctx, in.SiteID, false)
	if err != nil {
		return nil, err
	}
	out := apigen.SiteDiagnosis{
		Name: site.Name, State: site.State, LastError: site.LastError, Hints: []string{}, Units: []apigen.Unit{}, Uptime: []apigen.UptimeCheck{},
		FailedJobs: []apigen.DiagnosisJob{}, AppLog: []string{}, ErrorLog: []string{},
	}
	hint := func(format string, args ...any) { out.Hints = append(out.Hints, fmt.Sprintf(format, args...)) }
	missing := func(part string, err error) bool {
		if err != nil {
			hint("The %s can't be read at the moment.", part)
			s.Log.Warn("diagnosis", "site", site.Name, "part", part, "error", err)
		}
		return err != nil
	}
	if site.State != "active" {
		hint("The site is %s, not active.", site.State)
	}
	if site.LastError != "" {
		hint("The last change of the site failed: see last_error.")
	}
	if fromJSON[apigen.SiteConfig](site.Config).Maintenance {
		hint("Maintenance mode is on: visitors get a 503.")
	}

	usage, err := s.Agent.SiteUsage(agentCtx(ctx), ops.SiteUsageIn{Name: site.Name})
	if !missing("state of the services", err) {
		for _, u := range usage.Units {
			out.Units = append(out.Units, unitOut(u))
			if u.Installed && (u.Active == "failed" || u.Sub == "auto-restart") {
				hint("%s keeps failing: see app_log.", u.Name)
			}
		}
	}
	for log, into := range map[string]*[]string{"app": &out.AppLog, "error": &out.ErrorLog} {
		res, err := s.Agent.SiteLogs(agentCtx(ctx), ops.SiteLogsIn{Name: site.Name, Log: log, Lines: diagnosisLines, Since: site.CreatedAt})
		if !missing(log+" log", err) {
			*into = append(*into, res.Lines...)
		}
	}
	if err := s.diagnoseRecords(ctx, site, &out, hint); err != nil {
		return nil, err
	}
	slices.Sort(out.Hints)
	return apigen.DiagnoseSite200JSONResponse(out), nil
}

func (s *Server) diagnoseRecords(ctx context.Context, site db.Site, out *apigen.SiteDiagnosis, hint func(string, ...any)) error {
	traffic, err := s.trafficSince(ctx, site.ID, 2, false)
	if err != nil {
		return err
	}
	for _, h := range traffic.Hours {
		out.Requests += h.Requests
		out.Errors4Xx += h.S4Xx
		out.Errors5Xx += h.S5Xx
	}
	if out.Errors5Xx > 0 {
		hint("%d of %d requests in the last two hours ended with a server error (5xx).", out.Errors5Xx, out.Requests)
	}
	checks, err := s.Store.ListUptimeChecks(ctx)
	if err != nil {
		return err
	}
	for _, c := range checks {
		if deref(c.SiteID) != site.ID {
			continue
		}
		out.Uptime = append(out.Uptime, uptimeOut(c))
		if c.State == "down" {
			what := map[string]string{jobs.UptimeTCP: "port ", jobs.UptimeCertificate: "the certificate of ", jobs.UptimeFile: "the file "}[c.Kind]
			hint("The uptime check of %s%s fails: %s", what, c.Url, c.LastError)
		}
	}
	if site.CertificateID != nil {
		cert, err := s.Store.GetCertificate(ctx, *site.CertificateID)
		if err != nil {
			return err
		}
		out.CertificateUntil = &cert.NotAfter
		if left := time.Until(time.Unix(cert.NotAfter, 0)); cert.NotAfter > 0 && left < soonExpired {
			hint("The certificate %s ends on %s. Last problem with renewing it: %s", cert.Name, time.Unix(cert.NotAfter, 0).UTC().Format(time.DateOnly), cmp.Or(cert.LastError, "none"))
		}
	}
	rows, err := s.Store.ListJobs(ctx, db.ListJobsParams{SiteID: &site.ID, State: new("failed")})
	if err != nil {
		return err
	}
	for _, j := range rows[:min(len(rows), diagnosisJobs)] {
		out.FailedJobs = append(out.FailedJobs, apigen.DiagnosisJob{ID: j.ID, Title: j.Title, Error: j.Error, FinishedAt: j.FinishedAt})
	}
	return nil
}

func uptimeOut(c db.UptimeCheck) apigen.UptimeCheck {
	return apigen.UptimeCheck{
		ID: c.ID, SiteID: c.SiteID, URL: c.Url, Keyword: c.Keyword, IntervalS: int(c.IntervalS), Enabled: c.Enabled != 0,
		Kind: new(apigen.UptimeCheckKind(c.Kind)), AlertAfter: new(int(c.AlertAfter)), Options: uptimeOptionsOut(c),
		State: apigen.UptimeCheckState(c.State), LastMs: int(c.LastMs), LastError: c.LastError, CheckedAt: c.CheckedAt,
	}
}

const (
	fileLines    = 200
	fileMaxLines = 1000
)

// privateNames are files that usually hold passwords or keys. Models never get them, whatever a policy says.
var (
	privateNames = []string{
		"wp-config*", "settings*.php", "settings.py", "local_settings.py", "localsettings.php", "env.php", "config.php", "config.local.php", "database.php", "parameters.php",
		"application*.properties", "application*.y*ml", "appsettings*.json", "client_secret*.json", "*credentials*.json", "my.cnf", "*htpasswd*",
		"*.env", "*.ini", "*.ppk", "*.tfstate", "*.tfvars", "*.bak", "*.old", "*.orig", "*.save", "*.dist", "*~",
		"localconfiguration.php", "additional.php", "auth.json", "id_*", "*.pem", "*.key", "*.p12", "*.pfx", "*.crt", "*.sql", "*.sql.gz", "*.sqlite*", "*.db", "credentials*", "secrets*", "database.yml", "parameters.y*ml", "configuration.php", "config.inc.php",
	}
	// They explain many errors. A password in them is masked like in every other result.
	phpSettings     = []string{"php.ini", ".user.ini"}
	privateFileText = "This file may hold passwords or keys, so AI can't read it."
)

func privateFile(name string) bool {
	for part := range strings.SplitSeq(strings.ToLower(path.Clean("/"+name)), "/") {
		if slices.Contains(phpSettings, part) {
			continue
		}
		if strings.HasPrefix(part, ".") { // .env, .git, .htpasswd, .my.cnf, .ssh
			return true
		}
		if slices.ContainsFunc(privateNames, func(pattern string) bool { ok, _ := path.Match(pattern, part); return ok }) {
			return true
		}
	}
	return false
}

// ReadFileLines is the way models read a file: in parts, and without those that usually hold secrets.
func (s *Server) ReadFileLines(ctx context.Context, in apigen.ReadFileLinesRequestObject) (apigen.ReadFileLinesResponseObject, error) {
	refuse := func(name string) error {
		if name == "" || privateFile(name) {
			return problem(http.StatusForbidden, "private_file", "%s", privateFileText)
		}
		return nil
	}
	if err := refuse(in.Params.Path); err != nil {
		return nil, err
	}
	file, err := s.readFile(ctx, in.SiteID, in.Params.Path, refuse) // again for the file behind a link
	if err != nil {
		return nil, err
	}
	if file.Binary || !utf8.ValidString(file.Text) {
		return nil, badInput("path", "This is not a text file.")
	}
	masker, err := s.knownSecrets(ctx, who(ctx))
	if err != nil {
		return nil, err
	}
	// Before it is cut: a part doesn't show that its lines belong to a key or to a value further up. Addresses are masked later.
	lines := masker.Lines(strings.Split(strings.TrimSuffix(file.Text, "\n"), "\n"))
	for i := range lines {
		lines[i] = masker.Restore(lines[i])
	}
	first := max(1, deref(in.Params.From))
	count := fileLines
	if in.Params.Count != nil {
		count = min(max(*in.Params.Count, 1), fileMaxLines)
	}
	start := min(first-1, len(lines))
	return apigen.ReadFileLines200JSONResponse{From: first, Total: len(lines), Lines: append([]string{}, lines[start:min(start+count, len(lines))]...)}, nil
}

// fileTools need a switch of their own, because files hold more than status and settings do.
var fileTools = []string{"list_files", "read_file_lines"}

func (s *Server) mayReadFiles(ctx context.Context, c toolCaller) bool {
	if c.agent != nil {
		return c.policy.Files
	}
	config, err := jobs.LoadAIConfig(ctx, s.Store)
	return err == nil && config.Files
}
