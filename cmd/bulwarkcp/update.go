package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"net"
	"net/http"
	"os/signal"
	"syscall"
	"time"

	"bulwarkcp/internal/agent/ops"
	"bulwarkcp/internal/agent/server"
	"bulwarkcp/internal/jobs"
	"bulwarkcp/internal/panelupdate"
	"bulwarkcp/internal/secrets"
	"bulwarkcp/internal/store"
)

const (
	updateTimeout = time.Hour
	apiSocket     = "/run/bulwarkcp-api/api.sock"
	// settle is how long the new version must stay up after its first answer.
	settle = 5 * time.Second
)

// internalCommands do without the panel. All but restore-panel are for BulwarkCP itself.
var internalCommands = map[string]func([]string) error{
	"update-run": updateRun, "update-step": updateStep,
	"copy-database": copyDatabase, "restore-panel": restorePanel, "restore-run": restoreRun, "restore-step": restoreStep,
}

func (p *panel) deps() *jobs.Deps {
	return &jobs.Deps{Store: p.st, Box: p.box, Agent: &ops.Client{Socket: agentSocket}}
}

func update(ctx context.Context, p *panel, args []string) error {
	f := flag.NewFlagSet("update", flag.ContinueOnError)
	check := f.Bool("check", false, "only show whether there is an update")
	if err := f.Parse(args); err != nil {
		return err
	}
	if f.NArg() > 0 {
		return fmt.Errorf("unexpected argument %q", f.Arg(0))
	}
	ctx = ops.WithActor(ctx, "command line")
	r, err := jobs.CheckPanelRelease(ctx, p.deps(), true)
	switch {
	case err != nil:
		return err
	case !r.Repository:
		return errors.New("this server has no BulwarkCP repository. Install a newer version from its file: apt install ./bulwarkcp_<version>_amd64.deb")
	case r.Problem != "":
		return errors.New(jobs.PanelIndexProblem(r.Problem))
	case r.Offered == "":
		fmt.Printf("BulwarkCP %s is up to date.\n", r.Installed)
		return nil
	}
	fmt.Printf("BulwarkCP %s is installed, %s is available.\n", r.Installed, r.Offered)
	if r.Security {
		fmt.Println("It closes security holes.")
	}
	if *check {
		return nil
	}
	if _, err := p.deps().Agent.PanelUpdate(ctx, ops.PanelUpdateIn{Version: r.Offered}); err != nil {
		return err
	}
	if err := errors.Join(p.audit(ctx, "update", r.Offered), p.st.Close()); err != nil { // the update may replace the database
		return err
	}
	return followUpdate(ctx, r.Offered)
}

var updateSteps = map[string]string{
	panelupdate.Prepare: "Downloading and backing up", panelupdate.Install: "Installing and checking",
	panelupdate.Rollback: "The new version doesn't work. Going back", panelupdate.Report: "Finishing",
}

func followUpdate(ctx context.Context, version string) error {
	shown := ""
	for {
		plan, err := panelupdate.Current()
		if err != nil {
			return err
		}
		if plan == nil {
			break
		}
		if plan.Step != shown {
			shown = plan.Step
			fmt.Println(updateSteps[shown] + " …")
		}
		select {
		case <-ctx.Done():
			return errors.New("the update takes long and goes on without this command. Its log: journalctl -u bulwarkcp-update")
		case <-time.After(500 * time.Millisecond):
		}
	}
	result, err := panelupdate.Last()
	if err != nil {
		return err
	}
	if result == nil || result.To != version {
		return errors.New("the update left no result. Its log: journalctl -u bulwarkcp-update")
	}
	switch result.Outcome {
	case panelupdate.Updated:
		fmt.Printf("BulwarkCP %s runs.\n", version)
		return nil
	case panelupdate.Broken:
		return fmt.Errorf("the update failed and could not be undone: %s", result.Reason)
	}
	return fmt.Errorf("the update failed, version %s still runs: %s", result.From, result.Reason)
}

func updateRun([]string) error {
	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()
	return server.RunPanelUpdate(ctx)
}

