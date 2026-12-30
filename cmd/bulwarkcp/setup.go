package main

import (
	"bufio"
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"slices"
	"strings"
	"time"

	"golang.org/x/sys/unix"

	"bulwarkcp/internal/agent/ops"
	"bulwarkcp/internal/costs"
	"bulwarkcp/internal/features"
	"bulwarkcp/internal/history"
	"bulwarkcp/internal/jobs"
	"bulwarkcp/internal/languages"
	"bulwarkcp/internal/phpver"
	"bulwarkcp/internal/store/db"
)

const setupTimeout = 45 * time.Minute

// choices is what the owner wants on this server. The zero value is the smallest useful setup: nginx, the panel and, on a new server, fail2ban and the
// firewall.
type choices struct {
	PHP          []string
	Node         string
	Database     string
	LDB          bool
	Docker       bool
	CrowdSec     bool
	AutoUpdates  *bool // nil: on for a new server, otherwise as it is
	Fail2ban     *bool // nil: on for a new server without CrowdSec, otherwise as it is
	Firewall     *bool // nil: on for a new server, otherwise as it is
	PanelUpdates *bool // nil: leave it as it is
	SecondFactor *bool // required at sign-in; nil: leave it as it is
	Confirm      *bool // nil: leave it as it is
	Entrance     *bool // secret address; nil: on for a new server, otherwise as it is
	Features     []string
	Languages    []string // packs besides English; nil: leave them as they are
}

var (
	phpVersions  = phpver.Supported(time.Now()) // newest first; end-of-life versions can be added in the panel
	nodeVersions = []string{"26", "24"}
	databases    = []string{"mariadb", "postgresql"}
)

// defaultPHP is the one before the newest, because applications need a while to catch up with a new release.
func defaultPHP() string {
	switch len(phpVersions) {
	case 0:
		return "none"
	case 1:
		return phpVersions[0]
	}
	return phpVersions[1]
}

// setup asks what to install and installs only that. It can run again to add things.
func setup(ctx context.Context, p *panel, args []string) error {
	c, ask, err := parseSetup(args)
	if err != nil {
		return err
	}
	open, err := panelUpdatesOpen(ctx, p)
	if err != nil {
		return err
	}
	confirm, err := p.st.Setting(ctx, jobs.SettingConfirmActions)
	if err != nil {
		return err
	}
	optional, err := p.st.Setting(ctx, jobs.SettingOptional2FA)
	if err != nil {
		return err
	}
	fresh, err := newServer(ctx, p)
	if err != nil {
		return err
	}
	if ask {
		w := wizard{in: bufio.NewScanner(os.Stdin), out: os.Stdout, fresh: fresh}
		if c, err = w.run(open, optional == "", confirm == ""); err != nil {
			return err
		}
	}
	if err := install(ctx, p, c.withDefaults(fresh)); err != nil {
		return err
	}
	users, err := p.st.CountUsers(ctx)
	if err != nil {
		return err
	}
	fmt.Println("\nThe panel is ready.")
	if users > 0 {
		address, err := panelAddress(ctx, p)
		if err != nil {
			return err
		}
		if address == localPanel {
			fmt.Println("\nIt listens on this server only. Open a tunnel from your computer:\n\n  " + tunnel)
		}
		fmt.Println("\nThen open " + address)
		return nil
	}
	if err := offerLink(ctx, p, onTerminal(os.Stdout)); err != nil {
		return err
	}
	fmt.Println("\nA hostname with HTTPS can be set later under Settings, Access.")
	return nil
}

// newServer says whether no setup has finished here yet.
func newServer(ctx context.Context, p *panel) (bool, error) {
	answered, err := p.st.Setting(ctx, jobs.SettingAutoUpdates)
	return answered == "", err
}

func (c choices) withDefaults(fresh bool) choices {
	if c.Fail2ban == nil {
		on := fresh && !c.CrowdSec
		c.Fail2ban = &on
	}
	if c.Firewall == nil {
		c.Firewall = &fresh
	}
	if c.Entrance == nil && fresh {
		c.Entrance = &fresh
	}
	return c
}

