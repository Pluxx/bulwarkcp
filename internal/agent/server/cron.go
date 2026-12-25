package server

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"regexp"
	"strconv"
	"strings"
	"time"

	"golang.org/x/sys/unix"

	"bulwarkcp/internal/agent/exec"
	"bulwarkcp/internal/agent/fsx"
	"bulwarkcp/internal/agent/ops"
	"bulwarkcp/internal/agent/proto"
	"bulwarkcp/internal/agent/siteops"
)

const unitDir = "/etc/systemd/system/"

var nextElapse = regexp.MustCompile(`next_elapse=(@\d+)`)

type executableIn struct {
	Path string `json:"path"`
}

func init() {
	fileOps["executable"] = fileOp(func(_ context.Context, root *os.Root, in executableIn) (struct{}, error) {
		return struct{}{}, siteops.CheckExecutable(root, in.Path)
	})
}

func (a *Agent) CronApply(ctx context.Context, in ops.CronApplyIn) (out ops.CronApplyOut, err error) {
	if _, err := siteUserOf(in.Site); err != nil {
		return out, err
	}
	unlock, err := a.locks.lock(ctx, "site:"+in.Site)
	if err != nil {
		return out, err
	}
	defer unlock()
	if err := checkSchedule(ctx, in.Schedule); err != nil {
		return out, err
	}
	command, inApp, err := siteops.ResolveCommand(in.Site, lastPHPVersion(in.Site), in.Command)
	if err != nil {
		return out, err
	}
	if inApp {
		name := strings.TrimPrefix(command[0], siteops.AppDir(in.Site)+"/")
		if _, err := asSite[struct{}](ctx, in.Site, "executable", executableIn{name}); err != nil {
			return out, err
		}
	}
	unit := siteops.CronUnit{
		Site: in.Site, ID: in.ID, Schedule: in.Schedule, Command: command, Path: siteops.SearchPath(), Timeout: in.TimeoutS,
	}
	suspended, err := isSuspended(in.Site)
	if err != nil {
		return out, err
	}
	if err := ensureJobHome(in.Site); err != nil {
		return out, err
	}
	return out, applyCron(ctx, unit, in.Enabled && !suspended)
}

// checkSchedule asks systemd, which knows the whole syntax. A schedule in the past never runs and is refused.
func checkSchedule(ctx context.Context, schedule string) error {
	text, err := exec.Run(ctx, exec.Cmd{Bin: exec.SystemdAnalyze, Args: []string{"calendar", "--", schedule}})
	var failed *exec.Error
	if errors.As(err, &failed) {
		return proto.Errorf("invalid", "not a schedule that systemd understands: %s", schedule)
	}
	if err != nil {
		return err
	}
	return checkElapse(text, schedule)
}

// normalizedTime finds the seconds in systemd's full form of a schedule, such as "Mon *-*-* 08:00:00 Europe/Berlin".
var normalizedTime = regexp.MustCompile(`(?m)^\s*Normalized form:.* [^\s:]+:[^\s:]+:(\S+)`)

// checkElapse reads the answer of systemd-analyze. One fixed second means at least a minute between two runs.
func checkElapse(text, schedule string) error {
	if strings.Contains(text, "Next elapse: never") {
		return proto.Errorf("invalid", "this schedule never runs: %s", schedule)
	}
	m := normalizedTime.FindStringSubmatch(text)
	if m == nil {
		return fmt.Errorf("systemd-analyze gave an unknown answer for %q", schedule)
	}
	if strings.Trim(m[1], "0123456789") != "" {
		return proto.Errorf("invalid", "a command can run once a minute at most: %s", schedule)
	}
	return nil
}

// ensureJobHome is for sites from before the folder existed.
func ensureJobHome(site string) error {
	account, err := lookupSite(site)
	if err != nil {
		return err
	}
	return ensureFolder(siteops.HomeDir(site), 0o700, account.uid, account.gid)
}

