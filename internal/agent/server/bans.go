package server

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/netip"
	"os"
	"slices"
	"strconv"
	"strings"
	"time"

	"bulwarkcp/internal/agent/exec"
	"bulwarkcp/internal/agent/fsx"
	"bulwarkcp/internal/agent/logcount"
	"bulwarkcp/internal/agent/ops"
	"bulwarkcp/internal/agent/proto"
	"bulwarkcp/internal/clock"
	"bulwarkcp/internal/lazyre"
	"bulwarkcp/internal/render"
)

const (
	sshJail      = "sshd"
	panelJail    = "bulwarkcp-panel"
	probesJail   = "bulwarkcp-probes"
	fail2banMain = "/etc/fail2ban/jail.d/zz-bulwarkcp.local"
	// fail2banProbes is also the memory of whether the owner wants this.
	fail2banProbes  = "/etc/fail2ban/jail.d/zz-bulwarkcp-probes.local"
	fail2banProgram = "/usr/bin/fail2ban-client"
	fail2banOwn     = "/etc/fail2ban/jail.d/zzz-bulwarkcp-own.local" // read after the main one
)

// fail2banFiles are read after those of the package. Like CrowdSec, fail2ban only believes what the root part of sshd wrote to the
// journal itself: every local user can write to syslog under the name of sshd and so get any address blocked. The other two jails know
// their lines by the unit, which journald records itself. They close only the ports of websites, and never for
// long: people who mistype the password of the panel can still reach the server over SSH, and many people can share one address.
func fail2banFiles(probes bool) map[string]string {
	filter := func(line, unit, more string) string {
		return "# Managed by BulwarkCP\n[Definition]\nfailregex = " + line + "\njournalmatch = _SYSTEMD_UNIT=" + unit + more + "\n"
	}
	jail := func(name string, on bool, tries int) string {
		return fmt.Sprintf("\n[%s]\nenabled = %t\nbackend = systemd\nfilter = %[1]s\nmaxretry = %[3]d\nport = 80,443,844\nprotocol = tcp,udp\nbanaction = nftables[type=multiport]\nbantime = 30m\nbantime.increment = false\n", name, on, tries)
	}
	return map[string]string{
		"/etc/fail2ban/filter.d/" + panelJail + ".conf":  filter(`^\s*\S+ [^\s:]+: time=\S+ level=INFO msg="sign-in failed" address=<ADDR>$`, "bulwarkcp-api.service", ""),
		"/etc/fail2ban/filter.d/" + probesJail + ".conf": filter(`^\s*\S+ `+render.ProbeTag+`[^\s:]*: <ADDR>$`, "nginx.service", " SYSLOG_IDENTIFIER="+render.ProbeTag),
		fail2banProbes: "# Managed by BulwarkCP" + jail(probesJail, probes, 5),
		fail2banMain: `# Managed by BulwarkCP
[DEFAULT]
ignoreip = 127.0.0.0/8 ::1
banaction = nftables[type=allports]
bantime = 1h
bantime.increment = true
bantime.maxtime = 1w
findtime = 10m
maxretry = 5

[sshd]
enabled = true
backend = systemd
journalmatch = ` + strings.Join(logcount.SSHEntries, " ") + "\n" + jail(panelJail, true, 10),
	}
}

// trustOwnAddresses writes a file that keeps a ban tool from blocking the server itself: a site that fails to sign in to the public address of
// its own server does so from that address.
func trustOwnAddresses(path, text string) (changed bool, err error) {
	var tx fsx.Txn
	if changed, err = tx.Write(path, []byte(text), 0o644, 0); err != nil {
		return false, fmt.Errorf("keep this server from being blocked: %w", errors.Join(err, tx.Rollback()))
	}
	tx.Commit()
	return changed, nil
}

// fail2banTrust: ignoreself= is no help, because it knows only the addresses that the hostname stands for.
func fail2banTrust(own []netip.Addr) string {
	return "# Managed by BulwarkCP: the addresses of this server\n[DEFAULT]\nignoreip = 127.0.0.0/8 ::1" + joinAddresses(own, " ", "") + "\n"
}

func finishFail2ban(ctx context.Context) (changed bool, err error) {
	own, err := ownAddresses(ctx)
	if err != nil {
		return false, err
	}
	if changed, err = trustOwnAddresses(fail2banOwn, fail2banTrust(own)); err != nil {
		return changed, err
	}
	if err := reportProbes(ctx, wantsProbes()); err != nil { // no reason to take back the files that make fail2ban safe
		fmt.Fprintf(os.Stderr, "nginx does not report who searches for holes: %v\n", err)
	}
	return changed, nil
}

// wantsProbes is true until somebody switches it off.
func wantsProbes() bool {
	text, err := os.ReadFile(fail2banProbes)
	return err != nil || !strings.Contains(string(text), "enabled = false")
}

