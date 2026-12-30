package main

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"os/signal"
	"slices"
	"strconv"
	"strings"
	"syscall"
	"time"

	"golang.org/x/sys/unix"

	"bulwarkcp/internal/agent/ops"
	"bulwarkcp/internal/agent/server"
	"bulwarkcp/internal/agent/validate"
	"bulwarkcp/internal/jobs"
	"bulwarkcp/internal/panelrestore"
	"bulwarkcp/internal/panelupdate"
	"bulwarkcp/internal/secrets"
	"bulwarkcp/internal/sftplink"
	"bulwarkcp/internal/store"
	"bulwarkcp/internal/store/db"
)

const (
	restoreLog      = "Its log: journalctl -u bulwarkcp-restore"
	passwordTries   = 3
	shownSnapshots  = 10
	restoreHelpText = `Usage: bulwarkcp restore-panel [options]

Brings accounts, settings and secrets of the panel back from its backup. Address, firewall and SSH stay as they are on this server.
Sites and stacks follow afterwards, when you start the setup in the panel.

  --repository <address>  address of the backup target as the panel shows it, without the folder "panel" that the panel's own backups are in:
                          s3:https://…, b2:bucket:path, rest:https://…, sftp://user@host/folder or
                          local:<name> for /var/lib/bulwarkcp-backups/<name>
  --snapshot <id>         the backup to take instead of the newest
  --replace               also if this panel has sites or stacks already
  --yes                   don't ask before the panel is replaced
  --undo                  go back to the panel from before the last restore

Passwords are never arguments. Without a terminal, the answers come from the standard input, one per line: the repository unless it is an
option, the access data (S3: key ID, secret key, region or an empty line; B2: key ID, key; REST: user or an empty line, then the password if there is a user;
SFTP: yes to the key of the server, then the password, or an empty line to get a key and another once it is in authorized_keys), the password of the panel's backup, which is not that of the target.
That needs --yes. It takes the newest backup only if it is at most two days old and all recent ones come from one panel. Otherwise
choose one with --snapshot.
`
)

type restoreOptions struct {
	repository, snapshot string
	replace, yes, undo   bool
}

func restorePanel(args []string) error {
	var o restoreOptions
	f := flag.NewFlagSet("restore-panel", flag.ContinueOnError)
	f.Usage = func() { fmt.Fprint(os.Stderr, restoreHelpText) }
	f.StringVar(&o.repository, "repository", "", "")
	f.StringVar(&o.snapshot, "snapshot", "", "")
	f.BoolVar(&o.replace, "replace", false, "")
	f.BoolVar(&o.yes, "yes", false, "")
	f.BoolVar(&o.undo, "undo", false, "")
	if err := f.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return nil
		}
		return err
	}
	if f.NArg() > 0 {
		return errors.New("unexpected argument. Passwords are asked for, see --help")
	}
	if os.Geteuid() != 0 {
		return errors.New("run this as root")
	}
	ask := &prompter{terminal: onTerminal(os.Stdin), in: bufio.NewReader(os.Stdin), out: os.Stderr}
	if !ask.terminal && !o.yes {
		return errors.New("without a terminal nobody can confirm this. Add --yes")
	}
	syscall.Umask(0o077)
	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM, syscall.SIGHUP)
	defer stop()
	ctx = server.RestoreLog(ctx, func(line string) { fmt.Println(oneLine(line)) })
	unlock, err := server.LockPanelRestore()
	if err != nil {
		return err
	}
	defer unlock()
	if err := nothingUnderWay(ctx); err != nil {
		return err
	}
	if o.undo {
		return undoRestore(ctx, ask, o)
	}
	return bringPanelBack(ctx, ask, o)
}

