// Command bulwarkcp is the panel's command line for the server's owner. Run it as root.
package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"net/url"
	"os"
	"strings"
	"time"

	"bulwarkcp/internal/auth"
	"bulwarkcp/internal/events"
	"bulwarkcp/internal/features"
	"bulwarkcp/internal/jobs"
	"bulwarkcp/internal/secrets"
	"bulwarkcp/internal/store"
	"bulwarkcp/internal/store/db"
)

var version = "dev"

const usage = `Usage: bulwarkcp <command>

  setup                  choose and install what this server needs; --help lists the options
  setup-link             create a sign-in link for a new owner, valid for 48 hours
  unlock <email>         lift a sign-in lock and end all sessions of an account
  reset-2fa <email>      remove the second factor and the API tokens of an account
  clear-blocks           let blocked countries and networks in again
  update [--check]       update BulwarkCP, and go back if the new version doesn't work
  features               list optional features
  feature <name> on|off  switch an optional feature
  mcp --agent <name>     connect an AI app to an agent over SSH; without root: --token-file <file>
  pause-agents           stop all AI agents at once
  version
`

type command struct {
	args    int // -1: the command reads its own options
	timeout time.Duration
	run     func(ctx context.Context, p *panel, args []string) error
}

const (
	keyFile      = "/etc/bulwarkcp/panel.key"
	databaseFile = "/var/lib/bulwarkcp/panel.db"
	agentSocket  = "/run/bulwarkcp/agent.sock"
)

type panel struct {
	st  *store.Store
	box *secrets.Box
}

var commands = map[string]command{
	"setup":        {-1, setupTimeout, setup},
	"setup-link":   {0, time.Minute, setupLink},
	"unlock":       {1, time.Minute, unlock},
	"reset-2fa":    {1, time.Minute, resetSecondFactor},
	"clear-blocks": {0, time.Minute, clearBlocks},
	"update":       {-1, updateTimeout, update},
	"features":     {0, time.Minute, listFeatures},
	"feature":      {2, time.Minute, setFeature},
	"mcp":          {-1, mcpSession, mcpAsAgent},
	"pause-agents": {0, time.Minute, pauseAgents},
}

func main() {
	flag.Usage = func() { fmt.Fprint(os.Stderr, usage) }
	flag.Parse()
	if flag.Arg(0) == "version" {
		fmt.Println(version)
		return
	}
	if internal := internalCommands[flag.Arg(0)]; internal != nil {
		exitOn(internal(flag.Args()[1:]))
		return
	}
	if flag.NArg() == 3 && flag.Arg(0) == "mcp" && flag.Arg(1) == "--token-file" {
		exitOn(mcpWithToken(flag.Arg(2)))
		return
	}
	c, ok := commands[flag.Arg(0)]
	if !ok || (c.args >= 0 && flag.NArg() != c.args+1) {
		flag.Usage()
		os.Exit(2)
	}
	exitOn(run(c, flag.Args()[1:]))
}

func exitOn(err error) {
	if err != nil {
		fmt.Fprintln(os.Stderr, "bulwarkcp:", err)
		os.Exit(1)
	}
}

func run(c command, args []string) error {
	ctx, cancel := context.WithTimeout(context.Background(), c.timeout)
	defer cancel()
	box, err := secrets.Load(keyFile)
	if errors.Is(err, os.ErrPermission) {
		return errors.New("run this as root")
	}
	if err != nil {
		return err
	}
	// Files root creates in the state directory would lock the panel out.
	if err := becomePanelUser(); err != nil {
		return err
	}
	st, err := store.Open(databaseFile)
	if err != nil {
		return err
	}
	defer st.Close()
	return c.run(ctx, &panel{st, box}, args)
}

func (p *panel) audit(ctx context.Context, action, target string) error {
	return p.st.AddAudit(ctx, db.AddAuditParams{At: time.Now().Unix(), ActorType: "system", Actor: "command line", Action: action, Target: target, Detail: "{}", Ok: 1})
}

func setupLink(ctx context.Context, p *panel, _ []string) error {
	token, expires, err := (&auth.Service{Store: p.st, Box: p.box}).Invite(ctx, "", auth.RoleOwner, nil, nil)
	if err != nil {
		return err
	}
	base := "http://localhost:8443"
	if name, err := p.st.Setting(ctx, "hostname"); err == nil && name != "" {
		base = "https://" + name
	}
	fmt.Printf("%s/setup#%s\n", base, url.QueryEscape(token))
	fmt.Fprintf(os.Stderr, "Valid until %s, for one use.\n", expires.Format("2006-01-02 15:04"))
	return p.audit(ctx, "setup-link", "")
}

