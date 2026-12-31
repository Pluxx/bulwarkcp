package server

import (
	"compress/gzip"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"syscall"
	"time"

	"bulwarkcp/internal/agent/exec"
	"bulwarkcp/internal/agent/logcount"
	"bulwarkcp/internal/agent/ops"
	"bulwarkcp/internal/agent/proto"
	"bulwarkcp/internal/clock"
	"bulwarkcp/internal/packs/protocol"
	"bulwarkcp/internal/render"
)

// The numbers of the log check, see ADR 028. Logs hold what attackers write, so they are read by a process without root and without
// network, which sees nothing of the server but these logs and can change none of them, and which goes last when others need the processor or the disk.

const (
	summaryTime   = 8 * time.Minute // for everything; what is missing then is left out
	logBytes      = 4 << 30         // of the logs of all sites, unpacked
	journalBytes  = 512 << 20       // of each question to the journal
	journalTime   = time.Minute     // likewise
	rotatedLogs   = 14              // as in logrotate.tmpl
	phpFatalError = "PHP (Fatal|Parse) error"
	outOfMemory   = "^(Memory cgroup out|Out) of memory: Killed process "
)

var logSandbox = []string{
	"DynamicUser=yes", "CapabilityBoundingSet=CAP_DAC_READ_SEARCH", "AmbientCapabilities=CAP_DAC_READ_SEARCH", "NoNewPrivileges=yes",
	"PrivateNetwork=yes", "RestrictAddressFamilies=AF_UNIX", "ProtectSystem=strict", "ProtectHome=yes", "PrivateTmp=yes", "PrivateDevices=yes",
	"PrivateIPC=yes", "ProtectProc=invisible", "ProtectHostname=yes", "ProtectClock=yes", "ProtectKernelTunables=yes", "ProtectKernelModules=yes",
	"ProtectKernelLogs=yes", "ProtectControlGroups=yes", "RestrictNamespaces=yes", "RestrictRealtime=yes", "RestrictSUIDSGID=yes",
	"LockPersonality=yes", "MemoryDenyWriteExecute=yes", "SystemCallArchitectures=native", "SystemCallFilter=@system-service",
	"SystemCallErrorNumber=EPERM", "TemporaryFileSystem=/:ro",
	// Programs, then the journal.
	"BindReadOnlyPaths=/usr -/lib -/lib64 -/etc/localtime -/etc/machine-id -/var/log/journal -/run/log/journal",
	"LimitCORE=0", "LimitFSIZE=0", "MemoryMax=256M", "MemorySwapMax=0", "TasksMax=64", "RuntimeMaxSec=570",
	"Nice=19", "CPUWeight=idle", "IOSchedulingClass=idle", "IOWeight=1", "OOMScoreAdjust=900",
}

// timerFiles are for changedTimers. Crontabs often hold passwords, so nothing else gets them.
const timerFiles = "BindReadOnlyPaths=-/etc/systemd/system -/etc/crontab -/etc/anacrontab -/etc/cron.d -/etc/cron.hourly -/etc/cron.daily -/etc/cron.weekly -/etc/cron.monthly -/var/spool/cron/crontabs"

// logSandboxOf adds the logs of the sites, whose other files hold passwords.
func logSandboxOf(sites []ops.LogSite) []string {
	props := slices.Clone(logSandbox)
	for _, site := range sites {
		props = append(props, "BindReadOnlyPaths=-"+render.SitesDir+site.Name+"/logs")
	}
	return props
}

func init() { Helpers["logs-summary"] = logsSummaryHelper }

func (a *Agent) LogsSummary(ctx context.Context, in ops.LogsSummaryIn) (out ops.LogsSummaryOut, err error) {
	seen := map[int64]bool{}
	for _, s := range in.Sites {
		if seen[s.ID] {
			return out, proto.Errorf("invalid", "sites: %d is there twice", s.ID)
		}
		seen[s.ID] = true
	}
	unlock, err := a.locks.lock(ctx, "logs-summary")
	if err != nil {
		return out, err
	}
	defer unlock()
	answer := &limitedBuffer{max: proto.MaxFrame}
	if err := runService(ctx, "logs-summary", in, answer, logLines(ctx), append(logSandboxOf(in.Sites), timerFiles)); err != nil {
		return out, fmt.Errorf("count in the logs: %w", err)
	}
	if err := proto.Decode(answer.Bytes(), &out); err != nil {
		return out, fmt.Errorf("count in the logs: %w", err)
	}
	// The process that answers has read what attackers write.
	for _, c := range out.Counts {
		if !slices.Contains(protocol.LogWords, c.ID) || c.Value < 0 || c.Site != 0 && !seen[c.Site] {
			return ops.LogsSummaryOut{}, errors.New("count in the logs: the answer has more than numbers")
		}
	}
	return out, nil
}