// nothingUnderWay first ends a restore that was cut off, for example because systemd gave up on it.
func nothingUnderWay(ctx context.Context) error {
	if plan, err := panelupdate.Current(); err != nil || plan != nil {
		return errors.Join(err, errors.New("BulwarkCP is being updated. Try again when that has ended"))
	}
	plan, err := panelrestore.Current()
	if err != nil || plan == nil {
		return err
	}
	runs, err := server.PanelRestoreRuns(ctx)
	switch {
	case err != nil:
		return err
	case runs:
		return awaitEarlier(ctx, plan.ID)
	case !plan.Started:
		fmt.Println("An earlier restore never began, so it changed nothing.")
		return server.ForgetPanelRestore()
	}
	fmt.Println("A restore was cut off. Going back to the state before it first …")
	if err := server.ResumePanelRestore(ctx); err != nil {
		return err
	}
	if _, err := followRestore(ctx, plan.ID); err != nil {
		return err
	}
	fmt.Println("Done.")
	return nil
}

// awaitEarlier is for a restore whose terminal was closed. What it did decides whether anybody wants another one.
func awaitEarlier(ctx context.Context, id string) error {
	fmt.Println("An earlier restore is still running. Waiting for its end …")
	result, err := followRestore(ctx, id)
	if err != nil {
		return err
	}
	switch result.Outcome {
	case panelrestore.Restored:
		return errors.New("the earlier restore has just succeeded, so this one did nothing. Start again if you still want it")
	case panelrestore.RolledBack:
		return fmt.Errorf("the earlier restore went back to the state before it, and this one did nothing. Start again if you still want it. The reason was: %s", result.Reason)
	}
	return brokenRestore(result)
}

func undoRestore(ctx context.Context, ask *prompter, o restoreOptions) error {
	if !o.yes && !ask.yes("Go back to the panel from before the last restore? What was changed since is lost.") {
		return errors.New("nothing was changed")
	}
	if err := noWork(ctx); errors.Is(err, errWork) {
		return err
	} else if err != nil { // a broken panel may be the reason to go back
		fmt.Println("Going back without knowing whether work is running: " + oneLine(err.Error()))
	}
	id, err := server.UndoPanelRestore(ctx)
	if err != nil {
		return err
	}
	result, err := followRestore(ctx, id)
	if err != nil {
		return err
	}
	if result.Outcome != panelrestore.RolledBack {
		return fmt.Errorf("going back failed: %s", result.Reason)
	}
	fmt.Println("The panel from before the restore runs again.")
	return nil
}

var errWork = errors.New("nothing was changed, because this would be left half done, and the other panel wouldn't know")

// noWork keeps the panel from being exchanged in the middle of a job, such as the restore of a site.
func noWork(ctx context.Context) error {
	out, err := server.PanelWork(ctx)
	if err != nil {
		return err
	}
	return refuseWork(out)
}

func refuseWork(titles string) error {
	titles = strings.TrimSpace(titles)
	if titles == "" {
		return nil
	}
	return fmt.Errorf("%w:\n%s\nWait for its end or cancel it in the panel. If it hangs: systemctl stop bulwarkcp-worker, then start again", errWork, titles)
}