// offerLink keeps the link out of files: whoever reads it in the log of an installation could become the owner.
func offerLink(ctx context.Context, p *panel, terminal bool) error {
	if !terminal {
		fmt.Println("\nThen create your account with the link that this command shows:")
		fmt.Println("\n  sudo bulwarkcp setup-link")
		return nil
	}
	fmt.Println("\nThen open this link to create your account:")
	fmt.Print("\n  ")
	return setupLink(ctx, p, nil)
}

func onTerminal(f *os.File) bool {
	_, err := unix.IoctlGetTermios(int(f.Fd()), unix.TCGETS)
	return err == nil
}

// panelUpdatesOpen says whether to ask if BulwarkCP may update itself: only with a repository, and only until it was answered.
// The look into the repository also tells the panel about it.
func panelUpdatesOpen(ctx context.Context, p *panel) (bool, error) {
	release, err := jobs.CheckPanelRelease(ops.WithActor(ctx, "command line"), p.deps(), false)
	if err != nil {
		return false, fmt.Errorf("look for the repository of BulwarkCP: %w", err)
	}
	if !release.Repository {
		return false, nil
	}
	answered, err := jobs.PanelPlanSet(ctx, p.st)
	return !answered, err
}

func parseSetup(args []string) (c choices, ask bool, err error) {
	f := flag.NewFlagSet("setup", flag.ContinueOnError)
	packs := f.String("languages", "", "languages of the panel besides English, comma-separated: "+strings.Join(languages.Packs, ", "))
	yes := f.Bool("yes", false, "don't ask; install the panel, automatic security updates, on a new server also the firewall, fail2ban and a secret address, and what the other options name")
	php := f.String("php", "", "PHP versions, comma-separated: "+strings.Join(phpVersions, ", "))
	f.StringVar(&c.Node, "node", "", "Node.js version: "+strings.Join(nodeVersions, ", "))
	f.StringVar(&c.Database, "database", "", strings.Join(databases, " or "))
	f.BoolVar(&c.LDB, "ldb", false, "LDB, the database tool; needs --database")
	f.BoolVar(&c.Docker, "docker", false, "Docker")
	f.BoolVar(&c.CrowdSec, "crowdsec", false, "CrowdSec, instead of fail2ban")
	fail2ban := f.Bool("fail2ban", true, "block addresses that keep failing to sign in over SSH; on by default only for a new server")
	firewall := f.Bool("firewall", true, "close all ports except SSH, web and LDB; on by default only for a new server")
	autoUpdates := f.Bool("auto-updates", true, "install security updates automatically")
	panelUpdates := f.Bool("panel-updates", true, "update BulwarkCP itself automatically at night")
	factor := f.Bool("second-factor", true, "require an authenticator app or passkey at sign-in; false: the password is enough")
	hidden := f.Bool("secret-address", true, "hide the panel behind a secret address once it can be opened from the internet; on by default only for a new server")
	confirm := f.Bool("confirm-actions", true, "ask for the second factor, or the password without one, again before risky actions, not only at sign-in")
	extra := f.String("features", "", "other features, comma-separated; see: bulwarkcp features")
	if err := f.Parse(args); err != nil {
		return c, false, err
	}
	c.PHP, c.Features, c.Languages = list(*php), list(*extra), list(*packs)
	f.Visit(func(used *flag.Flag) {
		switch used.Name {
		case "fail2ban":
			c.Fail2ban = fail2ban
		case "firewall":
			c.Firewall = firewall
		case "auto-updates":
			c.AutoUpdates = autoUpdates
		case "panel-updates":
			c.PanelUpdates = panelUpdates
		case "second-factor":
			c.SecondFactor = factor
		case "confirm-actions":
			c.Confirm = confirm
		case "secret-address":
			c.Entrance = hidden
		}
	})
	if f.NArg() > 0 {
		return c, false, fmt.Errorf("unexpected argument %q", f.Arg(0))
	}
	if f.NFlag() == 0 {
		return c, true, nil
	}
	if !*yes {
		return c, false, errors.New("add --yes to install without questions, or run setup without options")
	}
	return c, false, c.check()
}

