package server

import (
	"bytes"
	"context"
	"errors"
	"io"
	"os"
	"slices"
	"strconv"
	"strings"

	"bulwarkcp/internal/agent/exec"
	"bulwarkcp/internal/agent/ops"
	"bulwarkcp/internal/agent/proto"
	"bulwarkcp/internal/render"
)

func (a *Agent) SiteUsage(ctx context.Context, in ops.SiteUsageIn) (out ops.SiteUsageOut, err error) {
	site, err := readSite(in.Name)
	if err != nil {
		return out, err
	}
	units := []string{render.SliceUnit(site.Name)}
	if site.Kind == "php" || site.Kind == "app" {
		units = append(units, render.ProcessUnit(site))
	}
	if site.MemcachedMB > 0 {
		units = append(units, render.MemcachedUnit(site.Name))
	}
	if site.RedisMB > 0 {
		units = append(units, render.RedisUnit(site.Name))
	}
	units = append(units, workerUnits(site)...)
	args := append([]string{"show", "--property=Id,LoadState,ActiveState,SubState,MemoryCurrent", "--"}, units...)
	text, err := exec.Run(ctx, exec.Cmd{Bin: exec.Systemctl, Args: args})
	if err != nil {
		return out, err
	}
	out.Units = parseUnits(text)
	if site.Kind != "php" || site.Suspended {
		return out, nil
	}
	states, err := unitStates(ctx, render.PHPSocketUnit(site))
	for i, u := range out.Units {
		// PHP that waits for a request has no process, but the site is up.
		if u.Name+".service" == render.ProcessUnit(site) && u.Active == "inactive" && states[render.PHPSocketUnit(site)].active {
			out.Units[i].Active, out.Units[i].Sub = "active", "idle"
		}
	}
	return out, err
}

func (a *Agent) SiteDisk(ctx context.Context, in ops.SiteDiskIn) (out ops.SiteDiskOut, err error) {
	if _, err := siteUserOf(in.Name); err != nil {
		return out, err
	}
	folder := render.SitesDir + in.Name
	out.Bytes, err = diskUsage(ctx, folder)
	if errors.As(err, new(*strconv.NumError)) { // du has printed no size
		return out, proto.Errorf("not_found", "there is no folder %s", folder)
	}
	return out, err
}

const (
	siteLogBytes = 512 << 10
	siteLogLine  = 4 << 10
)

func (a *Agent) SiteLogs(ctx context.Context, in ops.SiteLogsIn) (out ops.SiteLogsOut, err error) {
	if _, err := siteUserOf(in.Name); err != nil {
		return out, err
	}
	if in.Search != "" || in.Status != "" || in.Until > 0 {
		return a.searchSiteLogs(ctx, in)
	}
	var text string
	switch in.Log {
	case "access", "error":
		text, err = tail(render.SitesDir+in.Name+"/logs", in.Log+".log")
	case "app":
		text, err = journal(ctx, in, logUnits(in.Name)...)
	case "cron":
		text, err = journal(ctx, in, "bulwarkcp-cron-"+in.Name+"-*")
	}
	out.Lines = siteLogLines(text, in.Lines)
	return out, err
}

func journal(ctx context.Context, in ops.SiteLogsIn, units ...string) (string, error) {
	args := []string{"--no-pager", "--quiet", "--output=short-iso", "--lines=" + strconv.Itoa(in.Lines), "--since=@" + strconv.FormatInt(in.Since, 10)}
	for _, u := range units {
		args = append(args, "--unit="+u)
	}
	text, err := exec.Run(ctx, exec.Cmd{Bin: exec.Journalctl, Args: args, OKExit: map[int]bool{1: true}})
	if strings.HasPrefix(text, "Failed to add filter for units:") { // no unit of the pattern has written anything yet
		text = ""
	}
	return text, err
}

// tail reads the end of a file. The folder belongs to root, so the site can't plant a link in it.
func tail(dir, name string) (string, error) {
	root, err := os.OpenRoot(dir)
	if err != nil {
		return "", err
	}
	defer root.Close()
	f, err := openLog(root, name)
	if err != nil || f == nil {
		return "", err
	}
	defer f.Close()
	start := max(0, f.size-siteLogBytes)
	data, err := io.ReadAll(io.NewSectionReader(f, start, siteLogBytes))
	if err != nil {
		return "", err
	}
	if start > 0 { // the first line is cut
		_, data, _ = bytes.Cut(data, []byte("\n"))
	}
	return string(data), nil
}

// siteLogLines bounds the answer: JSON may need several bytes for one, and a message has a fixed maximum size.
func siteLogLines(text string, count int) []string {
	text = strings.TrimRight(text, "\n")
	if text == "" {
		return []string{}
	}
	lines := strings.Split(text, "\n")
	if len(lines) > count {
		lines = lines[len(lines)-count:]
	}
	out, budget := []string{}, siteLogBytes/4
	for _, line := range slices.Backward(lines) {
		if len(line) > siteLogLine {
			line = line[:siteLogLine] + "…"
		}
		if budget -= len(line); budget < 0 {
			break
		}
		out = append(out, strings.ToValidUTF8(line, "?"))
	}
	slices.Reverse(out)
	return out
}