func bringPanelBack(ctx context.Context, ask *prompter, o restoreOptions) error {
	if last, err := panelrestore.Last(); err != nil || last != nil && last.Outcome == panelrestore.Broken { // another one would replace the last good state
		return errors.Join(err, fmt.Errorf("the last restore could not be undone completely. Run bulwarkcp restore-panel --undo first. If that can't help, move %s away", panelrestore.Dir))
	}
	out, err := server.PanelStep(ctx, "used", nil)
	if err != nil {
		return err
	}
	if used, err := strconv.Atoi(strings.TrimSpace(out)); err != nil || used > 0 && !o.replace {
		return errors.Join(err, errors.New("this panel already has sites or stacks. The backup would replace what it knows about them; if you want that, add --replace"))
	}
	if err := noWork(ctx); err != nil {
		return err
	}
	place, err := ask.storage(o.repository)
	if err != nil {
		return err
	}
	fmt.Println("Reading the backups …")
	if _, err := server.PanelStep(ctx, "restic", nil); err != nil {
		return fmt.Errorf("install the backup program: %w", err)
	}
	list, err := openStorage(ctx, ask, &place)
	if err != nil {
		return err
	}
	chosen, err := ask.snapshot(list, o)
	if err != nil {
		return err
	}
	done := false
	defer func() {
		if !done {
			_ = server.DropPanelRestore()
		}
	}()
	version, found, err := prepareRestore(ctx, place, chosen)
	if err != nil {
		return err
	}
	if len(found.Taken) > 0 {
		fmt.Printf("These sites and stacks are on this server and in the backup. The panel then manages them with the settings of the backup, also if only the name is the same:\n  %s\n", oneLine(strings.Join(found.Taken, ", ")))
	}
	if !o.yes && !ask.yes("Replace the panel of this server now? It is away for a few seconds; sites go on.") {
		return errors.New("nothing was changed")
	}
	if ctx.Err() != nil {
		return errors.New("cancelled, nothing was changed")
	}
	if err := noWork(ctx); err != nil { // the questions may have taken a while
		return err
	}
	id, err := server.StartPanelRestore(context.WithoutCancel(ctx), version)
	if err != nil {
		return err
	}
	done = true // the unit cleans up from here
	result, err := followRestore(ctx, id)
	if err != nil {
		return err
	}
	return reportRestore(result, found.Advice)
}

// openStorage gives people at a terminal more than one try for the password.
func openStorage(ctx context.Context, ask *prompter, place *server.PanelStorage) ([]ops.Snapshot, error) {
	for try := 1; ; try++ {
		password, err := ask.secret("Password of the panel's backup")
		if err != nil {
			return nil, err
		}
		place.Password = password
		list, err := server.PanelSnapshots(ctx, *place)
		if ctx.Err() != nil {
			return nil, errors.New("cancelled, nothing was changed")
		}
		if errors.Is(err, server.ErrPanelPassword) && ask.terminal && try < passwordTries {
			fmt.Println("This password doesn't open the panel's backup. It has one of its own, not that of the target.")
			continue
		}
		if err != nil {
			return nil, fmt.Errorf("read the backups: %w", err)
		}
		if len(list) == 0 {
			return nil, errors.New("this target has no backup of a panel. Backups of sites and stacks can't bring the panel back. Give the address without the folder panel at its end")
		}
		return list, nil
	}
}

func prepareRestore(ctx context.Context, place server.PanelStorage, chosen ops.Snapshot) (version string, found panelrestore.Prepared, err error) {
	fmt.Printf("Fetching the backup of %s …\n", chosen.Time)
	manifest, err := server.FetchPanel(ctx, place, chosen)
	if ctx.Err() != nil {
		return "", found, errors.New("cancelled, nothing was changed")
	}
	if err != nil {
		return "", found, err
	}
	version, newer, err := server.PanelIsNewer(ctx, manifest)
	if err != nil {
		return "", found, err
	}
	if newer {
		return "", found, fmt.Errorf("the backup is from BulwarkCP %q, this server has %s. Update BulwarkCP first, then start again", manifest.Version, version)
	}
	facts, err := server.PanelFacts(manifest)
	if err != nil {
		return "", found, err
	}
	fmt.Println("Checking it and preparing it for this server …")
	out, err := server.PanelStep(ctx, "prepare", facts)
	if err != nil {
		return "", found, fmt.Errorf("prepare the database: %w", err)
	}
	if err := server.SealPanelRestore(); err != nil {
		return "", found, err
	}
	if err := json.Unmarshal([]byte(out), &found); err != nil {
		return "", found, fmt.Errorf("prepare the database: %w", err)
	}
	return version, found, nil
}

var restoreSteps = map[string]string{
	panelrestore.Swap:     "Replacing database and key, then checking the panel",
	panelrestore.Rollback: "Going back to the state before",
}