func list(s string) []string {
	return strings.FieldsFunc(s, func(r rune) bool { return r == ',' || r == ' ' })
}

func decidePanelUpdates(ctx context.Context, p *panel, automatic *bool) error {
	if automatic == nil {
		return nil
	}
	plan, err := jobs.GetPanelPlan(ctx, p.st)
	if err != nil {
		return err
	}
	plan.Automatic = *automatic
	return jobs.SetPanelPlan(ctx, p.st, plan)
}

func (c choices) check() error {
	for _, v := range c.PHP {
		if !slices.Contains(phpVersions, v) {
			return fmt.Errorf("PHP %s is not offered; choose from %s. Versions without security fixes can be installed in the panel under System", v, strings.Join(phpVersions, ", "))
		}
	}
	if c.Node != "" && !slices.Contains(nodeVersions, c.Node) {
		return fmt.Errorf("Node.js %s is not offered; choose from %s", c.Node, strings.Join(nodeVersions, ", ")) //nolint:staticcheck // a product name
	}
	if c.Database != "" && !slices.Contains(databases, c.Database) {
		return fmt.Errorf("unknown database %q; choose %s", c.Database, strings.Join(databases, " or "))
	}
	if c.LDB && c.Database == "" {
		return errors.New("LDB needs a database; add --database")
	}
	for _, code := range c.Languages {
		if !languages.Known(code) {
			return fmt.Errorf("unknown language %q; choose from %s", code, strings.Join(languages.Packs, ", "))
		}
	}
	for _, name := range c.Features {
		if !features.Known(name) {
			return fmt.Errorf("unknown feature %q", name)
		}
	}
	return nil
}

func (c choices) components() []string {
	var out []string
	for _, v := range c.PHP {
		out = append(out, "php"+v)
	}
	if len(c.PHP) > 0 {
		out = append(out, "composer")
	}
	if c.Node != "" {
		out = append(out, "node"+c.Node)
	}
	if c.Database != "" {
		out = append(out, c.Database)
	}
	for _, o := range []struct {
		on   bool
		name string
	}{{c.LDB, "ldb"}, {c.Docker, "docker"}, {c.CrowdSec, "crowdsec"}, {c.Fail2ban != nil && *c.Fail2ban, "fail2ban"}} {
		if o.on {
			out = append(out, o.name)
		}
	}
	return out
}

func (c choices) features() []string {
	out := slices.Clone(c.Features)
	if c.Database != "" && !slices.Contains(out, "databases") {
		out = append(out, "databases")
	}
	if c.Docker && !slices.Contains(out, "docker") {
		out = append(out, "docker")
	}
	return out
}