// reportProbes makes nginx tell the journal who searches for holes. Without a reader it stays silent.
func reportProbes(ctx context.Context, on bool) (err error) {
	if on == exists(render.ProbesPath) {
		return nil
	}
	unlock, err := lockNginxFile(ctx)
	if err != nil {
		return err
	}
	defer unlock()
	var tx fsx.Txn
	if on {
		_, err = tx.Write(render.ProbesPath, []byte(render.ProbesInclude), 0o644, 0)
	} else {
		_, err = tx.Remove(render.ProbesPath)
	}
	if err == nil {
		err = activateNginx(ctx, false)
	}
	if err != nil {
		return errors.Join(err, tx.Rollback())
	}
	tx.Commit()
	return nil
}

// BanProbes says whether addresses that search websites for holes get blocked.
func (a *Agent) BanProbes(ctx context.Context, in ops.BanProbesIn) (out ops.BanProbesOut, err error) {
	unlock, err := a.locks.lock(ctx, "component:fail2ban") // nginx has a lock of its own, see reportProbes
	if err != nil {
		return out, err
	}
	defer unlock()
	if !exists(fail2banMain) {
		return out, proto.Errorf("not_installed", "fail2ban is not installed")
	}
	var tx fsx.Txn
	if _, err := writeFiles(&tx, fail2banFiles(in.Enabled)); err != nil {
		return out, errors.Join(err, tx.Rollback())
	}
	if err := reportProbes(ctx, in.Enabled); err != nil {
		return out, errors.Join(err, tx.Rollback())
	}
	tx.Commit()
	return out, systemctl(ctx, "try-restart", "fail2ban.service")
}

type banTool struct {
	name, program, unit string
	list                func(context.Context) ([]ops.Ban, error)
	recent              func(ctx context.Context, since time.Time) (int, error)
	remove              func(ctx context.Context, address string) error
}

var banTools = []banTool{
	{"fail2ban", "/usr/bin/fail2ban-client", "fail2ban.service", fail2banBans, fail2banRecent, func(ctx context.Context, address string) error {
		_, err := exec.Host(ctx, exec.Cmd{Bin: exec.Fail2banClient, Args: []string{"unban", address}})
		return err
	}},
	{"crowdsec", "/usr/bin/crowdsec", "crowdsec.service", crowdsecBans, crowdsecRecent, func(ctx context.Context, address string) error {
		_, err := exec.Host(ctx, exec.Cmd{Bin: exec.Cscli, Args: []string{"decisions", "delete", "--ip", address}})
		return err
	}},
}

func runningBanTools(ctx context.Context) (tools []banTool, err error) {
	for _, tool := range banTools {
		if !exists(tool.program) {
			continue
		}
		state, err := unitProperties(ctx, tool.unit, "ActiveState")
		if err != nil {
			return nil, err
		}
		if state["ActiveState"] == "active" {
			tools = append(tools, tool)
		}
	}
	return tools, nil
}

const maxBans = 1000

func (a *Agent) BanList(ctx context.Context, in ops.BanListIn) (out ops.BanListOut, err error) {
	out.Tools, out.Bans = []string{}, []ops.Ban{}
	tools, err := runningBanTools(ctx)
	if err != nil {
		return out, err
	}
	for _, tool := range tools {
		bans, err := tool.list(ctx)
		if err != nil {
			return out, fmt.Errorf("%s: %w", tool.name, err)
		}
		recent, err := tool.recent(ctx, time.Unix(in.Since, 0))
		if err != nil {
			return out, fmt.Errorf("%s: %w", tool.name, err)
		}
		out.Tools, out.Bans, out.Recent = append(out.Tools, tool.name), append(out.Bans, bans...), out.Recent+recent
	}
	out.Probes = slices.Contains(out.Tools, "fail2ban") && exists(fail2banProbes) && wantsProbes()
	slices.SortStableFunc(out.Bans, func(a, b ops.Ban) int { return cmp.Compare(b.Since, a.Since) })
	out.Total = len(out.Bans)
	out.Bans = out.Bans[:min(len(out.Bans), maxBans)]
	return out, nil
}

func (a *Agent) BanRemove(ctx context.Context, in ops.BanRemoveIn) (out ops.BanRemoveOut, err error) {
	tools, err := runningBanTools(ctx)
	for _, tool := range tools {
		err = errors.Join(err, tool.remove(ctx, in.Address))
	}
	return out, err
}

func fail2banBans(ctx context.Context) (bans []ops.Ban, err error) {
	jails := []string{sshJail}
	if exists(fail2banProbes) {
		if jails = append(jails, panelJail); wantsProbes() {
			jails = append(jails, probesJail)
		}
	}
	for _, jail := range jails {
		stdout := limitedBuffer{max: maxAnswer}
		if _, err := exec.Host(ctx, exec.Cmd{Bin: exec.Fail2banClient, Args: []string{"get", jail, "banip", "--with-time"}, Stdout: &stdout}); err != nil {
			if jail != sshJail { // somebody may have switched it off
				continue
			}
			return nil, err
		}
		bans = append(bans, parseFail2ban(jail, stdout.String())...)
	}
	return bans, nil
}

