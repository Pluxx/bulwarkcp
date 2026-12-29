package server

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"strconv"
	"strings"
	"time"

	"golang.org/x/sys/unix"

	"bulwarkcp/internal/agent/exec"
	"bulwarkcp/internal/agent/fsx"
	"bulwarkcp/internal/agent/ops"
	"bulwarkcp/internal/agent/proto"
	"bulwarkcp/internal/agent/siteops"
	"bulwarkcp/internal/lazyre"
)

const (
	unitDir = "/etc/systemd/system/"
	// stampDir is where systemd notes when a timer with Persistent= last ran.
	stampDir = "/var/lib/systemd/timers/"

	latestOnce = 366 * 24 * time.Hour
)

func stampPath(timer string) string { return stampDir + "stamp-" + timer }

var nextElapse = lazyre.New(`next_elapse=(@\d+)`)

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
	if err := checkTime(ctx, in, time.Now()); err != nil {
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
		Site: in.Site, ID: in.ID, Schedule: in.Schedule, OnceAt: in.OnceAt, CatchUp: in.CatchUp, Command: command, Path: siteops.SearchPath(), Timeout: in.TimeoutS,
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

// checkTime takes a single time that has passed, which then stays off: a site that comes back brings its finished commands along.
func checkTime(ctx context.Context, in ops.CronApplyIn, now time.Time) error {
	switch {
	case in.OnceAt > 0 && in.Schedule != "":
		return proto.Errorf("invalid", "a command runs either by a schedule or once")
	case in.OnceAt == 0:
		return checkSchedule(ctx, in.Schedule)
	case time.Unix(in.OnceAt, 0).After(now.Add(latestOnce)):
		return proto.Errorf("invalid", "the time is more than a year away")
	}
	return nil
}

// checkSchedule asks systemd, which knows the whole syntax. A schedule in the past never runs and is refused.
func checkSchedule(ctx context.Context, schedule string) error {
	text, err := exec.Run(ctx, exec.Cmd{Bin: exec.SystemdAnalyze, Args: []string{"calendar", "--", schedule}})
	if _, ok := errors.AsType[*exec.Error](err); ok {
		return proto.Errorf("invalid", "not a schedule that systemd understands: %s", schedule)
	}
	if err != nil {
		return err
	}
	return checkElapse(text, schedule)
}

// normalizedTime finds the seconds in systemd's full form of a schedule, such as "Mon *-*-* 08:00:00 Europe/Berlin".
var normalizedTime = lazyre.New(`(?m)^\s*Normalized form:.* [^\s:]+:[^\s:]+:(\S+)`)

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
	name := unit.Name() + ".timer"
	was, changed, err := timerNow(ctx, name, timer)
	if err != nil {
		return err
	}
	if passed := unit.OnceAt > 0 && unit.OnceAt <= time.Now().Unix(); passed && (changed || !was.active) {
		enabled = false // else systemd is about to run it, or has done so
	}
	anew := enabled && (changed || !was.active)
	var tx fsx.Txn
	defer func() {
		if err != nil {
			err = errors.Join(err, undoCron(ctx, &tx, name, was))
		}
	}()
	if was.loaded && (anew || !enabled) {
		if err := forgetTimer(ctx, &tx, name); err != nil {
			return err
		}
	}
	if err := writeCron(ctx, &tx, unit.Name(), service, timer); err != nil {
		return err
	}
	if enabled {
		if err := systemctl(ctx, "enable", "--now", name); err != nil {
			return err
		}
	}
	tx.Commit()
	return nil
}

func timerNow(ctx context.Context, name string, timer []byte) (was unitState, changed bool, err error) {
	old, err := os.ReadFile(unitDir + name)
	if errors.Is(err, fs.ErrNotExist) {
		return was, true, nil
	}
	if err != nil {
		return was, false, err
	}
	states, err := unitStates(ctx, name)
	return states[name], !bytes.Equal(old, timer), err
}

// forgetTimer switches a timer off, after which systemd no longer knows when it last ran. Otherwise it would make up at once for a
// run that only the new schedule, or the time it was off, says was missed.
func forgetTimer(ctx context.Context, tx *fsx.Txn, name string) error {
	tx.Dirty = true
	if err := systemctl(ctx, "disable", "--now", name); err != nil {
		return err
	}
	_, err := tx.Remove(stampPath(name))
	return err
}