func followRestore(ctx context.Context, id string) (*panelrestore.Result, error) {
	shown := ""
	for {
		plan, err := panelrestore.Current()
		if err != nil {
			return nil, err
		}
		if plan == nil {
			break
		}
		if plan.Step != shown {
			shown = plan.Step
			fmt.Println(restoreSteps[shown] + " …")
		}
		select {
		case <-ctx.Done():
			return nil, errors.New("the restore goes on without this command. " + restoreLog)
		case <-time.After(500 * time.Millisecond):
		}
	}
	result, err := panelrestore.Last()
	if err == nil && (result == nil || result.ID != id) {
		err = errors.New("the restore left no result. " + restoreLog)
	}
	return result, err
}

func reportRestore(result *panelrestore.Result, advice []string) error {
	switch result.Outcome {
	case panelrestore.Restored:
	case panelrestore.RolledBack:
		return fmt.Errorf("the restore failed and the panel is as before: %s", result.Reason)
	default:
		return brokenRestore(result)
	}
	fmt.Print(`The panel is back.

- Sign in with your account from before. Everybody was signed out, and API tokens and connected AI apps no longer work.
- Then start the setup of the components, sites and stacks in the panel. Nothing starts by itself.
- Passkeys belong to the address of the old panel. If you can't sign in: bulwarkcp reset-2fa <email>, or bulwarkcp setup-link
- Accounts and passwords that were changed after the backup are as they were then. End what should no longer work.
- Switch the old server off before the setup, or its scheduled commands and backups go on there.
- Packs have to be installed again.
`)
	for _, line := range advice {
		fmt.Println("- " + oneLine(line))
	}
	fmt.Println("\nTo go back: bulwarkcp restore-panel --undo")
	return nil
}

func brokenRestore(result *panelrestore.Result) error {
	return fmt.Errorf("the restore failed and could not be undone completely: %s\nThe state before is in %s. Try again: bulwarkcp restore-panel --undo", result.Reason, panelrestore.Dir)
}

// prompter asks on a terminal and otherwise takes one line for each answer.
type prompter struct {
	terminal bool
	in       *bufio.Reader
	out      io.Writer
}

const maxAnswer = 4 << 10

func (p *prompter) line(question string) (string, error) {
	if p.terminal {
		fmt.Fprint(p.out, question+": ")
	}
	var answer []byte
	for {
		c, err := p.in.ReadByte()
		last := errors.Is(err, io.EOF) && len(answer) > 0 // a line without its end
		if err != nil && !last {
			return "", fmt.Errorf("no answer for %q", question)
		}
		if last || c == '\n' {
			return strings.TrimSuffix(string(answer), "\r"), nil //nolint:nilerr // see last
		}
		if answer = append(answer, c); len(answer) > maxAnswer {
			return "", fmt.Errorf("the answer for %q is too long", question)
		}
	}
}

func (p *prompter) yes(question string) bool {
	answer, err := p.line(question + " [y/N]")
	return err == nil && slices.Contains([]string{"y", "yes"}, strings.ToLower(strings.TrimSpace(answer)))
}

// secret switches the echo off, and on again also when somebody presses Ctrl-C.
func (p *prompter) secret(question string) (string, error) {
	if !p.terminal {
		return p.line(question)
	}
	fd := int(os.Stdin.Fd())
	before, err := unix.IoctlGetTermios(fd, unix.TCGETS)
	if err != nil {
		return "", err
	}
	silent := *before
	silent.Lflag &^= unix.ECHO | unix.ISIG // Ctrl-C arrives as a character, so that the echo never stays off
	silent.Lflag |= unix.ICANON
	silent.Cc[unix.VEOL] = 3
	if err := unix.IoctlSetTermios(fd, unix.TCSETSF, &silent); err != nil {
		return "", err
	}
	defer func() {
		_ = unix.IoctlSetTermios(fd, unix.TCSETS, before)
		fmt.Fprintln(p.out)
	}()
	return p.hidden(question)
}

