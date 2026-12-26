package server

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"os/user"
	"path/filepath"
	"strings"
	"time"

	"bulwarkcp/internal/agent/exec"
	"bulwarkcp/internal/agent/fsx"
	"bulwarkcp/internal/agent/ops"
	"bulwarkcp/internal/agent/proto"
	"bulwarkcp/internal/render"
	"bulwarkcp/internal/sitemail"
)

func hasMailRelay() bool { return exists(render.MailRelayPath) }

// MailApply writes the account first and takes it away first: site.apply looks at it while it holds the lock of its site, so whichever of
// the two comes second to a site gets it right.
func (a *Agent) MailApply(ctx context.Context, in ops.MailApplyIn) (out ops.MailApplyOut, err error) {
	unlock, err := a.locks.lock(ctx, "mail")
	if err != nil {
		return out, err
	}
	defer unlock()
	if in.Enabled {
		err = writeMailRelay(in)
	} else {
		err = removeIfThere(render.MailRelayPath)
	}
	if err != nil {
		return out, err
	}
	sites, err := otherSites("")
	if err != nil {
		return out, err
	}
	var errs []error
	for _, site := range sites {
		err := a.syncSiteMail(ctx, site.Name)
		if err == nil {
			continue
		}
		if ctx.Err() != nil {
			return out, err
		}
		if in.Enabled { // one site must not keep the others from sending
			progress(ctx, "Mail of the site %s: %v", site.Name, err)
			out.Failed = append(out.Failed, site.Name)
			continue
		}
		errs = append(errs, fmt.Errorf("mail of the site %s: %w", site.Name, err))
	}
	if err := errors.Join(errs...); err != nil || in.Enabled {
		return out, err
	}
	return out, errors.Join(removeBelow(filepath.Dir(render.MailStateParent), filepath.Base(render.MailStateParent)),
		removeBelow(filepath.Dir(render.MailStateLinks), filepath.Base(render.MailStateLinks)))
}

func writeMailRelay(in ops.MailApplyIn) error {
	relay := sitemail.Relay{Host: in.Host, Port: in.Port, Security: in.Security, Username: in.Username, Password: in.Password,
		Sender: in.Sender, HourlyLimit: in.HourlyLimit}
	if err := relay.Check(); err != nil {
		return proto.Errorf("invalid", "%v", err)
	}
	if strings.HasPrefix(relay.Host, "*") {
		return proto.Errorf("invalid", "host: enter the name of a server")
	}
	text, err := json.Marshal(relay) //nolint:gosec // for a file that only root can read
	if err != nil {
		return err
	}
	for _, dir := range []string{render.MailDir, render.MailSitesDir} {
		if err := ensureFolder(dir, 0o700, 0, 0); err != nil {
			return err
		}
	}
	var tx fsx.Txn
	if _, err := tx.Write(render.MailRelayPath, append(text, '\n'), 0o600, 0); err != nil {
		return errors.Join(fmt.Errorf("save the mail provider: %w", err), tx.Rollback())
	}
	tx.Commit()
	return nil
}

func (a *Agent) syncSiteMail(ctx context.Context, name string) error {
	unlock, err := a.locks.lock(ctx, "site:"+name)
	if err != nil {
		return err
	}
	defer unlock()
	site, err := readSite(name)
	var gone *proto.Error
	if errors.As(err, &gone) && gone.Code == "not_found" { // deleted meanwhile
		return nil
	}
	if err != nil {
		return err
	}
	input := render.SiteInput{Site: site}
	if err := addMail(&input); err != nil {
		return err
	}
	if !input.SendsMail() {
		return closeSiteMail(ctx, name)
	}
	return changePackUnits(ctx, func(tx *fsx.Txn) error { return openSiteMail(ctx, tx, input) })
}

// addMail completes the input of a site that wants to send. The first look at a new site comes before it has a user.
func addMail(in *render.SiteInput) error {
	if !in.Mail {
		return nil
	}
	in.MailRelay = hasMailRelay()
	account, err := lookupSite(in.Name)
	if errors.As(err, new(user.UnknownUserError)) {
		return nil
	}
	in.UID = account.uid
	return err
}

func openSiteMail(ctx context.Context, tx *fsx.Txn, input render.SiteInput) error {
	files, err := render.MailFiles(input)
	if err != nil {
		return err
	}
	unit, changed := render.MailSocketUnit(input.Name), false
	for _, f := range files {
		written, err := tx.Write(f.Path, []byte(f.Content), f.Mode, 0)
		if err != nil {
			return err
		}
		changed = changed || written && strings.HasPrefix(f.Path, render.UnitDir)
	}
	if changed {
		if err := systemctl(ctx, "daemon-reload"); err != nil {
			return err
		}
	}
	states, err := unitStates(ctx, unit)
	if err != nil {
		return err
	}
	if s := states[unit]; s.active && s.enabled && !changed {
		return nil
	}
	return startSiteMail(ctx, input.Name)
}

