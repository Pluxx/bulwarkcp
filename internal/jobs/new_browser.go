package jobs

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"slices"
	"strconv"
	"strings"
	"time"

	"bulwarkcp/internal/auth"
	"bulwarkcp/internal/store/db"
)

const (
	// NewBrowserTopic is the kind of the alerts about sign-ins with a browser that the panel doesn't know.
	NewBrowserTopic = "new-browser"

	browserRepeat = time.Hour // the same browser at the same place is told once in this time
	browserMost   = 5         // sign-ins in that time; whoever has a password must not flood the channels
	browserAlert  = 3 * 24 * time.Hour
)

// NewBrowserKey names the alert of an account. The person sees it, too.
func NewBrowserKey(userID int64) string {
	return NewBrowserTopic + ":" + strconv.FormatInt(userID, 10)
}

// BrowserSignIn is one sign-in with an unknown browser. The alert keeps the last ones as its cause.
type BrowserSignIn struct {
	At      int64  `json:"at"`
	Browser string `json:"browser"` // rough, such as "Firefox on Linux"
	Place   string `json:"place"`   // as people read it
	Source  string `json:"source"`  // groups addresses of one line
}

func (b BrowserSignIn) line() string {
	return b.Browser + " " + b.Place + " at " + time.Unix(b.At, 0).Format("2006-01-02 15:04 MST")
}

// TellNewBrowser raises the alert of an account, or adds the sign-in to the one that is open. It names the address, because
// people choose their names.
func TellNewBrowser(ctx context.Context, d *Deps, user db.User, in BrowserSignIn) error {
	open, err := d.Store.OpenAlert(ctx, NewBrowserKey(user.ID))
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return err
	}
	recent := slices.DeleteFunc(browserSignIns(open.Cause), func(b BrowserSignIn) bool { return b.At <= in.At-int64(browserRepeat.Seconds()) })
	told := slices.ContainsFunc(recent, func(b BrowserSignIn) bool { return b.Browser == in.Browser && b.Source == in.Source })
	if told || len(recent) >= browserMost {
		return nil
	}
	recent = append(recent, in)
	cause, err := json.Marshal(recent)
	if err != nil {
		return err
	}
	lines := make([]string, len(recent))
	for i, b := range recent {
		lines[i] = b.line()
	}
	severity := "info"
	if auth.Role(user.Role).Has(auth.RoleAdmin) {
		severity = "warning"
	}
	return RaiseAlert(ctx, d, Alert{
		Key: NewBrowserKey(user.ID), Severity: severity, Title: user.Email + " signed in with a new browser", Cause: string(cause),
		Detail: strings.Join(lines, "; ") + ". If this wasn't " + user.Email + ", change the password under Account, which signs out all other browsers, and check the second factor there. An admin can disable the account under Users.",
	})
}

func browserSignIns(cause string) (out []BrowserSignIn) {
	_ = json.Unmarshal([]byte(cause), &out) // ours, or empty
	return out
}

// endBrowserAlerts closes them after some days. The channels hear nothing of that, because nothing was solved.
func endBrowserAlerts(ctx context.Context, d *Deps, now time.Time) error {
	open, err := d.Store.ListAlerts(ctx, 1)
	if err != nil {
		return err
	}
	for _, a := range open {
		if TopicOfAlert(a.Key).Kind != NewBrowserTopic {
			continue
		}
		last := a.OpenedAt
		for _, b := range browserSignIns(a.Cause) {
			last = max(last, b.At)
		}
		if now.Sub(time.Unix(last, 0)) < browserAlert {
			continue
		}
		if err := EndBrowserAlert(ctx, d, a.Key); err != nil {
			return err
		}
	}
	return nil
}

// EndBrowserAlert closes one without a message.
func EndBrowserAlert(ctx context.Context, d *Deps, key string) error {
	closed, err := d.Store.ResolveAlert(ctx, db.ResolveAlertParams{ResolvedAt: time.Now().Unix(), Key: key})
	if err != nil {
		return err
	}
	for _, a := range closed {
		if err := publishAlert(ctx, d, a.ID, a.SiteID, false); err != nil {
			return err
		}
	}
	return nil
}

func init() {
	Every("sign-in alerts", time.Hour, func(ctx context.Context, d *Deps) error { return endBrowserAlerts(ctx, d, time.Now()) })
}