func install(ctx context.Context, p *panel, c choices) error {
	agent := &ops.Client{Socket: agentSocket}
	ctx = ops.WithActor(ctx, "command line")
	components := c.components()
	for i, name := range components {
		fmt.Printf("[%d/%d] Installing %s …\n", i+1, len(components), name)
		if _, err := agent.ComponentInstall(ctx, ops.ComponentInstallIn{Component: name}); err != nil {
			return fmt.Errorf("%s: %w\nWhat was installed before this stays. Run \"bulwarkcp setup\" again when the problem is solved", name, err)
		}
	}
	for _, name := range c.features() {
		if features.Enabled(ctx, p.st, name) {
			continue
		}
		if err := features.Set(ctx, p.st, name, true); err != nil {
			return err
		}
		// Brings back what an earlier switch-off stopped.
		if err := setFeature(ctx, p, []string{name, "on"}); err != nil {
			return err
		}
	}
	if len(c.Languages) > 0 {
		if err := p.st.Tx(ctx, func(q *db.Queries) error {
			return jobs.ChangeSetup(byCommandLine(ctx), q, p.box, func() error {
				return languages.Save(ctx, q, append(languages.Enabled(ctx, p.st), c.Languages...))
			})
		}); err != nil {
			return err
		}
	}
	if c.Firewall != nil && *c.Firewall {
		protect(ctx, p, agent)
	}
	if err := saveAutoUpdates(ctx, p, c.AutoUpdates); err != nil {
		return err
	}
	if c.SecondFactor != nil {
		if err := setSwitch(ctx, p, jobs.SettingOptional2FA, !*c.SecondFactor); err != nil {
			return err
		}
	}
	if c.Confirm != nil {
		if err := setSwitch(ctx, p, jobs.SettingConfirmActions, *c.Confirm); err != nil {
			return err
		}
	}
	if c.Entrance != nil {
		if err := chooseEntrance(ctx, p, *c.Entrance); err != nil {
			return err
		}
	}
	if err := decidePanelUpdates(ctx, p, c.PanelUpdates); err != nil {
		return err
	}
	return p.audit(ctx, "setup", strings.Join(components, " "))
}

func setSwitch(ctx context.Context, p *panel, key string, on bool) error {
	value := "0"
	if on {
		value = "1"
	}
	return p.st.Tx(ctx, func(q *db.Queries) error {
		return jobs.ChangeSetup(byCommandLine(ctx), q, p.box, func() error {
			return q.SetSetting(ctx, db.SetSettingParams{Key: key, Value: value})
		})
	})
}

func byCommandLine(ctx context.Context) context.Context { return history.By(ctx, commandLine) }

// wizard asks plain questions, so it works in every terminal and with a screen reader.
type wizard struct {
	in    *bufio.Scanner
	out   io.Writer
	fresh bool // no setup has finished yet
}

func (w wizard) run(askPanelUpdates, askFactor, askConfirm bool) (c choices, err error) {
	fmt.Fprint(w.out, "BulwarkCP setup\n\nThe panel and nginx are installed. Everything else is optional; Enter takes the answer in [brackets].\nAll of it can be added later in the panel.\n\n")
	steps := []func() error{
		func() (err error) {
			c.Languages, err = w.several("Languages of the panel besides English?", languages.Packs)
			return err
		},
		func() error {
			v, err := w.choose("PHP for websites?", append([]string{"none"}, phpVersions...), defaultPHP())
			if v != "" {
				c.PHP = []string{v}
			}
			return err
		},
		func() (err error) {
			c.Node, err = w.choose("Node.js for apps?", append([]string{"none"}, nodeVersions...), "none")
			return err
		},
		func() (err error) {
			c.Database, err = w.choose("Database server? It takes about "+costs.Database+".", append([]string{"none"}, databases...), "none")
			return err
		},
		func() (err error) {
			if c.Database != "" {
				c.LDB, err = w.yes("LDB, the web tool for databases? It uses memory only while open.", true)
			}
			return err
		},
		func() (err error) {
			c.Docker, err = w.yes("Docker for apps and game servers? About "+costs.Docker+" per app stack.", false)
			return err
		},
		func() error {
			preset := "none"
			if w.fresh {
				preset = "fail2ban"
			}
			tool, err := w.choose("Block addresses that attack this server? fail2ban takes about "+costs.Fail2ban+", CrowdSec "+costs.CrowdSec+" and also blocks known attackers.",
				[]string{"none", "fail2ban", "crowdsec"}, preset)
			fail2ban := tool == "fail2ban"
			c.Fail2ban, c.CrowdSec = &fail2ban, tool == "crowdsec"
			return err
		},
		func() error {
			if !w.fresh {
				return nil
			}
			on, err := w.yes("Switch on the firewall? It closes every port except SSH, web (80, 443) and LDB (844). More can be opened in the panel.", true)
			c.Firewall = &on
			return err
		},
		func() error {
			on, err := w.yes("Install security updates automatically?", true)
			c.AutoUpdates = &on
			return err
		},
		func() error {
			if !askPanelUpdates {
				return nil
			}
			automatic, err := w.yes("May BulwarkCP update itself at night? If a new version doesn't work, the old one comes back.", true)
			c.PanelUpdates = &automatic
			return err
		},
		func() error {
			if !askFactor {
				return nil
			}
			required, err := w.yes("Require an authenticator app or passkey at sign-in? Without this, a stolen password alone opens the panel.", true)
			c.SecondFactor = &required
			return err
		},
		func() error {
			if !askConfirm {
				return nil
			}
			with := "authenticator"
			if c.SecondFactor != nil && !*c.SecondFactor {
				with = "password"
			}
			confirm, err := w.yes("Ask for your "+with+" again before risky actions, such as deleting a site? Without this, signing in is enough.", true)
			c.Confirm = &confirm
			return err
		},
		func() error {
			if !w.fresh {
				return nil
			}
			hidden, err := w.yes("Hide the panel behind a secret address if you open it to the internet later? Strangers then see an empty page. \"sudo bulwarkcp entrance\" shows it again.", true)
			c.Entrance = &hidden
			return err
		},
	}
	for _, step := range steps {
		if err := step(); err != nil {
			return c, err
		}
	}
	what := strings.Join(c.components(), ", ")
	if what == "" {
		what = "nothing more, only the panel"
	}
	fmt.Fprintf(w.out, "\nTo install: %s\n", what)
	ok, err := w.yes("Start?", true)
	if err == nil && !ok {
		err = errors.New("canceled; nothing was installed")
	}
	return c, err
}

