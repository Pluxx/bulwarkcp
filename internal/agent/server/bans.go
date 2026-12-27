package server

import (
	"bytes"
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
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
	"bulwarkcp/internal/clock"
	"bulwarkcp/internal/lazyre"
)

const (
	fail2banJail = "sshd"
	fail2banMain = "/etc/fail2ban/jail.d/zz-bulwarkcp.local"
	fail2banOwn  = "/etc/fail2ban/jail.d/zzz-bulwarkcp-own.local" // read after the main one
)

// fail2banFiles are read after those of the package. Like CrowdSec, fail2ban only believes what the root part of sshd wrote to the
// journal itself: every local user can write to syslog under the name of sshd and so get any address blocked.
func fail2banFiles() map[string]string {
	return map[string]string{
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
journalmatch = ` + strings.Join(logcount.SSHEntries, " ") + `
`,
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
	return trustOwnAddresses(fail2banOwn, fail2banTrust(own))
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

func fail2banBans(ctx context.Context) ([]ops.Ban, error) {
	stdout := cappedBuffer{limit: maxAnswer}
	_, err := exec.Host(ctx, exec.Cmd{Bin: exec.Fail2banClient, Args: []string{"get", fail2banJail, "banip", "--with-time"}, Stdout: &stdout})
	return parseFail2ban(stdout.String()), err
}

// 198.51.100.7 	2026-12-24 15:28:57 + 600 = 2026-12-24 15:38:57
var fail2banLine = lazyre.New(`(?m)^(\S+)\s+(\d{4}-\d\d-\d\d \d\d:\d\d:\d\d) \+ -?\d+ = (\d{4}-\d\d-\d\d \d\d:\d\d:\d\d)\s*$`)

func parseFail2ban(text string) []ops.Ban {
	bans := []ops.Ban{}
	for _, m := range fail2banLine.FindAllStringSubmatch(text, -1) {
		since, err1 := time.ParseInLocation(time.DateTime, m[2], clock.Zone())
		until, err2 := time.ParseInLocation(time.DateTime, m[3], clock.Zone())
		if _, err := netip.ParseAddr(m[1]); errors.Join(err, err1, err2) == nil {
			bans = append(bans, ops.Ban{Address: m[1], Tool: "fail2ban", Reason: fail2banJail, Since: since.Unix(), Until: until.Unix()})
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

type cappedBuffer struct {
	bytes.Buffer
	limit int
}

func (b *cappedBuffer) Write(p []byte) (int, error) {
	if b.Len()+len(p) > b.limit {
		return 0, errors.New("the answer is too long")
	}
	return b.Buffer.Write(p)
}

func crowdsecAlerts(ctx context.Context, args ...string) (alerts []crowdsecAlert, err error) {
	stdout := cappedBuffer{limit: maxAnswer}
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
	for path, text := range fail2banFiles() {
		old, err := os.ReadFile(path)
		if errors.Is(err, fs.ErrNotExist) || err == nil && string(old) == text {
			return nil
		}
		if err != nil {
			return err
		}
	}
	var tx fsx.Txn
	if _, err := writeFiles(&tx, fail2banFiles()); err != nil {
		return errors.Join(err, tx.Rollback())
	}
	tx.Commit()
	if err := systemctl(ctx, "try-restart", "fail2ban.service"); err != nil {
		fmt.Fprintf(os.Stderr, "fail2ban did not start with its new settings: %v\n", err)
	}
	return nil
}