func (p *prompter) hidden(question string) (string, error) {
	fmt.Fprint(p.out, question+" (not shown): ")
	var answer []byte
	for {
		c, err := p.in.ReadByte()
		switch {
		case err != nil:
			return "", fmt.Errorf("no answer for %q", question)
		case c == 3:
			return "", errors.New("cancelled, nothing was changed")
		case c == '\n':
			return string(answer), nil
		}
		if answer = append(answer, c); len(answer) > maxAnswer {
			return "", fmt.Errorf("the answer for %q is too long", question)
		}
	}
}

type question struct {
	variable, text   string
	hidden, optional bool
}

var accessData = map[string][]question{
	"s3":   {{"AWS_ACCESS_KEY_ID", "Access key ID", false, false}, {"AWS_SECRET_ACCESS_KEY", "Secret access key", true, false}, {"AWS_DEFAULT_REGION", "Region, or nothing", false, true}},
	"b2":   {{"B2_ACCOUNT_ID", "Key ID", false, false}, {"B2_ACCOUNT_KEY", "Application key", true, false}},
	"rest": {{"RESTIC_REST_USERNAME", "User, or nothing", false, true}, {"RESTIC_REST_PASSWORD", "Password of this user", true, false}},
}

// storage asks for everything but the password of the repository.
func (p *prompter) storage(repository string) (place server.PanelStorage, err error) {
	if repository == "" {
		if repository, err = p.line("Address of the backup target (s3:https://…, b2:bucket:path, rest:https://…, sftp://user@host/folder, local:name)"); err != nil {
			return place, err
		}
	}
	place.Repository = strings.TrimSpace(repository)
	kind := validate.RepositoryKind(place.Repository)
	if kind == "gdrive" || kind == "onedrive" {
		return place, errors.New("the panel itself is what signs in to Google Drive and OneDrive, so they can't be read before it is back. Copy the folder panel of the target to /var/lib/bulwarkcp-backups/<name>/panel on this server and use local:<name>")
	}
	if err := validate.BackupRepository(place.Repository); err != nil {
		return place, err
	}
	if kind == "sftp" {
		place.Env, err = p.sftp(place.Repository, sftplink.New())
		return place, err
	}
	for _, q := range accessData[kind] {
		get := p.line
		if q.hidden {
			get = p.secret
		}
		answer, err := get(q.text)
		if err != nil {
			return place, err
		}
		if answer == "" && !q.optional {
			return place, fmt.Errorf("%s is missing", strings.ToLower(q.text[:1])+q.text[1:])
		}
		if answer == "" && kind == "rest" { // then there is no password either
			break
		}
		if answer != "" {
			place.Env = append(place.Env, ops.Env{Name: q.variable, Value: answer})
		}
	}
	return place, nil
}

// sftp: the key of the lost panel is gone with it, so without a password it makes a new one.
func (p *prompter) sftp(repository string, link sftplink.Link) ([]ops.Env, error) {
	key, fingerprint, err := link.HostKey(context.Background(), repository)
	if err != nil {
		return nil, fmt.Errorf("ask the SFTP server for its key: %w", err)
	}
	answer, err := p.line("The server shows the key " + fingerprint + ". Is that the right one? Type yes")
	if err != nil {
		return nil, err
	}
	if strings.TrimSpace(answer) != "yes" {
		return nil, errors.New("the key of the server was not accepted, nothing was changed")
	}
	env := []ops.Env{{Name: sftplink.HostKeyVar, Value: key}}
	password, err := p.secret("Password of this user, or nothing to use a key")
	if err != nil {
		return nil, err
	}
	if password != "" {
		return append(env, ops.Env{Name: sftplink.PasswordVar, Value: password}), nil
	}
	seed, public, err := sftplink.NewKey()
	if err != nil {
		return nil, err
	}
	fmt.Fprintln(p.out, "Add this line to authorized_keys of the storage:\n"+public) // also for a script, which nobody could tell it later
	if _, err := p.line("Then press Enter"); err != nil {
		return nil, err
	}
	return append(env, ops.Env{Name: sftplink.KeyVar, Value: seed}), nil
}