func logsSummaryHelper([]string) error {
	var in ops.LogsSummaryIn
	if err := json.NewDecoder(io.LimitReader(os.Stdin, proto.MaxFrame)).Decode(&in); err != nil {
		return err
	}
	if err := in.Validate(); err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(context.Background(), summaryTime)
	defer cancel()
	return json.NewEncoder(os.Stdout).Encode(summarizeLogs(ctx, in, time.Now()))
}

// logSummary collects the rows. What can't be found out is missing, because 0 would say that all is well.
type logSummary struct {
	since time.Time
	out   ops.LogsSummaryOut
}

func (s *logSummary) add(site int64, id string, value int64) {
	s.out.Counts = append(s.out.Counts, ops.LogCount{ID: id, Site: site, Value: value})
}

func (s *logSummary) failed(what string, err error) {
	fmt.Fprintf(os.Stderr, "%s could not be counted: %v\n", what, err)
}

func summarizeLogs(ctx context.Context, in ops.LogsSummaryIn, now time.Time) ops.LogsSummaryOut {
	s := &logSummary{since: now.Add(-time.Duration(in.Hours) * time.Hour), out: ops.LogsSummaryOut{Counts: []ops.LogCount{}}}
	s.server(ctx)
	fatal := s.phpErrors(ctx, in.Sites)
	deadline, _ := ctx.Deadline()
	left := int64(logBytes)
	for i, site := range in.Sites {
		// An equal share of what is left, so that one site can't use up what others need.
		waiting := len(in.Sites) - i
		budget := &logcount.Budget{Bytes: left / int64(waiting), Until: deadline}
		if rest := time.Until(deadline); waiting > 1 {
			budget.Until = time.Now().Add(max(rest/time.Duration(waiting), min(rest, 2*time.Second)))
		}
		before := budget.Bytes
		s.site(site, fatal, budget)
		left -= before - max(0, budget.Bytes)
		s.out.Truncated = s.out.Truncated || budget.Spent
	}
	return s.out
}

func (s *logSummary) server(ctx context.Context) {
	var ssh logcount.SSH
	if err := s.journal(ctx, ssh.Line, "MESSAGE,_PID", logcount.SSHEntries...); err != nil {
		s.failed("SSH", err)
	} else {
		s.out.Truncated = s.out.Truncated || ssh.Spent
		s.add(0, "ssh_failed_sign_ins", ssh.Failed)
		s.add(0, "ssh_accepted_sign_ins", ssh.Accepted)
		s.add(0, "ssh_sources", ssh.Sources())
		s.add(0, "ssh_busiest_source_percent", ssh.BusiestPercent())
		s.add(0, "ssh_root_sign_ins", ssh.Root)
	}
	var sudo logcount.Sudo
	// sudo writes as the user who called it. The second part finds what a very short run left without _EXE.
	if err := s.journal(ctx, sudo.Line, "MESSAGE,_UID,_CAP_EFFECTIVE", "_EXE=/usr/bin/sudo", "+", "SYSLOG_IDENTIFIER=sudo", "_UID=0"); err != nil {
		s.failed("sudo", err)
	} else {
		s.add(0, "sudo_uses", sudo.Uses)
		s.add(0, "sudo_refusals", sudo.Refusals)
	}
	if n, err := changedTimers("/", s.since); err != nil {
		s.failed("timers", err)
	} else {
		s.add(0, "system_timer_changes", n)
	}
	var units logcount.Units
	if err := s.journal(ctx, units.Line, "UNIT,MESSAGE_ID", "_PID=1", "MESSAGE_ID="+logcount.UnitFailed, "MESSAGE_ID="+logcount.UnitRestarted); err != nil {
		s.failed("systemd", err)
	} else {
		s.out.Truncated = s.out.Truncated || units.Spent
		s.add(0, "unit_failures", units.Failures)
		s.add(0, "units_failing_again", units.FailingAgain())
	}
	var kills logcount.Entries
	if err := s.journal(ctx, kills.Line, "_TRANSPORT", "--grep="+outOfMemory, "_TRANSPORT=kernel"); err != nil {
		s.failed("memory", err)
	} else {
		s.add(0, "out_of_memory_kills", kills.N)
	}
}

