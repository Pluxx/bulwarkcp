package jobs

import (
	"context"
	"database/sql"
	"errors"
	"os"
	"slices"
	"strconv"
	"strings"
	"time"

	"bulwarkcp/internal/events"
	"bulwarkcp/internal/notify"
	"bulwarkcp/internal/store"
	"bulwarkcp/internal/store/db"
)

// Alert is something a person should know about. Key names the cause, such as "backup:7": there is one open alert per key.
type Alert struct {
	Key      string
	Severity string // info, warning or critical
	Title    string // what is wrong, in one line
	Detail   string // what to do
	SiteID   *int64 // people with access to the site see it; without one only admins do
}

var severityRank = map[string]int{"info": 1, "warning": 2, "critical": 3}

// SeverityReaches reports whether a severity is at least the minimum of a channel.
func SeverityReaches(severity, minimum string) bool {
	return severityRank[severity] >= severityRank[minimum]
}

// RaiseAlert opens an alert and sends it to the channels. Calling it again does nothing until ClearAlert, except that
// a higher severity is sent, too.
func RaiseAlert(ctx context.Context, d *Deps, a Alert) error {
	open, err := d.Store.OpenAlert(ctx, a.Key)
	switch {
	case errors.Is(err, sql.ErrNoRows):
		open.ID, err = d.Store.CreateAlert(ctx, db.CreateAlertParams{Key: a.Key, Severity: a.Severity, Title: a.Title, Detail: a.Detail, SiteID: a.SiteID, OpenedAt: time.Now().Unix()})
		if store.IsUnique(err) { // someone else was faster
			return nil
		}
	case err == nil && severityRank[a.Severity] <= severityRank[open.Severity]:
		return nil
	case err == nil:
		err = d.Store.ChangeAlert(ctx, db.ChangeAlertParams{Severity: a.Severity, Title: a.Title, Detail: a.Detail, ID: open.ID})
	}
	if err != nil {
		return err
	}
	return errors.Join(publishAlert(ctx, d, open.ID, a.SiteID, true), enqueueNotice(ctx, d, a.Severity, a.Title, noticeArgs{AlertID: open.ID}, time.Time{}))
}

// ClearAlert closes the alert of a key, if there is one, and tells those who were told about it.
func ClearAlert(ctx context.Context, d *Deps, key string) error {
	rows, err := d.Store.ResolveAlert(ctx, db.ResolveAlertParams{ResolvedAt: time.Now().Unix(), Key: key})
	if err != nil {
		return err
	}
	var problems []error
	for _, a := range rows {
		problems = append(problems, publishAlert(ctx, d, a.ID, a.SiteID, false))
		if a.Notified != 0 {
			problems = append(problems, enqueueNotice(ctx, d, a.Severity, a.Title, noticeArgs{AlertID: a.ID, Resolved: true}, time.Time{}))
		}
	}
	return errors.Join(problems...)
}

// clearStaleAlerts closes the open alerts below a prefix that keep doesn't want.
func clearStaleAlerts(ctx context.Context, d *Deps, prefix string, keep func(name string) bool) error {
	open, err := d.Store.ListAlerts(ctx, 1)
	if err != nil {
		return err
	}
	for _, a := range open {
		if name, ok := strings.CutPrefix(a.Key, prefix); ok && !keep(name) {
			if err := ClearAlert(ctx, d, a.Key); err != nil {
				return err
			}
		}
	}
	return nil
}

func publishAlert(ctx context.Context, d *Deps, id int64, siteID *int64, open bool) error {
	return events.Publish(ctx, d.Store, events.Event{Type: "alert", SiteID: siteID, AdminOnly: siteID == nil, Data: map[string]any{"id": id, "open": open}})
}

type noticeArgs struct {
	AlertID  int64   `json:"alert_id"`
	Resolved bool    `json:"resolved"`
	Channels []int64 `json:"channels"` // empty: all that want this severity
	Attempt  int     `json:"attempt"`
}

// noticeDelays are the pauses before a channel that failed is tried again.
var noticeDelays = []time.Duration{time.Minute, 10 * time.Minute}

func enqueueNotice(ctx context.Context, d *Deps, severity, title string, a noticeArgs, after time.Time) error {
	channels, err := d.Store.ListChannels(ctx)
	if err != nil {
		return err
	}
	for _, c := range channels {
		if c.Enabled != 0 && SeverityReaches(severity, c.MinSeverity) {
			_, err := Enqueue(ctx, d.Store.Queries, d.Box, Spec{Kind: "alert.notify", Title: "Send alert: " + title, Lock: "alerts", Actor: "system", Args: a, After: after})
			if err == nil {
				Wake()
			}
			return err
		}
	}
	return nil
}

func ChannelLabel(id int64) string { return "channels:" + strconv.FormatInt(id, 10) + ":config" }

// ServerName is how messages call this server.
func ServerName(ctx context.Context, s *store.Store) string {
	if name, err := s.Setting(ctx, "hostname"); err == nil && name != "" {
		return name
	}
	name, _ := os.Hostname()
	return name
}

func sendNotice(ctx context.Context, r *Run, a noticeArgs) error {
	alert, err := r.Store.GetAlert(ctx, a.AlertID)
	if errors.Is(err, sql.ErrNoRows) {
		return nil
	}
	if err != nil {
		return err
	}
	if !a.Resolved && alert.ResolvedAt != 0 {
		r.Result = "The problem was solved before the message was sent."
		return nil
	}
	channels, err := r.Store.ListChannels(ctx)
	if err != nil {
		return err
	}
	m := notify.Message{Title: alert.Title, Text: alert.Detail, Severity: alert.Severity, Server: ServerName(ctx, r.Store), Resolved: a.Resolved, At: time.Now()}
	var failed []int64
	for _, c := range channels {
		if c.Enabled == 0 || !SeverityReaches(alert.Severity, c.MinSeverity) || (len(a.Channels) > 0 && !slices.Contains(a.Channels, c.ID)) {
			continue
		}
		if err := sendTo(ctx, r, c, m); err != nil {
			r.Printf("%s: %s", c.Name, err)
			failed = append(failed, c.ID)
			continue
		}
		r.Printf("%s: sent", c.Name)
		if err := r.Store.SetAlertNotified(ctx, alert.ID); err != nil {
			return err
		}
	}
	if len(failed) == 0 || ctx.Err() != nil {
		return ctx.Err()
	}
	if a.Attempt < len(noticeDelays) {
		next := noticeArgs{AlertID: a.AlertID, Resolved: a.Resolved, Channels: failed, Attempt: a.Attempt + 1}
		if err := enqueueNotice(ctx, r.Deps, alert.Severity, alert.Title, next, time.Now().Add(noticeDelays[a.Attempt])); err != nil {
			return err
		}
		return errors.New("some channels could not be reached; the panel tries them again")
	}
	return errors.New("some channels could not be reached; check their settings")
}

// sendMessage is replaced in tests.
var sendMessage = notify.Sender{}.Send

func sendTo(ctx context.Context, r *Run, c db.Channel, m notify.Message) error {
	var config notify.Config
	err := r.Box.OpenJSON(ChannelLabel(c.ID), c.ConfigEnc, &config)
	if err == nil {
		err = sendMessage(ctx, c.Kind, config, m)
	}
	text := ""
	if err != nil {
		text = err.Error()
	}
	if text != c.LastError {
		if err := r.Store.SetChannelError(context.WithoutCancel(ctx), db.SetChannelErrorParams{LastError: text, ID: c.ID}); err != nil {
			return err
		}
	}
	return err
}

func init() { Handle("alert.notify", sendNotice) }