func (p *prompter) snapshot(list []ops.Snapshot, o restoreOptions) (ops.Snapshot, error) {
	several := slices.ContainsFunc(list, func(s ops.Snapshot) bool { return s.Host != list[0].Host })
	for i, s := range list {
		if i == shownSnapshots {
			fmt.Printf("  … and %d older ones\n", len(list)-i)
			break
		}
		from := ""
		if several {
			from = fmt.Sprintf("  %q", s.Host)
		}
		fmt.Printf("  %s  %s  %d MB%s\n", oneLine(shortID(s.ID)), oneLine(s.Time), s.Size>>20+1, from)
	}
	if several {
		fmt.Println("They come from more than one panel, see the last column.")
	}
	wanted := o.snapshot
	if wanted == "" && o.yes {
		return list[0], clearlyNewest(list, time.Now())
	}
	if wanted == "" && p.terminal && !o.yes {
		answer, err := p.line("Which one? Enter takes the newest")
		if err != nil {
			return ops.Snapshot{}, err
		}
		wanted = strings.TrimSpace(answer)
	}
	return pickSnapshot(list, wanted)
}

// clearlyNewest is for a restore that nobody watches: it must not bring back an old state, or that of another panel.
func clearlyNewest(list []ops.Snapshot, now time.Time) error {
	const recent = 48 * time.Hour
	for i, s := range list {
		at, err := time.Parse(time.RFC3339, s.Time)
		if err != nil {
			return fmt.Errorf("the time of the backup %s: %w", shortID(s.ID), err)
		}
		if now.Sub(at) > recent && i == 0 {
			return fmt.Errorf("the newest backup is of %s and so older than two days. If you want this one, add --snapshot %s", s.Time, shortID(s.ID))
		}
		if now.Sub(at) <= recent && s.Host != list[0].Host {
			return errors.New("more than one panel has made a backup here in the last two days. Choose one with --snapshot")
		}
	}
	return nil
}

func shortID(id string) string { return id[:min(8, len(id))] }

func pickSnapshot(list []ops.Snapshot, wanted string) (ops.Snapshot, error) {
	if wanted == "" {
		return list[0], nil
	}
	found := slices.DeleteFunc(slices.Clone(list), func(s ops.Snapshot) bool { return !strings.HasPrefix(s.ID, wanted) })
	switch {
	case len(found) == 1:
		return found[0], nil
	case len(found) > 1:
		return ops.Snapshot{}, fmt.Errorf("more than one backup starts with %s. Give more of its ID", wanted)
	}
	return ops.Snapshot{}, fmt.Errorf("%s is no backup of a panel in this repository. Those of sites and stacks can't be used here", wanted)
}

func restoreRun([]string) error {
	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()
	return server.RunPanelRestore(ctx)
}

// copyDatabase is for the backup. The agent starts it as the panel's user.
func copyDatabase([]string) error {
	st, err := store.Open(databaseFile)
	if err != nil {
		return err
	}
	return errors.Join(copyForBackup(context.Background(), st, server.PanelDatabaseCopy), st.Close())
}

// copyForBackup leaves out the drives, the keys and answers of reviewers, and the boards with their connections: whoever holds a backup of the panel and its password could use them elsewhere. The copy gets
// its name only without them.
func copyForBackup(ctx context.Context, st *store.Store, file string) error {
	full := file + ".full"
	err := st.Backup(ctx, full)
	if err == nil {
		err = leaveOutAccounts(ctx, full)
	}
	if err == nil {
		err = os.Rename(full, file)
	}
	return errors.Join(err, store.Remove(full, full+"-wal", full+"-shm"))
}