// phpErrors returns nil when the journal can't be read. A site writes to its own unit only, so it can only accuse itself.
func (s *logSummary) phpErrors(ctx context.Context, sites []ops.LogSite) map[string]int64 {
	if len(sites) == 0 {
		return nil
	}
	origins := logcount.Origins{Of: map[string]int64{}}
	args := []string{"--grep=" + phpFatalError}
	for _, site := range sites {
		for _, unit := range []string{render.MainUnit(site.Name), render.FrankenUnit(site.Name)} {
			origins.Of[unit] = 0
			args = append(args, "_SYSTEMD_UNIT="+unit)
		}
	}
	if err := s.journal(ctx, origins.Line, "_SYSTEMD_UNIT", args...); err != nil {
		s.failed("errors of PHP", err)
		return nil
	}
	return origins.Of
}

func (s *logSummary) journal(ctx context.Context, each func([]byte), fields string, args ...string) error {
	spent, err := countJournal(ctx, s.since, journalTime, each, fields, args...)
	s.out.Truncated = s.out.Truncated || spent
	return err
}

// countJournal reads the newest entries first, so that the oldest are missing when there are too many. spent says that they are.
func countJournal(ctx context.Context, since time.Time, limit time.Duration, each func([]byte), fields string, args ...string) (spent bool, err error) {
	ctx, cancel := context.WithTimeout(ctx, limit)
	defer cancel()
	budget := &logcount.Budget{Bytes: journalBytes, Until: time.Now().Add(limit - 5*time.Second)}
	args = append([]string{
		"--no-pager", "--quiet", "--reverse", "--output=json", "--output-fields=" + fields, "--since=@" + strconv.FormatInt(since.Unix(), 10),
	}, args...)
	err = pipe(func(w io.Writer) error {
		text, err := exec.Run(ctx, exec.Cmd{Bin: exec.Journalctl, Args: args, Stdout: w, OKExit: map[int]bool{1: true}}) // 1: nothing found
		if err == nil && strings.TrimSpace(text) != "" {
			err = errors.New("journalctl reported a problem")
		}
		return err
	}, func(r io.Reader) error {
		err := budget.Lines(r, each)
		if budget.Spent {
			cancel()
		}
		return err
	})
	if budget.Spent {
		return true, nil
	}
	return false, err
}

func (s *logSummary) site(site ops.LogSite, fatal map[string]int64, budget *logcount.Budget) {
	dir, err := os.OpenRoot(render.SitesDir + site.Name + "/logs")
	if err != nil {
		s.failed("a site", err)
		return
	}
	defer dir.Close()
	if err := ownedBy(dir, 0); err != nil { // otherwise the site could put anything there
		s.failed("a site", err)
		return
	}
	access := logcount.Access{Since: s.since}
	// The error log keeps a part of the budget for itself.
	first := &logcount.Budget{Bytes: budget.Bytes / 4 * 3, Until: budget.Until}
	budget.Bytes -= first.Bytes
	err = readLogs(dir, "access.log", s.since, first, access.Line)
	budget.Bytes, budget.Spent = budget.Bytes+max(0, first.Bytes), first.Spent
	if err != nil {
		s.failed("the requests of a site", err)
	} else {
		s.access(site.ID, &access)
	}
	log := logcount.Errors{Since: s.since, Location: clock.Zone()}
	if err := readLogs(dir, "error.log", s.since, budget, log.Line); err != nil {
		s.failed("the errors of a site", err)
		return
	}
	if fatal != nil {
		s.add(site.ID, "errors_php_fatal", log.PHPFatal+fatal[render.MainUnit(site.Name)]+fatal[render.FrankenUnit(site.Name)])
	}
	s.add(site.ID, "errors_upstream_timeout", log.Timeout)
	s.add(site.ID, "errors_permission", log.Permission)
	s.add(site.ID, "errors_not_found", log.NotFound)
}