// applyCron keeps the units from other users: a command may hold a password.
func applyCron(ctx context.Context, unit siteops.CronUnit, enabled bool) (err error) {
	service, timer, err := unit.Render()
	if err != nil {
		return err
	}
	var tx fsx.Txn
	defer func() {
		if err != nil && tx.Dirty {
			undo, cancel := context.WithTimeout(context.WithoutCancel(ctx), 30*time.Second)
			defer cancel()
			err = errors.Join(err, tx.Rollback(), systemctl(undo, "daemon-reload"))
		}
	}()
	if _, err := tx.Write(unitDir+unit.Name()+".service", service, 0o600, 0); err != nil {
		return err
	}
	if _, err := tx.Write(unitDir+unit.Name()+".timer", timer, 0o600, 0); err != nil {
		return err
	}
	if tx.Dirty {
		if err := systemctl(ctx, "daemon-reload"); err != nil {
			return err
		}
	}
	for _, name := range []string{unit.Name() + ".service", unit.Name() + ".timer"} {
		state, err := unitProperties(ctx, name, "LoadState")
		if err != nil {
			return err
		}
		if state["LoadState"] != "loaded" {
			return fmt.Errorf("systemd refuses %s: %s", name, state["LoadState"])
		}
	}
	name := unit.Name() + ".timer"
	if !enabled {
		err = systemctl(ctx, "disable", "--now", name)
	} else if err = systemctl(ctx, "enable", name); err == nil {
		start := "start"
		if tx.Dirty {
			start = "restart" // a running timer keeps its old schedule
		}
		err = systemctl(ctx, start, name)
	}
	if err != nil {
		return err
	}
	tx.Commit()
	return nil
}

func (a *Agent) CronDelete(ctx context.Context, in ops.CronDeleteIn) (out ops.CronDeleteOut, err error) {
	name := siteops.CronUnit{Site: in.Site, ID: in.ID}.Name()
	if !cronExists(name) {
		return out, nil
	}
	unlock, err := a.locks.lock(ctx, "site:"+in.Site)
	if err != nil {
		return out, err
	}
	defer unlock()
	if err := systemctl(ctx, "disable", "--now", name+".timer"); err != nil {
		return out, err
	}
	if err := systemctl(ctx, "stop", name+".service"); err != nil {
		return out, err
	}
	var tx fsx.Txn
	defer func() { err = errors.Join(err, tx.Rollback()) }()
	for _, suffix := range []string{".timer", ".service"} {
		if _, err := tx.Remove(unitDir + name + suffix); err != nil {
			return out, err
		}
	}
	tx.Commit()
	_ = systemctl(ctx, "reset-failed", name+".service") // fails when there is nothing to reset
	return out, systemctl(ctx, "daemon-reload")
}

func cronExists(name string) bool {
	for _, suffix := range []string{".service", ".timer"} {
		if _, err := os.Lstat(unitDir + name + suffix); err == nil {
			return true
		}
	}
	return false
}

func (a *Agent) CronRun(ctx context.Context, in ops.CronRunIn) (out ops.CronRunOut, err error) {
	name := siteops.CronUnit{Site: in.Site, ID: in.ID}.Name()
	if !cronExists(name) {
		return out, proto.Errorf("not_found", "there is no scheduled command %d", in.ID)
	}
	unlock, err := a.locks.lock(ctx, "site:"+in.Site)
	if err != nil {
		return out, err
	}
	defer unlock()
	if err := notSuspended(in.Site); err != nil {
		return out, err
	}
	state, err := unitProperties(ctx, name+".service", "ActiveState")
	if err != nil {
		return out, err
	}
	if state["ActiveState"] == "activating" {
		return out, proto.Errorf("conflict", "the command is running already")
	}
	return out, systemctl(ctx, "start", "--no-block", name+".service")
}

func (a *Agent) CronStatus(ctx context.Context, in ops.CronStatusIn) (out ops.CronStatusOut, err error) {
	name := siteops.CronUnit{Site: in.Site, ID: in.ID}.Name()
	if !cronExists(name) {
		return out, proto.Errorf("not_found", "there is no scheduled command %d", in.ID)
	}
	timer, err := unitProperties(ctx, name+".timer", "ActiveState", "TimersCalendar")
	if err != nil {
		return out, err
	}
	service, err := unitProperties(ctx, name+".service", "ActiveState", "Result", "ExecMainCode", "ExecMainStatus", "ExecMainStartTimestamp")
	if err != nil {
		return out, err
	}
	if timer["ActiveState"] == "active" {
		if m := nextElapse.FindStringSubmatch(timer["TimersCalendar"]); m != nil {
			out.NextRun = unixTime(m[1])
		}
	}
	out.LastRun = unixTime(service["ExecMainStartTimestamp"])
	if service["ActiveState"] == "activating" {
		out.Result = "running"
		return out, nil
	}
	if out.LastRun == "" {
		err = lastRunFromJournal(ctx, name+".service", &out)
		return out, err
	}
	out.Result = service["Result"]
	out.ExitCode, _ = strconv.Atoi(service["ExecMainStatus"])
	if service["ExecMainCode"] != "1" { // not CLD_EXITED: ended by a signal
		out.ExitCode += 128
	}
	return out, nil
}