func leaveOutAccounts(ctx context.Context, file string) error {
	copied, err := store.Open(file)
	if err != nil {
		return err
	}
	err = copied.Tx(ctx, func(q *db.Queries) error {
		return errors.Join(q.DeleteAllDrives(ctx), q.DeleteAllReviewers(ctx), q.DeleteAllReviews(ctx), q.DeleteAllCards(ctx), q.DeleteAllSources(ctx), q.DeleteDriveCopyJobs(ctx), q.DeleteJobLogEvents(ctx))
	})
	if err == nil {
		_, err = copied.DB.ExecContext(ctx, "VACUUM") // or the deleted rows stay in free pages
	}
	if err != nil {
		return errors.Join(err, copied.Close())
	}
	return copied.Settle(ctx)
}

// restoreStep does one thing as the panel's user. Only root can read the keys, so it takes them first.
func restoreStep(args []string) error {
	if len(args) == 0 {
		return errors.New("no step")
	}
	box, err := secrets.Load(keyFile)
	if err != nil {
		return err
	}
	var backup *secrets.Box
	if args[0] == "prepare" {
		if backup, err = secrets.Load(panelrestore.NewKey()); err != nil {
			return fmt.Errorf("the key in the backup: %w", err)
		}
	}
	if err := becomePanelUser(); err != nil {
		return err
	}
	switch args[0] {
	case "put":
		return store.Restore(panelrestore.NewDatabase(), databaseFile)
	case "back":
		return store.Restore(panelrestore.OldDatabase(), databaseFile)
	}
	st, err := store.Open(databaseFile)
	if err != nil {
		return err
	}
	defer st.Close()
	p, ctx := &panel{st: st, box: box}, ops.WithActor(context.Background(), commandLine)
	switch {
	case args[0] == "keep":
		return st.Backup(ctx, panelrestore.OldDatabase())
	case args[0] == "check" && len(args) == 2:
		return checkHealth(ctx, p, args[1])
	case args[0] == "used":
		return printUse(ctx, st)
	case args[0] == "work":
		work, err := jobs.RunningWork(ctx, st)
		for _, title := range work {
			fmt.Println(oneLine(title))
		}
		return err
	case args[0] == "restic":
		_, err := p.deps().Agent.ComponentInstall(ctx, ops.ComponentInstallIn{Component: "restic"})
		return err
	case args[0] == "prepare":
		return adaptDatabase(ctx, p, backup)
	}
	return fmt.Errorf("unknown step %q", args[0])
}

func printUse(ctx context.Context, st *store.Store) error {
	sites, err := st.ListSites(ctx)
	if err != nil {
		return err
	}
	stacks, err := st.ListStacks(ctx)
	if err == nil {
		fmt.Println(len(sites) + len(stacks))
	}
	return err
}

func adaptDatabase(ctx context.Context, here *panel, key *secrets.Box) error {
	var facts panelrestore.Facts
	if err := json.NewDecoder(io.LimitReader(os.Stdin, 4<<20)).Decode(&facts); err != nil {
		return err
	}
	st, err := store.Open(panelrestore.NewDatabase())
	if err != nil {
		return err
	}
	found, err := adapt(ctx, &jobs.Move{From: jobs.PanelCopy{Store: st, Box: key}, Here: jobs.PanelCopy{Store: here.st, Box: here.box}, Facts: facts})
	if err := errors.Join(err, st.Settle(ctx)); err != nil {
		return err
	}
	return json.NewEncoder(os.Stdout).Encode(found)
}

func adapt(ctx context.Context, m *jobs.Move) (found panelrestore.Prepared, err error) {
	if err := m.From.Check(ctx); err != nil {
		return found, err
	}
	newer, err := m.From.Newer(ctx)
	if err != nil {
		return found, err
	}
	if newer {
		return found, errors.New("a newer version of BulwarkCP made this backup. Update BulwarkCP first, then start again")
	}
	if err := m.From.Migrate(ctx); err != nil {
		return found, fmt.Errorf("bring it up to date: %w", err)
	}
	if err := m.From.CheckKey(ctx); err != nil {
		return found, err
	}
	if err := m.Adapt(ctx); err != nil {
		return found, err
	}
	return m.Prepared(ctx)
}
