package jobs

import (
	"cmp"
	"context"
	"database/sql"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"sync"
	"time"

	"bulwarkcp/internal/agent/ops"
	"bulwarkcp/internal/coding"
	"bulwarkcp/internal/features"
	"bulwarkcp/internal/push"
	"bulwarkcp/internal/secrets"
	"bulwarkcp/internal/store"
	"bulwarkcp/internal/store/db"
)

const (
	pushKeyName = "push_key"
	PushLabel   = "push_target"
	pushLife    = time.Hour        // a browser that comes back later sees no old calls
	signalPause = 30 * time.Second // an agent that rings without end doesn't flood anybody
)

// PushKey is the key of this panel for push services. It is made when somebody first needs it.
func PushKey(ctx context.Context, s *store.Store, box *secrets.Box) (key []byte, err error) {
	err = s.Tx(ctx, func(q *db.Queries) error {
		text, err := q.GetSetting(ctx, pushKeyName)
		if err == nil {
			sealed, err := base64.StdEncoding.DecodeString(text)
			if err != nil {
				return err
			}
			key, err = box.Open(pushKeyName, sealed)
			return err
		}
		if !errors.Is(err, sql.ErrNoRows) {
			return err
		}
		if key, err = push.NewKey(); err != nil {
			return err
		}
		return q.SetSetting(ctx, db.SetSettingParams{Key: pushKeyName, Value: base64.StdEncoding.EncodeToString(box.Seal(pushKeyName, key))})
	})
	return key, err
}

// calling are the awake consoles whose program asks for a person, and nobody was told yet.
func calling(ctx context.Context, d *Deps, now time.Time) ([]db.CodingConsole, map[int64]int64, error) {
	out, err := d.Agent.CodingStatus(ctx, ops.CodingStatusIn{})
	if err != nil {
		return nil, nil, err
	}
	since := map[int64]int64{}
	for _, c := range out.Consoles {
		since[c.ID] = c.WaitingAt
	}
	all, err := d.Store.ListConsoles(ctx)
	var found []db.CodingConsole
	for _, c := range all {
		if since[c.ID] > c.SignaledAt && now.Unix()-c.SignaledAt >= int64(signalPause.Seconds()) {
			found = append(found, c)
		}
	}
	return found, since, err
}

func agentsCall(ctx context.Context, d *Deps) (bool, error) {
	if !features.Enabled(ctx, d.Store, codingFeature) {
		return false, nil
	}
	browsers, err := browsersFor(ctx, d, wantsAgents)
	if err != nil || len(browsers) == 0 {
		return false, err
	}
	found, _, err := calling(ctx, d, time.Now())
	return len(found) > 0, err
}

const pushTries = 3

// pushPause is shorter in tests.
var pushPause = 3 * time.Second

// sendPush is replaced in tests.
var sendPush = func(ctx context.Context, key []byte, to push.Target, text []byte) error {
	return push.NewSender(key).Send(ctx, to, text, pushLife)
}

// pushCall is what web/static/sw.js reads.
type pushCall struct {
	Title string `json:"title"`
	Text  string `json:"text"`
	Tag   string `json:"tag"` // a newer one with the same tag replaces it
	Page  string `json:"page"`
	Quiet bool   `json:"quiet"` // not while somebody has the panel in front of them
	// Only for consoles:
	Console int64 `json:"console,omitempty"`
	First   bool  `json:"first,omitempty"` // of its workspace: the address of the page doesn't name that one
}

func passCallsOn(ctx context.Context, d *Deps) error {
	now := time.Now()
	found, since, err := calling(ctx, d, now)
	if err != nil {
		return err
	}
	browsers, err := browsersFor(ctx, d, wantsAgents)
	if err != nil {
		return err
	}
	all, err := d.Store.ListConsoles(ctx)
	if err != nil {
		return err
	}
	first := map[int64]int64{}
	for _, c := range slices.Backward(all) {
		first[c.WorkspaceID] = c.ID
	}
	key, err := PushKey(ctx, d.Store, d.Box)
	if err != nil {
		return err
	}
	var problems []error
	for _, c := range found {
		// First, so that a push service that hangs doesn't lead to a second call.
		if n, err := d.Store.SignalConsole(ctx, db.SignalConsoleParams{At: max(now.Unix(), since[c.ID]), ID: c.ID}); err != nil || n == 0 {
			problems = append(problems, err)
			continue
		}
		w, err := d.Store.GetWorkspace(ctx, c.WorkspaceID)
		if err != nil {
			problems = append(problems, err)
			continue
		}
		tool, _ := coding.Find(c.Tool)
		call := pushCall{
			Title: cmp.Or(c.Title, tool.Name) + " · " + w.Name, Tag: fmt.Sprintf("console-%d", c.ID),
			Page: fmt.Sprintf("/coding/%d?console=%d", w.ID, c.ID), Console: c.ID, First: first[c.WorkspaceID] == c.ID,
		}
		problems = append(problems, callBrowsers(ctx, d, key, browsers, func(b browser) *pushCall {
			own := call
			own.Text = b.PushSubscription.Text
			return &own
		}))
	}
	return errors.Join(problems...)
}

// callBrowsers sends to all at the same time: one push service that hangs must not hold up the others. No call: not for this one.
func callBrowsers(ctx context.Context, d *Deps, key []byte, browsers []browser, call func(browser) *pushCall) error {
	problems := make([]error, len(browsers))
	var all sync.WaitGroup
	for i, b := range browsers {
		if own := call(b); own != nil {
			all.Go(func() { problems[i] = callBrowser(ctx, d, key, b.PushSubscription, *own) })
		}
	}
	all.Wait()
	return errors.Join(problems...)
}