// Messages systemd writes about a unit, see systemd.journal-fields(7) and sd-messages(3).
const (
	messageStarting = "7d4958e842da4a758f6c1cdc7b36dcc5"
	messageExited   = "98e322203f7a4ed290d09fe03c09fe15"
	messageSuccess  = "7ad2d189f7e94e70a38c781354912448"
	messageFailed   = "d9b373ed55a64feb8242e02dbe79a49c"
)

// lastRunFromJournal helps when systemd has forgotten a unit: after a reboot, or when its timer is off.
func lastRunFromJournal(ctx context.Context, unit string, out *ops.CronStatusOut) error {
	args := []string{"--quiet", "--reverse", "--lines=10", "--output=json", "--output-fields=MESSAGE_ID,EXIT_STATUS,UNIT_RESULT"}
	// _PID=1 cannot be forged: a site's own process could write the other fields.
	args = append(args, "_PID=1", "UNIT="+unit)
	for _, id := range []string{messageStarting, messageExited, messageSuccess, messageFailed} {
		args = append(args, "MESSAGE_ID="+id)
	}
	text, err := exec.Run(ctx, exec.Cmd{Bin: exec.Journalctl, Args: args, OKExit: map[int]bool{1: true}}) // 1: nothing found
	if err != nil {
		return err
	}
	return readLastRun(text, out)
}

// readLastRun takes journal entries, newest first, and stops at the start of the last run.
func readLastRun(text string, out *ops.CronStatusOut) error {
	for line := range strings.Lines(text) {
		var entry struct {
			ID     string `json:"MESSAGE_ID"`
			Status string `json:"EXIT_STATUS"`
			Result string `json:"UNIT_RESULT"`
			Time   string `json:"__REALTIME_TIMESTAMP"`
		}
		if err := json.Unmarshal([]byte(line), &entry); err != nil {
			return fmt.Errorf("read the journal: %w", err)
		}
		switch entry.ID {
		case messageSuccess:
			out.Result = "success"
		case messageFailed:
			out.Result = entry.Result
		case messageExited:
			if status, err := strconv.Atoi(entry.Status); err == nil {
				out.ExitCode = status
			} else { // a signal such as TERM
				out.ExitCode = 128 + int(unix.SignalNum("SIG"+entry.Status))
			}
		case messageStarting:
			out.LastRun = unixTime(strings.TrimSuffix(entry.Time, entry.Time[max(0, len(entry.Time)-6):])) // microseconds
			return nil
		}
	}
	return nil
}

func systemctl(ctx context.Context, args ...string) error {
	_, err := exec.Run(ctx, exec.Cmd{Bin: exec.Systemctl, Args: append([]string{"--quiet", "--no-ask-password"}, args...)})
	return err
}

func unitProperties(ctx context.Context, unit string, names ...string) (map[string]string, error) {
	text, err := exec.Run(ctx, exec.Cmd{
		Bin: exec.Systemctl, Args: []string{"show", "--timestamp=unix", "--property=" + strings.Join(names, ","), "--", unit},
	})
	if err != nil {
		return nil, err
	}
	out := map[string]string{}
	for line := range strings.Lines(text) {
		if key, value, ok := strings.Cut(strings.TrimSpace(line), "="); ok {
			out[key] = value
		}
	}
	return out, nil
}

// unixTime turns "@1735000000" into RFC 3339, anything else into "".
func unixTime(s string) string {
	seconds, err := strconv.ParseInt(strings.TrimPrefix(s, "@"), 10, 64)
	if err != nil || seconds <= 0 {
		return ""
	}
	return time.Unix(seconds, 0).UTC().Format(time.RFC3339)
}