// 198.51.100.7 	2026-12-24 15:28:57 + 600 = 2026-12-24 15:38:57
var fail2banLine = lazyre.New(`(?m)^(\S+)\s+(\d{4}-\d\d-\d\d \d\d:\d\d:\d\d) \+ -?\d+ = (\d{4}-\d\d-\d\d \d\d:\d\d:\d\d)\s*$`)

func parseFail2ban(jail, text string) []ops.Ban {
	bans := []ops.Ban{}
	for _, m := range fail2banLine.FindAllStringSubmatch(text, -1) {
		since, err1 := time.ParseInLocation(time.DateTime, m[2], clock.Zone())
		until, err2 := time.ParseInLocation(time.DateTime, m[3], clock.Zone())
		if _, err := netip.ParseAddr(m[1]); errors.Join(err, err1, err2) == nil {
			bans = append(bans, ops.Ban{Address: m[1], Tool: "fail2ban", Reason: jail, Since: since.Unix(), Until: until.Unix()})
		}
	}
	return bans
}

// fail2banRecent reads fail2ban's own log, because its counters start again with each restart. It is rotated every week.
func fail2banRecent(_ context.Context, since time.Time) (count int, err error) {
	for _, name := range []string{"fail2ban.log.1", "fail2ban.log"} {
		text, err := tail("/var/log", name)
		if err != nil {
			return 0, err
		}
		count += countBans(text, since)
	}
	return count, nil
}

func countBans(log string, since time.Time) (count int) {
	for line := range strings.Lines(log) {
		if len(line) < len(time.DateTime) || !strings.Contains(line, "fail2ban.actions") || !strings.Contains(line, "] Ban ") {
			continue
		}
		if at, err := time.ParseInLocation(time.DateTime, line[:len(time.DateTime)], clock.Zone()); err == nil && !at.Before(since) {
			count++
		}
	}
	return count
}

// crowdsecAlert is a part of what cscli prints. Without entries it prints null.
type crowdsecAlert struct {
	CreatedAt time.Time `json:"created_at"`
	Decisions []struct {
		Value    string `json:"value"`
		Scope    string `json:"scope"`
		Scenario string `json:"scenario"`
		Duration string `json:"duration"` // what is left
		Type     string `json:"type"`
	} `json:"decisions"`
}

// maxAlerts and maxAnswer keep an attack from many addresses from filling the agent's memory.
const (
	maxAlerts = 5000
	maxAnswer = 32 << 20
)

func crowdsecAlerts(ctx context.Context, args ...string) (alerts []crowdsecAlert, err error) {
	stdout := limitedBuffer{max: maxAnswer}
	if _, err := exec.Host(ctx, exec.Cmd{Bin: exec.Cscli, Args: append(args, "--limit", strconv.Itoa(maxAlerts), "--output", "json"), Stdout: &stdout}); err != nil {
		return nil, err
	}
	return alerts, json.Unmarshal(stdout.Bytes(), &alerts)
}

// crowdsecBans leaves out the shared lists, which cscli only shows on request: tens of thousands of addresses that never came here.
func crowdsecBans(ctx context.Context) ([]ops.Ban, error) {
	alerts, err := crowdsecAlerts(ctx, "decisions", "list")
	return bansOf(alerts, time.Now()), err
}

func bansOf(alerts []crowdsecAlert, now time.Time) []ops.Ban {
	bans := []ops.Ban{}
	for _, alert := range alerts {
		for _, d := range alert.Decisions {
			left, err := time.ParseDuration(d.Duration)
			if err != nil || left <= 0 || d.Type != "ban" || !strings.EqualFold(d.Scope, "ip") {
				continue
			}
			bans = append(bans, ops.Ban{Address: d.Value, Tool: "crowdsec", Reason: d.Scenario, Since: alert.CreatedAt.Unix(), Until: now.Add(left).Unix()})
		}
	}
	return bans
}

func crowdsecRecent(ctx context.Context, since time.Time) (int, error) {
	hours := max(1, int(time.Since(since).Hours()+0.5))
	alerts, err := crowdsecAlerts(ctx, "alerts", "list", "--since", fmt.Sprintf("%dh", hours))
	return len(alerts), err
}

// setupFail2ban brings the settings of a fail2ban that the panel installed up to date after an upgrade.
func setupFail2ban(ctx context.Context) error {
	if !exists(fail2banMain) {
		return nil
	}
	var tx fsx.Txn
	changed, err := writeFiles(&tx, fail2banFiles(wantsProbes()))
	if err != nil {
		return errors.Join(err, tx.Rollback())
	}
	tx.Commit()
	if err := reportProbes(ctx, wantsProbes() && exists(fail2banProgram)); err != nil {
		fmt.Fprintf(os.Stderr, "nginx does not report who searches for holes: %v\n", err)
	}
	if !changed {
		return nil
	}
	if err := systemctl(ctx, "try-restart", "fail2ban.service"); err != nil {
		fmt.Fprintf(os.Stderr, "fail2ban did not start with its new settings: %v\n", err)
	}
	return nil
}