func writeCron(ctx context.Context, tx *fsx.Txn, name string, service, timer []byte) error {
	newService, err := tx.Write(unitDir+name+".service", service, 0o600, 0)
	if err != nil {
		return err
	}
	newTimer, err := tx.Write(unitDir+name+".timer", timer, 0o600, 0)
	if err != nil {
		return err
	}
	if newService || newTimer {
		if err := systemctl(ctx, "daemon-reload"); err != nil {
			return err
		}
	}
	for _, unit := range []string{name + ".service", name + ".timer"} {
		state, err := unitProperties(ctx, unit, "LoadState")
		if err != nil {
			return err
		}
		if state["LoadState"] != "loaded" {
			return fmt.Errorf("systemd refuses %s: %s", unit, state["LoadState"])
		}
	}
	return nil
}

func undoCron(ctx context.Context, tx *fsx.Txn, name string, was unitState) error {
	if !tx.Dirty {
		return nil
	}
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 30*time.Second)
	defer cancel()
	err := errors.Join(tx.Rollback(), systemctl(ctx, "daemon-reload"))
	if was.enabled {
		err = errors.Join(err, systemctl(ctx, "enable", "--now", name))
	}
	return err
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
	for _, file := range []string{unitDir + name + ".timer", unitDir + name + ".service", stampPath(name + ".timer")} {
		if _, err := tx.Remove(file); err != nil {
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
	timer, err := unitProperties(ctx, name+".timer", "ActiveState", "SubState", "TimersCalendar")
	if err != nil {
		return out, err
	}
	service, err := unitProperties(ctx, name+".service", "ActiveState", "Result", "ExecMainCode", "ExecMainStatus", "ExecMainStartTimestamp")
	if err != nil {
		return out, err
	}
	if timer["ActiveState"] == "active" && timer["SubState"] != "elapsed" { // then it still names the last time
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
	out.Result, out.ExitCode = service["Result"], exitCode(service)
	return out, nil
}

func exitCode(service map[string]string) int {
	code, _ := strconv.Atoi(service["ExecMainStatus"])
	if service["ExecMainCode"] != "1" { // not CLD_EXITED: ended by a signal
		code += 128
	}
	return code
}

// CronStates asks systemd once for all commands, because many are asked every few minutes.
func (a *Agent) CronStates(ctx context.Context, in ops.CronStatesIn) (out ops.CronStatesOut, err error) {
	out.States = []ops.CronState{}
	units := map[string]ops.CronRef{}
	args := []string{"show", "--timestamp=unix", "--property=Id,ActiveState,Result,ExecMainCode,ExecMainStatus,ExecMainStartTimestamp", "--"}
	for _, c := range in.Commands {
		name := siteops.CronUnit{Site: c.Site, ID: c.ID}.Name()
		if !cronExists(name) {
			continue
		}
		units[name+".service"] = c
		args = append(args, name+".service")
	}
	if len(units) == 0 {
		return out, nil
	}
	text, err := exec.Run(ctx, exec.Cmd{Bin: exec.Systemctl, Args: args})
	if err != nil {
		return out, err
	}
	states, forgotten := readStates(text, units)
	for _, c := range forgotten {
		var last ops.CronStatusOut
		if err := lastRunFromJournal(ctx, siteops.CronUnit{Site: c.Site, ID: c.ID}.Name()+".service", &last); err != nil {
			return out, err
		}
		states = append(states, ops.CronState{ID: c.ID, Result: last.Result, ExitCode: last.ExitCode})
	}
	out.States = states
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
	return parseProperties(text), nil
}

func parseProperties(text string) map[string]string {
	out := map[string]string{}
	for line := range strings.Lines(text) {
		if key, value, ok := strings.Cut(strings.TrimSpace(line), "="); ok {
			out[key] = value
		}
	}
	return out
}

// unixTime turns "@1735000000" into RFC 3339, anything else into "".
func unixTime(s string) string {
	seconds, err := strconv.ParseInt(strings.TrimPrefix(s, "@"), 10, 64)
	if err != nil || seconds <= 0 {
		return ""
	}
	return time.Unix(seconds, 0).UTC().Format(time.RFC3339)
}

// readStates takes what systemctl shows of several units, separated by empty lines. forgotten are those that systemd no
// longer knows about, whose last run is asked for.
func readStates(text string, units map[string]ops.CronRef) (states []ops.CronState, forgotten []ops.CronRef) {
	states = []ops.CronState{}
	for block := range strings.SplitSeq(text, "\n\n") {
		service := parseProperties(block)
		c, ok := units[service["Id"]]
		if !ok {
			continue
		}
		state := ops.CronState{ID: c.ID}
		switch {
		case service["ActiveState"] == "activating": // still runs
		case unixTime(service["ExecMainStartTimestamp"]) != "":
			state.Result, state.ExitCode = service["Result"], exitCode(service)
		case c.History:
			forgotten = append(forgotten, c)
			continue
		}
		states = append(states, state)
	}
	return states, forgotten
}
