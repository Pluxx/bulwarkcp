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
	"bulwarkcp/internal/redact"
	"bulwarkcp/internal/secrets"
	"bulwarkcp/internal/store"
	"bulwarkcp/internal/store/db"
)

// Alert is something a person should know about. Key names the cause, such as "backup:7": there is one open alert per key.
type Alert struct {
	Key      string
	Severity string // info, warning or critical
	Title    string // what is wrong, in one line
	Detail   string // what to do
	Cause    string // what exactly is wrong, for alerts that are sent again when that changes; never shown
	SiteID   *int64 // people with access to the site see it; without one only admins do
}

var severityRank = map[string]int{"info": 1, "warning": 2, "critical": 3}

// SeverityReaches reports whether a severity is at least the minimum of a channel.
func SeverityReaches(severity, minimum string) bool {
	return severityRank[severity] >= severityRank[minimum]
}

const (
	maxAlertTitle  = 300
	maxAlertDetail = 2000
)

// outsideReason is for an error that can repeat words of a site or another server. An alert is mailed in the name of the panel, and mail
// and chat programs turn addresses into links.
func outsideReason(err error) string {
	return clip(strings.Join(strings.Fields(plainAnswer(redact.Clean(err.Error()), "")), " "), 300)
}

// RaiseAlert opens an alert and sends it to the channels. Calling it again does nothing until ClearAlert, except that
// a higher severity or another cause is sent, too.
func RaiseAlert(ctx context.Context, d *Deps, a Alert) error {
	a.Title, a.Detail = clip(redact.Clean(a.Title), maxAlertTitle), clip(redact.Clean(a.Detail), maxAlertDetail)
	var id int64
	// In one step with its message: an open alert without one would keep every later message away.
	err := d.Store.Tx(ctx, func(q *db.Queries) (err error) {
		if id, err = storeAlert(ctx, q, a); err != nil || id == 0 {
			return err
		}
		return enqueueNotice(ctx, q, d.Box, a.Severity, a.Title, noticeArgs{AlertID: id}, time.Time{})
	})
	if err != nil || id == 0 {
		return err
	}
	Wake()
	return publishAlert(ctx, d, id, a.SiteID, true)
}

// storeAlert returns 0 when the alert is open already and neither becomes more severe nor has another cause.
func storeAlert(ctx context.Context, q *db.Queries, a Alert) (int64, error) {
	now := time.Now().Unix()
	open, err := q.OpenAlert(ctx, a.Key)
	switch {
	case errors.Is(err, sql.ErrNoRows):
		return q.CreateAlert(ctx, db.CreateAlertParams{Key: a.Key, Severity: a.Severity, Title: a.Title, Detail: a.Detail, Cause: a.Cause, SiteID: a.SiteID, OpenedAt: now, PushAt: now})
	case err != nil, severityRank[a.Severity] < severityRank[open.Severity], a.Severity == open.Severity && a.Cause == open.Cause:
		return 0, err
	}
	return open.ID, errors.Join(
		q.ChangeAlert(ctx, db.ChangeAlertParams{Severity: a.Severity, Title: a.Title, Detail: a.Detail, Cause: a.Cause, PushAt: now, ID: open.ID}),
		q.ForgetAlertReads(ctx, open.ID), // it is news again
	)
}

// ClearAlert closes the alert of a key, if there is one, and tells those who were told about it.
func ClearAlert(ctx context.Context, d *Deps, key string) error {
	var closed []db.Alert
	err := d.Store.Tx(ctx, func(q *db.Queries) (err error) {
		if closed, err = q.ResolveAlert(ctx, db.ResolveAlertParams{ResolvedAt: time.Now().Unix(), Key: key}); err != nil {
			return err
		}
		for _, a := range closed {
			if a.Notified == 0 {
				continue
			}
			if err := enqueueNotice(ctx, q, d.Box, a.Severity, a.Title, noticeArgs{AlertID: a.ID, Resolved: true}, time.Time{}); err != nil {
				return err
			}
		}
		return nil
	})
	if err != nil || len(closed) == 0 {
		return err
	}
	Wake()
	var problems []error
	for _, a := range closed {
		problems = append(problems, publishAlert(ctx, d, a.ID, a.SiteID, false))
	}
	return errors.Join(problems...)
}

// clearStaleAlerts closes the open alerts below a prefix that keep doesn't want.
func clearStaleAlerts(ctx context.Context, d *Deps, prefix string, keep func(name string) bool) error {
	open, err := d.Store.OpenAlertsBelow(ctx, prefix)
	if err != nil {
		return err
	}
	for _, a := range open {
		if !keep(strings.TrimPrefix(a.Key, prefix)) {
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

// enqueueNotice leaves it to the caller to wake the worker, after its transaction.
func enqueueNotice(ctx context.Context, q *db.Queries, box *secrets.Box, severity, title string, a noticeArgs, after time.Time) error {
	channels, err := q.ListChannels(ctx)
	if err != nil {
		return err
	}
	for _, c := range channels {
		if c.Enabled != 0 && SeverityReaches(severity, c.MinSeverity) {
			_, err := Enqueue(ctx, q, box, Spec{Kind: "alert.notify", Title: "Send alert: " + title, Lock: "alerts", Actor: "system", Args: a, After: after})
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
	stored := context.WithoutCancel(ctx) // the end of the worker stops only the sending
	alert, err := r.Store.GetAlert(stored, a.AlertID)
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
	if a.Resolved && a.Attempt > 0 {
		if _, err := r.Store.OpenAlert(stored, alert.Key); err == nil { // people have heard of the new one by now
			r.Result = "The problem came back before the message was sent."
			return nil
		} else if !errors.Is(err, sql.ErrNoRows) {
			return err
		}
	}
	if alert.Held != 0 { // it goes out now, or is held again
		if err := r.Store.ReleaseAlert(stored, alert.ID); err != nil {
			return err
		}
	}
	if held, err := holdIfMuted(stored, r, alert, a.Resolved); held || err != nil {
		return err
	}
	channels, err := r.Store.ListChannels(stored)
	if err != nil {
		return err
	}
	m := notify.Message{Title: alert.Title, Text: alert.Detail, Severity: alert.Severity, Server: ServerName(stored, r.Store), Resolved: a.Resolved, At: time.Now()}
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
		if err := r.Store.SetAlertNotified(stored, alert.ID); err != nil {
			return err
		}
	}
	if len(failed) == 0 {
		return nil
	}
	a.Channels = failed
	if stopping(ctx) { // the next worker sends the rest
		return errors.Join(ctx.Err(), enqueueNotice(stored, r.Store.Queries, r.Box, alert.Severity, alert.Title, a, time.Time{}))
	}
	if ctx.Err() != nil {
		return ctx.Err()
	}
	if a.Attempt < len(noticeDelays) {
		after := time.Now().Add(noticeDelays[a.Attempt])
		a.Attempt++
		if err := enqueueNotice(ctx, r.Store.Queries, r.Box, alert.Severity, alert.Title, a, after); err != nil {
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
	if err != nil && ctx.Err() != nil { // says nothing about the channel
		return err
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