func callBrowser(ctx context.Context, d *Deps, key []byte, b db.PushSubscription, call pushCall) error {
	var target push.Target
	if err := d.Box.OpenJSON(PushLabel, b.TargetEnc, &target); err != nil {
		return err
	}
	text, err := json.Marshal(call)
	if err != nil {
		return err
	}
	for try := range pushTries {
		if try > 0 {
			select {
			case <-ctx.Done():
				return err
			case <-time.After(pushPause):
			}
		}
		if err = sendPush(ctx, key, target, text); err == nil {
			return nil
		}
		if errors.Is(err, push.ErrGone) {
			return d.Store.ForgetPushSubscription(ctx, b.ID)
		}
	}
	return err
}

type browser = db.ListAdminPushSubscriptionsRow

func wantsAgents(b db.PushSubscription) bool { return b.Agents != 0 }

func browsersFor(ctx context.Context, d *Deps, wants func(db.PushSubscription) bool) ([]browser, error) {
	all, err := d.Store.ListAdminPushSubscriptions(ctx)
	return slices.DeleteFunc(all, func(b browser) bool { return !wants(b.PushSubscription) }), err
}

// News of alerts and jobs isn't for browsers that signed in or came back after it: they show it in the panel.
func hearsOf(b db.PushSubscription, at int64) bool { return at == afterMute || b.CreatedAt <= at }

// afterMute marks an alert that was muted when it came. The end of the mute is news for every browser.
const afterMute = -1

func wantsNews(b db.PushSubscription) bool { return b.Alerts != 0 || b.Jobs != 0 }

const (
	longJob = 20 * time.Second
	jobNews = 10 * time.Minute // afterwards nobody waits for it any more
)

func newsWaits(ctx context.Context, d *Deps) (bool, error) {
	browsers, err := browsersFor(ctx, d, wantsNews)
	if err != nil || len(browsers) == 0 {
		return false, err
	}
	alerts, err := alertsToPush(ctx, d)
	if err != nil || len(alerts) > 0 {
		return len(alerts) > 0, err
	}
	jobs, err := jobsToPush(ctx, d)
	return len(jobs) > 0, err
}

func jobsToPush(ctx context.Context, d *Deps) ([]db.Job, error) {
	return d.Store.JobsToPush(ctx, db.JobsToPushParams{After: time.Now().Add(-jobNews).Unix(), Seconds: int64(longJob.Seconds())})
}

// alertsToPush leaves out what is muted. It is sent when the mute ends, if it is still open then.
func alertsToPush(ctx context.Context, d *Deps) ([]db.Alert, error) {
	all, err := d.Store.AlertsToPush(ctx)
	if err != nil {
		return nil, err
	}
	var found []db.Alert
	for _, a := range all {
		muted, err := isMuted(ctx, d.Store.Queries, a, time.Now())
		if err != nil {
			return nil, err
		}
		if !muted {
			found = append(found, a)
		} else if a.PushAt != afterMute {
			if _, err := d.Store.SetAlertPush(ctx, db.SetAlertPushParams{PushAt: afterMute, ID: a.ID, Was: a.PushAt}); err != nil {
				return nil, err
			}
		}
	}
	return found, nil
}

func passNewsOn(ctx context.Context, d *Deps) error {
	browsers, err := browsersFor(ctx, d, wantsNews)
	if err != nil {
		return err
	}
	alerts, err := alertsToPush(ctx, d)
	if err != nil {
		return err
	}
	jobs, err := jobsToPush(ctx, d)
	if err != nil {
		return err
	}
	key, err := PushKey(ctx, d.Store, d.Box)
	if err != nil {
		return err
	}
	var problems []error
	for _, a := range alerts {
		// First here as well, see passCallsOn. No row: it changed just now, and the next round sends the new text.
		if n, err := d.Store.SetAlertPush(ctx, db.SetAlertPushParams{ID: a.ID, Was: a.PushAt}); err != nil || n == 0 || !SeverityReaches(a.Severity, "warning") {
			problems = append(problems, err)
			continue
		}
		call := pushCall{Title: a.Title, Text: ServerName(ctx, d.Store), Tag: fmt.Sprintf("alert-%d", a.ID), Page: "/monitoring/alerts"}
		problems = append(problems, callBrowsers(ctx, d, key, browsers, func(b browser) *pushCall {
			if b.PushSubscription.Alerts == 0 || !hearsOf(b.PushSubscription, a.PushAt) {
				return nil
			}
			return &call
		}))
	}
	for _, j := range jobs {
		if n, err := d.Store.SetJobPushed(ctx, j.ID); err != nil || n == 0 {
			problems = append(problems, err)
			continue
		}
		problems = append(problems, callBrowsers(ctx, d, key, browsers, func(b browser) *pushCall {
			if b.PushSubscription.Jobs == 0 || b.UserID != *j.UserID || !hearsOf(b.PushSubscription, j.FinishedAt) {
				return nil
			}
			call := pushCall{Title: j.Title, Text: b.PushSubscription.DoneText, Tag: fmt.Sprintf("job-%d", j.ID), Page: fmt.Sprintf("/jobs?job=%d", j.ID), Quiet: true}
			if j.State == "failed" {
				call.Text = b.PushSubscription.FailedText
			}
			return &call
		}))
	}
	return errors.Join(problems...)
}

func init() {
	EveryApart("calls of coding agents", 10*time.Second, agentsCall, passCallsOn)
	EveryApart("notifications in browsers", 10*time.Second, newsWaits, passNewsOn)
}
