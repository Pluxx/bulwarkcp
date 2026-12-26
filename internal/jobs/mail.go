package jobs

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"bulwarkcp/internal/agent/ops"
	"bulwarkcp/internal/features"
	"bulwarkcp/internal/siteconf"
	"bulwarkcp/internal/sitemail"
	"bulwarkcp/internal/store/db"
)

const (
	mailFeature     = "mail"
	mailApplyJob    = "mail.apply"
	mailSignInAlert = "mail:signin"
	mailLimitAlert  = "mail-limit:" // plus the name of the site

	// MailPasswordLabel binds the sealed password of the mail provider to its place.
	MailPasswordLabel = "mail_relay:password" //nolint:gosec // a label, not a password
)

// MailApplySpec has the lock of feature.set, so that both see what the other did.
func MailApplySpec() Spec {
	return Spec{Kind: mailApplyJob, Title: "Change the mail provider of the sites", Lock: "system", Args: struct{}{}}
}

func applyMail(ctx context.Context, r *Run, _ struct{}) error {
	if !features.Enabled(ctx, r.Store, mailFeature) {
		r.Result = "Not applied: mail for sites is switched off."
		return nil
	}
	return pushMail(ctx, r)
}

// pushMail hands the stored provider to the agent. Without one there is nothing to do yet.
func pushMail(ctx context.Context, r *Run) error {
	d := r.Deps
	relay, err := d.Store.GetMailRelay(ctx)
	if errors.Is(err, sql.ErrNoRows) {
		return nil
	}
	if err != nil {
		return err
	}
	in := ops.MailApplyIn{Enabled: true, Host: relay.Host, Port: int(relay.Port), Security: relay.Security, Username: relay.Username,
		Sender: relay.Sender, HourlyLimit: int(relay.HourlyLimit)}
	if len(relay.PasswordEnc) > 0 {
		password, err := d.Box.Open(MailPasswordLabel, relay.PasswordEnc)
		if err != nil {
			return fmt.Errorf("open the password of the mail provider: %w", err)
		}
		in.Password = string(password)
	}
	done, err := d.Agent.MailApply(ctx, in)
	if err != nil {
		return fmt.Errorf("set up mail for the sites: %w", err)
	}
	if len(done.Failed) > 0 {
		r.Result = "These sites can't send yet: " + strings.Join(done.Failed, ", ") + ". The log says why. Save their settings to try again."
	}
	return nil
}

func switchOnMail(ctx context.Context, r *Run) error {
	err := pushMail(ctx, r)
	if err == nil {
		return nil
	}
	_, undo := r.Agent.MailApply(context.WithoutCancel(ctx), ops.MailApplyIn{})
	return errors.Join(err, undo)
}

// switchOffMail leaves the settings, with the sealed password, in the panel's database for the next time.
func switchOffMail(ctx context.Context, r *Run) error {
	if _, err := r.Agent.MailApply(ctx, ops.MailApplyIn{}); err != nil {
		return fmt.Errorf("mail for sites stays on: %w", err)
	}
	return errors.Join(ClearAlert(ctx, r.Deps, mailSignInAlert), clearStaleAlerts(ctx, r.Deps, mailLimitAlert, func(string) bool { return false }))
}

func checkMail(ctx context.Context, d *Deps) error {
	if !features.Enabled(ctx, d.Store, mailFeature) {
		return nil
	}
	sites, err := d.Store.ListSites(ctx)
	if err != nil {
		return err
	}
	syncMailNames(ctx, d, sites) // also when the numbers below can't be read
	status, err := d.Agent.MailStatus(ctx, ops.MailStatusIn{})
	if err != nil {
		return err
	}
	if len(status.Sites) == 0 {
		return reapplyMail(ctx, d, sites)
	}
	if err := alertSignIn(ctx, d, status.Sites); err != nil {
		return err
	}
	return alertMailLimits(ctx, d, status.Sites, sites)
}

// reapplyMail helps a server that lost its settings, as after a restore of the panel on another one.
func reapplyMail(ctx context.Context, d *Deps, sites []db.Site) error {
	if _, err := d.Store.GetMailRelay(ctx); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return nil
		}
		return err
	}
	if !slices.ContainsFunc(sites, sendsMail) {
		return nil
	}
	waiting, err := d.Store.CountQueuedJobsOfKind(ctx, mailApplyJob)
	if err != nil || waiting > 0 {
		return err
	}
	spec := MailApplySpec()
	spec.Actor = "system"
	if _, err = Enqueue(ctx, d.Store.Queries, d.Box, spec); err == nil {
		Wake()
	}
	return err
}

// mailNote is what a site was last told to send as, and the last try to tell it something else.
type mailNote struct {
	Applied *string `json:"applied"` // nil: never
	Tried   string  `json:"tried"`
	TriedAt int64   `json:"tried_at"`
}

const mailRetry = 24 * time.Hour // for a site that always fails

