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
	"bulwarkcp/internal/entrance"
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
  setup-link             create a sign-in link for a new owner, valid for 48 hours; earlier ones end
  unlock <email>         lift a sign-in lock and end all sessions of an account
  reset-2fa <email>      remove the second factor and the API tokens of an account; replaces the password if somebody guesses codes behind it
  entrance [on|off|new]  show, switch or replace the secret address of the panel
  access [everyone|<address>…]  show or replace who may open the sign-in page
  clear-blocks           let blocked countries and networks in again
  update [--check]       update BulwarkCP, and go back if the new version doesn't work
  repair [--fix]         compare services, files and sites with the settings of the panel, and put right what differs
  restore-panel          bring the panel back from its backup, also on a new server; --help lists the options
  features               list optional features
  feature <name> on|off  switch an optional feature
  pack list              list the installed packs
  pack install <file>    install or update a pack from its .deb file
  pack remove <name>     remove a pack with everything that belongs to it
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
	ssh sshSession
}

var commands = map[string]command{
	"setup":        {-1, setupTimeout, setup},
	"setup-link":   {0, openTime + time.Minute, setupLink},
	"unlock":       {1, time.Minute, unlock},
	"reset-2fa":    {1, time.Minute, resetSecondFactor},
	"entrance":     {-1, time.Minute, changeEntrance},
	"access":       {-1, openTime + time.Minute, changeAccess},
	"clear-blocks": {0, time.Minute, clearBlocks},
	"update":       {-1, updateTimeout, update},
	"repair":       {-1, repairTimeout, repair},
	"features":     {0, time.Minute, listFeatures},
	"feature":      {2, time.Minute, setFeature},
	"mcp":          {-1, mcpSession, mcpAsAgent},
	"pack":         {-1, packTimeout, pack},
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
	if flag.NArg() == 3 && flag.Arg(0) == "pack" && flag.Arg(1) == "install" {
		exitOn(installPack(flag.Arg(2)))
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
		fmt.Fprintln(os.Stderr, "bulwarkcp:", message(err))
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
	ssh := currentSSH()
	// Files root creates in the state directory would lock the panel out.
	if err := becomePanelUser(); err != nil {
		return err
	}
	st, err := store.Open(databaseFile)
	if err != nil {
		return err
	}
	defer st.Close()
	return c.run(ctx, &panel{st: st, box: box, ssh: ssh}, args)
}

// commandLine is who made a change with this program.
const commandLine = "command line"

func (p *panel) audit(ctx context.Context, action, target string) error {
	return p.st.AddAudit(ctx, db.AddAuditParams{At: time.Now().Unix(), ActorType: "system", Actor: commandLine, Action: action, Target: target, Detail: "{}", Ok: 1})
}

const tunnel = "ssh -L 8443:127.0.0.1:8443 -L 8444:127.0.0.1:844 <user>@<this server>"

const localPanel = "http://localhost:8443"

// panelAddress includes the secret part, without which a new browser is turned away.
func panelAddress(ctx context.Context, p *panel) (string, error) {
	name, err := p.st.Setting(ctx, jobs.SettingHostname)
	if err != nil || name == "" {
		return localPanel, err
	}
	secret, err := entrance.Load(ctx, p.st, p.box)
	return entrance.Address(jobs.PanelURL(name), secret), err
}

func setupLink(ctx context.Context, p *panel, _ []string) error {
	if err := openForFirstOwner(ctx, p); err != nil {
		return err
	}
	base, err := panelAddress(ctx, p)
	if err != nil {
		return err
	}
	token, expires, err := (&auth.Service{Store: p.st, Box: p.box}).OwnerLink(ctx)
	if err != nil {
		return err
	}
	if base == localPanel {
		fmt.Fprintf(os.Stderr, "This link works only through a tunnel. Open it on your own computer first:\n\n  %s\n\n", tunnel)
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

const passwordKnown = "Somebody who has the password of this account guesses its codes."

func unlock(ctx context.Context, p *panel, args []string) error {
	u, err := p.user(ctx, args[0])
	if err != nil {
		return err
	}
	known, err := auth.PasswordKnown(ctx, p.st.Queries, u)
	if err != nil {
		return err
	}
	err = p.st.Tx(ctx, func(q *db.Queries) error {
		if err := (&auth.Service{Store: p.st, Box: p.box}).Unlock(ctx, q, u); err != nil {
			return err
		}
		return q.DeleteSessionsOfUser(ctx, db.DeleteSessionsOfUserParams{UserID: u.ID})
	})
	if err != nil {
		return err
	}
	if known {
		fmt.Fprintln(os.Stderr, passwordKnown, "Change the password after signing in. The alert stays open until then.")
	}
	return p.audit(ctx, "unlock", u.Email)
}

func resetSecondFactor(ctx context.Context, p *panel, args []string) error {
	u, err := p.user(ctx, args[0])
	if err != nil {
		return err
	}
	password, err := resetFactors(ctx, p, u)
	if err != nil || password == "" {
		return err
	}
	if err := p.st.Tx(ctx, func(q *db.Queries) error {
		_, err := jobs.CancelDriveCopies(ctx, q, jobs.CopiesOf(u.ID)) // somebody else may have started one
		return err
	}); err != nil {
		return err
	}
	jobs.Wake()
	fmt.Fprintln(os.Stderr, passwordKnown, "That is why the old password doesn't work any more. Sign in with this one, then change it under Account:")
	fmt.Println(password)
	return jobs.ClearAlert(ctx, p.deps(), auth.GuessAlertKey(u.ID))
}

// resetFactors returns a new password if somebody else has the old one, which alone would be enough to set up the next second factor.
func resetFactors(ctx context.Context, p *panel, u db.User) (password string, err error) {
	err = p.st.Tx(ctx, func(q *db.Queries) error {
		if u, err = q.GetUser(ctx, u.ID); err != nil {
			return err
		}
		known, err := auth.PasswordKnown(ctx, q, u)
		if err != nil {
			return err
		}
		if known {
			if password, err = (&auth.Service{Store: p.st, Box: p.box}).ReplacePassword(ctx, q, u); err != nil {
				return fmt.Errorf("replace the password: %w", err)
			}
		}
		if err := auth.ResetFactors(ctx, q, u.ID); err != nil {
			return err
		}
		return q.AddAudit(ctx, db.AddAuditParams{At: time.Now().Unix(), ActorType: "system", Actor: "command line", Action: "reset-2fa", Target: u.Email,
			Detail: fmt.Sprintf(`{"password_replaced":%t}`, known), Ok: 1})
	})
	return password, err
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