func (s *logSummary) access(site int64, a *logcount.Access) {
	s.add(site, "requests", a.Requests)
	s.add(site, "responses_4xx", a.Status4)
	s.add(site, "responses_5xx", a.Status5)
	s.add(site, "busiest_source_percent", a.BusiestPercent())
	for _, kind := range []struct {
		word string
		n    int
	}{
		{"attack_path_traversal", logcount.Traversal}, {"attack_sql_injection", logcount.Injection}, {"attack_hidden_files", logcount.Hidden},
		{"attack_login_guessing", logcount.Login}, {"attack_scanners", logcount.Scanner},
	} {
		s.add(site, kind.word, a.Attacks[kind.n])
		s.add(site, kind.word+"_ok", a.AttacksOK[kind.n])
	}
}

// readLogs reads a log and what logrotate made of it, newest first, until one ends before since.
func readLogs(dir *os.Root, name string, since time.Time, budget *logcount.Budget, each func([]byte)) error {
	for i := range rotatedLogs + 1 {
		file := name
		if i > 0 {
			file += "." + strconv.Itoa(i)
		}
		f, err := openLog(dir, file)
		packed := false
		if err == nil && f == nil && i > 0 {
			packed = true
			f, err = openLog(dir, file+".gz")
		}
		if err != nil {
			return err
		}
		if f == nil { // a new log comes with the first request after the rotation
			continue
		}
		over, err := readLog(f, packed, since, budget, each)
		f.Close()
		if err != nil {
			return fmt.Errorf("read %s: %w", file, err)
		}
		if over {
			return nil
		}
	}
	return nil
}

func readLog(f *logFile, packed bool, since time.Time, budget *logcount.Budget, each func([]byte)) (over bool, err error) {
	st, err := f.Stat()
	if err != nil {
		return false, err
	}
	if st.ModTime().Before(since) {
		return true, nil
	}
	if !packed {
		if start := f.size - budget.Bytes; start > 0 { // the newest part of it
			budget.Spent = true
			if _, err := f.Seek(start, io.SeekStart); err != nil {
				return false, err
			}
		}
		// Without an end, a site with many visitors could be read forever.
		return budget.Spent, budget.Lines(io.LimitReader(f, f.size), each)
	}
	unpacked, err := gzip.NewReader(f)
	if err != nil {
		return false, err
	}
	err = budget.Lines(unpacked, each)
	return budget.Spent, errors.Join(err, unpacked.Close())
}

// changedTimers counts files that run commands on a schedule and were written or renamed since. The scheduled commands of sites are left
// out, because the panel keeps a record of them. A deleted file leaves no trace here.
func changedTimers(root string, since time.Time) (n int64, err error) {
	for _, pattern := range []string{
		"etc/systemd/system/*.timer", "etc/systemd/system/*.timer.d/*", "usr/local/lib/systemd/system/*.timer", "etc/crontab", "etc/anacrontab",
		"etc/cron.d/*", "etc/cron.hourly/*", "etc/cron.daily/*", "etc/cron.weekly/*", "etc/cron.monthly/*", "var/spool/cron/crontabs/*",
	} {
		files, err := filepath.Glob(root + pattern)
		if err != nil {
			return 0, err
		}
		for _, file := range files {
			if name := filepath.Base(file); strings.HasPrefix(name, "bulwarkcp-cron-") || name == render.IdleTimer {
				continue
			}
			st, err := os.Lstat(file)
			if errors.Is(err, fs.ErrNotExist) {
				continue
			}
			if err != nil {
				return 0, err
			}
			// The time of the last change of the inode can't be set to another one, unlike that of the content.
			if sys, ok := st.Sys().(*syscall.Stat_t); ok && !time.Unix(sys.Ctim.Sec, sys.Ctim.Nsec).Before(since) {
				n++
			}
		}
	}
	return n, nil
}