func mailNoteKey(siteID int64) string { return fmt.Sprintf("mail-names:%d", siteID) }

func readMailNote(ctx context.Context, q *db.Queries, siteID int64) (note mailNote, err error) {
	text, err := q.GetSetting(ctx, mailNoteKey(siteID))
	if errors.Is(err, sql.ErrNoRows) {
		return note, nil
	}
	if err != nil {
		return note, err
	}
	return note, json.Unmarshal([]byte(text), &note)
}

func writeMailNote(ctx context.Context, q *db.Queries, siteID int64, note mailNote) error {
	text, err := json.Marshal(note)
	if err != nil {
		return err
	}
	return q.SetSetting(ctx, db.SetSettingParams{Key: mailNoteKey(siteID), Value: string(text)})
}

// mailApplied is for ApplySite, once the server has the names.
func mailApplied(ctx context.Context, d *Deps, siteID int64, site ops.Site) error {
	if !site.Mail {
		return nil
	}
	names := strings.Join(site.MailDomains, " ")
	return writeMailNote(ctx, d.Store.Queries, siteID, mailNote{Applied: &names})
}

// syncMailNames notices what no change of a site does: a certificate that ran out, and a site that was given to somebody or taken away.
func syncMailNames(ctx context.Context, d *Deps, sites []db.Site) {
	for _, site := range sites {
		if err := syncNamesOf(ctx, d, site, time.Now()); err != nil && ctx.Err() == nil {
			d.Log.Warn("sender names of a site", "site", site.ID, "error", err)
		}
	}
}

func syncNamesOf(ctx context.Context, d *Deps, site db.Site, now time.Time) error {
	if site.State != "active" && site.State != "failed" { // a failed one keeps sending
		return nil
	}
	c, err := siteconf.Parse(site)
	if err != nil || c.Mail == nil || !*c.Mail {
		return err
	}
	started := false
	err = d.Store.Tx(ctx, func(q *db.Queries) error {
		list, err := siteconf.MailDomains(ctx, q, site, c, now)
		if err != nil {
			return err
		}
		note, err := readMailNote(ctx, q, site.ID)
		if err != nil {
			return err
		}
		names := strings.Join(list, " ")
		if note.Applied != nil && *note.Applied == names {
			return nil
		}
		if note.TriedAt != 0 && note.Tried == names && now.Sub(time.Unix(note.TriedAt, 0)) < mailRetry {
			return nil
		}
		note.Tried, note.TriedAt = names, now.Unix()
		if err := writeMailNote(ctx, q, site.ID, note); err != nil {
			return err
		}
		_, err = Enqueue(ctx, q, d.Box, Spec{Kind: "site.apply", Title: "Update the sender names of " + site.Name, Lock: SiteLock(site.ID),
			Actor: "system", SiteID: &site.ID, Args: SiteArgs{SiteID: site.ID}})
		started = err == nil
		return err
	})
	if err == nil && started {
		Wake()
	}
	return err
}

func sendsMail(site db.Site) bool {
	c, err := siteconf.Parse(site)
	return err == nil && site.State == "active" && c.Mail != nil && *c.Mail
}

func alertSignIn(ctx context.Context, d *Deps, counts []ops.MailCount) error {
	i := slices.IndexFunc(counts, func(c ops.MailCount) bool { return strings.HasPrefix(c.LastError, sitemail.SignInFailed) })
	if i < 0 {
		return ClearAlert(ctx, d, mailSignInAlert)
	}
	return RaiseAlert(ctx, d, Alert{
		Key: mailSignInAlert, Severity: "warning", Title: "The mail provider refuses the sign-in",
		Detail: "Messages of the sites are not sent. Check the user name and password under System, Mail. " + counts[i].LastError,
	})
}

func alertMailLimits(ctx context.Context, d *Deps, counts []ops.MailCount, sites []db.Site) error {
	over := map[string]bool{}
	for _, c := range counts {
		if c.Refused == 0 {
			continue
		}
		over[c.Site] = true
		alert := Alert{
			Key: mailLimitAlert + c.Site, Severity: "warning", Title: "The site " + c.Site + " reached its limit of messages",
			Detail: "Messages were refused in the last 24 hours. If the site doesn't send that many on purpose, somebody may be using one of its forms, or have broken into it.",
		}
		if i := slices.IndexFunc(sites, func(s db.Site) bool { return s.Name == c.Site && s.State != "trashed" }); i >= 0 {
			alert.SiteID = &sites[i].ID
		}
		if err := RaiseAlert(ctx, d, alert); err != nil {
			return err
		}
	}
	return clearStaleAlerts(ctx, d, mailLimitAlert, func(site string) bool { return over[site] })
}

func init() {
	Handle(mailApplyJob, applyMail)
	duringPurge = append(duringPurge, func(ctx context.Context, r *Run, site db.Site) error {
		return r.Store.DeleteMailNote(ctx, mailNoteKey(site.ID))
	})
	Every("mail", 10*time.Minute, checkMail)
}