func (p *panel) user(ctx context.Context, email string) (db.User, error) {
	u, err := p.st.GetUserByEmail(ctx, strings.ToLower(email))
	if err != nil {
		return u, fmt.Errorf("no account %s", email)
	}
	return u, nil
}

func unlock(ctx context.Context, p *panel, args []string) error {
	u, err := p.user(ctx, args[0])
	if err != nil {
		return err
	}
	if err := p.st.SetLoginFailures(ctx, db.SetLoginFailuresParams{ID: u.ID}); err != nil {
		return err
	}
	if err := p.st.DeleteSessionsOfUser(ctx, db.DeleteSessionsOfUserParams{UserID: u.ID}); err != nil {
		return err
	}
	return p.audit(ctx, "unlock", u.Email)
}

func resetSecondFactor(ctx context.Context, p *panel, args []string) error {
	u, err := p.user(ctx, args[0])
	if err != nil {
		return err
	}
	return p.st.Tx(ctx, func(q *db.Queries) error {
		return errors.Join(q.SetTotp(ctx, db.SetTotpParams{ID: u.ID}), q.DeletePasskeysOfUser(ctx, u.ID), q.DeleteRecoveryCodes(ctx, u.ID),
			q.DeleteSessionsOfUser(ctx, db.DeleteSessionsOfUserParams{UserID: u.ID}), q.DeleteTokensOfUser(ctx, db.DeleteTokensOfUserParams{UserID: u.ID, All: 1}), q.DeleteConnectionsOfUser(ctx, u.ID),
			q.AddAudit(ctx, db.AddAuditParams{At: time.Now().Unix(), ActorType: "system", Actor: "command line", Action: "reset-2fa", Target: u.Email, Detail: "{}", Ok: 1}))
	})
}

func listFeatures(ctx context.Context, p *panel, _ []string) error {
	for _, f := range features.All {
		state := "off"
		if features.Enabled(ctx, p.st, f.Name) {
			state = "on"
		}
		fmt.Printf("%-10s %-4s %s\n           %s\n", f.Name, state, f.Summary, f.Cost)
	}
	return nil
}

func setFeature(ctx context.Context, p *panel, args []string) error {
	if !features.Known(args[0]) || (args[1] != "on" && args[1] != "off") {
		return errors.New("unknown feature or state; see: bulwarkcp features")
	}
	_, err := jobs.Enqueue(ctx, p.st.Queries, p.box, jobs.Spec{Kind: "feature.set", Title: "Switch " + args[1] + " " + args[0], Lock: "system", Actor: "command line", Args: jobs.FeatureArgs{Name: args[0], Enabled: args[1] == "on"}})
	if err != nil {
		return err
	}
	jobs.Wake()
	return p.audit(ctx, "feature", args[0]+" "+args[1])
}

// clearBlocks is the way back for somebody who is blocked and reaches the server only through its console.
func clearBlocks(ctx context.Context, p *panel, _ []string) error {
	spec := jobs.BlocksSpec(jobs.Blocks{}, "")
	spec.Actor = "command line"
	if _, err := jobs.Enqueue(ctx, p.st.Queries, p.box, spec); err != nil {
		return err
	}
	jobs.Wake()
	fmt.Println("Blocked countries and networks can connect again in a few seconds.")
	return p.audit(ctx, "clear-blocks", "")
}

func pauseAgents(ctx context.Context, p *panel, _ []string) error {
	if err := p.st.SetSetting(ctx, db.SetSettingParams{Key: "agents_paused", Value: "1"}); err != nil {
		return err
	}
	// The switch alone stops new calls; this also takes back proposals, jobs and tokens.
	err := jobs.StopAllAgents(ctx, p.st, "All agents were paused on the command line.")
	_ = events.Publish(ctx, p.st, events.Event{Type: "system", Data: map[string]any{"agents_paused": true}})
	if err == nil {
		fmt.Println("All AI agents are paused. Resume them in the panel; each one then needs a new token.")
	}
	return errors.Join(err, p.audit(ctx, "pause-agents", ""))
}
