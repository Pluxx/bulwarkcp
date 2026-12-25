package server

import (
	"bytes"
	"context"
	"errors"
	"io"
	"io/fs"
	"os"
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
	out.Bytes, err = folderSize(ctx, render.SitesDir+in.Name)
	return out, err
}

func folderSize(ctx context.Context, folder string) (int64, error) {
	var total bytes.Buffer
	_, err := exec.Run(ctx, exec.Cmd{
		Bin: exec.Du, Args: []string{"--summarize", "--one-file-system", "--no-dereference", "--block-size=1", "--", folder},
		Stdout: &total, OKExit: map[int]bool{1: true}, // files that vanish while it counts
	})
	if err != nil {
		return 0, err
	}
	size, _, _ := strings.Cut(total.String(), "\t")
	bytes, err := strconv.ParseInt(size, 10, 64)
	if err != nil {
		return 0, proto.Errorf("not_found", "there is no folder %s", folder)
	}
	return bytes, nil
}

const (
	siteLogBytes = 512 << 10
	siteLogLine  = 4 << 10
)

func (a *Agent) SiteLogs(ctx context.Context, in ops.SiteLogsIn) (out ops.SiteLogsOut, err error) {
	if _, err := siteUserOf(in.Name); err != nil {
		return out, err
	}
	var text string
	switch in.Log {
	case "access", "error":
		text, err = tail(render.SitesDir+in.Name+"/logs", in.Log+".log")
	case "app":
		text, err = journal(ctx, in, siteUnits(in.Name)...)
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
	f, err := root.Open(name)
	if errors.Is(err, fs.ErrNotExist) {
		return "", nil
	}
	if err != nil {
		return "", err
	}
	defer f.Close()
	st, err := f.Stat()
	if err != nil {
		return "", err
	}
	start := max(0, st.Size()-siteLogBytes)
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
	for i := len(lines) - 1; i >= 0; i-- {
		line := lines[i]
		if len(line) > siteLogLine {
			line = line[:siteLogLine] + "…"
		}
		if budget -= len(line); budget < 0 {
			break
		}
		out = append(out, strings.ToValidUTF8(line, "?"))
	}
	for i, j := 0, len(out)-1; i < j; i, j = i+1, j-1 {
		out[i], out[j] = out[j], out[i]
	}
	return out
}