func (w wizard) answer(prompt string) (string, error) {
	fmt.Fprint(w.out, prompt)
	if !w.in.Scan() {
		return "", errors.New("no input; use options instead, see: bulwarkcp setup --help")
	}
	return strings.ToLower(strings.TrimSpace(w.in.Text())), nil
}

// choose returns "" for none.
func (w wizard) choose(question string, options []string, preset string) (string, error) {
	for {
		a, err := w.answer(fmt.Sprintf("%s (%s) [%s] ", question, strings.Join(options, ", "), preset))
		if err != nil {
			return "", err
		}
		if a == "" {
			a = preset
		}
		if a == "none" {
			return "", nil
		}
		if slices.Contains(options, a) {
			return a, nil
		}
		fmt.Fprintln(w.out, "Please enter one of the options.")
	}
}

// several takes any number of the options, separated by commas or spaces.
func (w wizard) several(question string, options []string) ([]string, error) {
	for {
		a, err := w.answer(fmt.Sprintf("%s (%s, all) [none] ", question, strings.Join(options, ", ")))
		if err != nil {
			return nil, err
		}
		switch a {
		case "", "none":
			return nil, nil
		case "all":
			return options, nil
		}
		chosen := list(a)
		if !slices.ContainsFunc(chosen, func(one string) bool { return !slices.Contains(options, one) }) {
			return chosen, nil
		}
		fmt.Fprintln(w.out, "Please enter one or more of the options, for example: "+options[0]+", "+options[1])
	}
}

func (w wizard) yes(question string, preset bool) (bool, error) {
	hint := "y/N"
	if preset {
		hint = "Y/n"
	}
	for {
		a, err := w.answer(fmt.Sprintf("%s [%s] ", question, hint))
		if err != nil {
			return false, err
		}
		switch a {
		case "":
			return preset, nil
		case "y", "yes":
			return true, nil
		case "n", "no":
			return false, nil
		}
		fmt.Fprintln(w.out, "Please answer y or n.")
	}
}

func saveAutoUpdates(ctx context.Context, p *panel, on *bool) error {
	before, err := p.st.Setting(ctx, jobs.SettingAutoUpdates)
	if err != nil || on == nil && before != "" {
		return err
	}
	return setSwitch(ctx, p, jobs.SettingAutoUpdates, on == nil || *on)
}