// updateStep does one thing for the updater as the panel's user. A number on the output is its answer.
func updateStep(args []string) error {
	if len(args) == 0 {
		return errors.New("no step")
	}
	box, err := secrets.Load(keyFile)
	if err != nil {
		return err
	}
	if err := becomePanelUser(); err != nil {
		return err
	}
	switch args[0] {
	case "restore":
		return store.Restore(panelupdate.Backup, databaseFile)
	case "clean":
		return store.Remove(panelupdate.Backup, panelupdate.Backup+".new")
	}
	st, err := store.Open(databaseFile)
	if err != nil {
		return err
	}
	defer st.Close()
	p := &panel{st: st, box: box}
	ctx := context.Background()
	switch {
	case args[0] == "backup":
		if err := st.Backup(ctx, panelupdate.Backup); err != nil {
			return err
		}
		return printSchema(ctx, st)
	case args[0] == "schema":
		return printSchema(ctx, st)
	case args[0] == "check" && len(args) == 2:
		return checkHealth(ctx, p, args[1])
	case args[0] == "check-agent" && len(args) == 2:
		return checkAgent(ctx, p, args[1])
	case args[0] == "report":
		return report(ctx, p)
	}
	return fmt.Errorf("unknown step %q", args[0])
}

func printSchema(ctx context.Context, st *store.Store) error {
	schema, err := st.Schema(ctx)
	if err == nil {
		fmt.Println(schema)
	}
	return err
}

func report(ctx context.Context, p *panel) error {
	result, err := panelupdate.Last()
	if err != nil || result == nil {
		return err
	}
	return jobs.ReportPanelUpdate(ctx, p.deps(), *result)
}

// checkHealth waits until all three programs work: the web interface answers, the agent has the version, and the worker
// has done a job.
func checkHealth(ctx context.Context, p *panel, version string) error {
	ctx, cancel := context.WithTimeout(ctx, panelupdate.HealthTimeout)
	defer cancel()
	ping, err := jobs.Enqueue(ctx, p.st.Queries, p.box, jobs.Spec{Kind: jobs.PingKind, Title: "Check the panel after its update", Actor: "system", Args: struct{}{}})
	if err != nil {
		return err
	}
	jobs.Wake()
	services := func(ctx context.Context) error { return errors.Join(webAnswers(ctx), agentRuns(ctx, p, version)) }
	all := func(ctx context.Context) error {
		return errors.Join(services(ctx), workerWorks(ctx, p.st, ping))
	}
	if err := until(ctx, all); err != nil {
		return err
	}
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-time.After(settle):
	}
	return services(ctx)
}

// until repeats check and returns its last answer when ctx ends.
func until(ctx context.Context, check func(context.Context) error) error {
	var last error
	for {
		err := check(ctx)
		if err == nil {
			return nil
		}
		if last == nil || ctx.Err() == nil { // later errors only say that the time is over
			last = err
		}
		select {
		case <-ctx.Done():
			return last
		case <-time.After(500 * time.Millisecond):
		}
	}
}

func webAnswers(ctx context.Context) error {
	transport := &http.Transport{DisableKeepAlives: true, DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
		return (&net.Dialer{}).DialContext(ctx, "unix", apiSocket)
	}}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, "http://localhost/healthz", nil)
	if err != nil {
		return err
	}
	res, err := (&http.Client{Transport: transport, Timeout: 10 * time.Second}).Do(req)
	if err != nil {
		return fmt.Errorf("the web interface doesn't answer: %w", err)
	}
	defer res.Body.Close()
	_, _ = io.Copy(io.Discard, io.LimitReader(res.Body, 1<<10))
	if res.StatusCode != http.StatusOK {
		return fmt.Errorf("the web interface answers with status %d", res.StatusCode)
	}
	return nil
}

func agentRuns(ctx context.Context, p *panel, version string) error {
	info, err := p.deps().Agent.SystemInfo(ctx, ops.SystemInfoIn{})
	if err != nil {
		return fmt.Errorf("the agent doesn't answer: %w", err)
	}
	if info.AgentVersion != version {
		return fmt.Errorf("the agent has version %s instead of %s", info.AgentVersion, version)
	}
	return nil
}

func workerWorks(ctx context.Context, st *store.Store, ping int64) error {
	job, err := st.GetJob(ctx, ping)
	if err != nil {
		return err
	}
	if job.State != "done" {
		return fmt.Errorf("the worker has not done its job, which is %s", job.State)
	}
	return nil
}

func checkAgent(ctx context.Context, p *panel, version string) error {
	ctx, cancel := context.WithTimeout(ctx, panelupdate.HealthTimeout/2)
	defer cancel()
	return until(ctx, func(ctx context.Context) error { return agentRuns(ctx, p, version) })
}