// startSiteMail first clears the path, which lies in a folder of the site: something else there would keep the socket from starting.
func startSiteMail(ctx context.Context, name string) error {
	unit := render.MailSocketUnit(name)
	if err := systemctl(ctx, "stop", "--", unit); err != nil {
		return err
	}
	socket := sitemail.SocketOf(name)
	if err := removeBelow(filepath.Dir(socket), filepath.Base(socket)); err != nil {
		return fmt.Errorf("clear the place of the socket: %w", err)
	}
	return enableAndRestart(ctx, unit)
}

func closeSiteMail(ctx context.Context, name string) error {
	unit, found := render.MailSocketUnit(name), false
	for _, path := range render.MailPaths(name) {
		found = found || exists(path)
	}
	if !found {
		return nil
	}
	if exists(render.UnitDir + unit) {
		if err := systemctl(ctx, "disable", "--now", "--", unit); err != nil {
			return err
		}
	}
	if err := systemctl(ctx, "stop", "--", render.MailInstances(name)); err != nil {
		return err
	}
	for _, path := range render.MailPaths(name) {
		if err := removeIfThere(path); err != nil {
			return err
		}
	}
	return systemctl(ctx, "daemon-reload")
}

// startMailSocket belongs to site.apply, which has written the files.
func (c *siteChange) startMailSocket(ctx context.Context) error {
	unit := render.MailSocketUnit(c.site.Name)
	if c.before[unit].active && c.before[unit].enabled && !c.changed[render.UnitDir+unit] {
		return nil
	}
	c.tx.Dirty = true
	return startSiteMail(ctx, c.site.Name)
}

func forgetMailCounts(site string) error {
	return errors.Join(removeBelow(render.MailStateParent, site), removeBelow(render.MailStateLinks, site))
}

// MailTest shows the password to the same program, in the same confinement, as a message of a site.
func (a *Agent) MailTest(ctx context.Context, in ops.MailTestIn) (out ops.MailTestOut, err error) {
	if !hasMailRelay() {
		return out, proto.Errorf("conflict", "there is no mail provider yet, or the feature is off")
	}
	job, err := json.Marshal(sitemail.TestInput{To: in.To})
	if err != nil {
		return out, err
	}
	answer := cappedBuffer{limit: 8 << 10}
	props := append([]string{"LoadCredential=" + render.MailCredential, "RuntimeMaxSec=55"}, render.MailSandbox()...)
	cmd := exec.Cmd{Bin: exec.SiteMail, Args: []string{"test"}, Stdin: bytes.NewReader(job), Stdout: &answer}
	if _, err := exec.Host(ctx, cmd, props...); err != nil {
		return out, fmt.Errorf("send the test message: %w", err)
	}
	var reply sitemail.Reply
	if err := json.Unmarshal(answer.Bytes(), &reply); err != nil {
		return out, fmt.Errorf("read the result of the test message: %w", err)
	}
	if !reply.OK {
		return out, proto.Errorf("failed", "%s", reply.Message)
	}
	return out, nil
}

func (a *Agent) MailStatus(ctx context.Context, in ops.MailStatusIn) (out ops.MailStatusOut, err error) {
	out.Sites = []ops.MailCount{}
	relay, err := os.Stat(render.MailRelayPath)
	if errors.Is(err, fs.ErrNotExist) {
		return out, nil
	}
	if err != nil {
		return out, err
	}
	sites, err := otherSites("")
	if err != nil {
		return out, err
	}
	counts := map[string]sitemail.Counts{}
	for _, site := range sites {
		if !site.Mail {
			continue
		}
		counts[site.Name] = readMailCounts(render.MailState(site.Name))
	}
	works := relay.ModTime().UnixNano()
	for _, c := range counts {
		works = max(works, c.SentAt)
	}
	for _, site := range sites {
		if c, ok := counts[site.Name]; ok {
			out.Sites = append(out.Sites, mailCount(site.Name, c, works, time.Now()))
		}
	}
	return out, nil
}

// readMailCounts keeps one damaged file from hiding the numbers of all other sites.
func readMailCounts(dir string) sitemail.Counts {
	c, err := sitemail.ReadCounts(dir)
	if err != nil {
		return sitemail.Counts{LastError: fmt.Sprintf("The messages of this site can't be counted: %v", err), ErrorAt: time.Now().UnixNano()}
	}
	return c
}

// mailCount forgets a refused sign-in once the owner has changed the account or another message went out.
func mailCount(site string, c sitemail.Counts, works int64, now time.Time) ops.MailCount {
	day := c.Day(now)
	if c.SignIn && c.ErrorAt < works {
		c.LastError = ""
	}
	return ops.MailCount{Site: site, Sent: day.Sent, Failed: day.Failed, Refused: day.Refused, LastError: c.LastError}
}
