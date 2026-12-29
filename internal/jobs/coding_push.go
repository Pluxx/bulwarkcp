package jobs

import (
	"cmp"
	"context"
	"database/sql"
	"encoding/base64"
	"encoding/json"
	"errors"
	"slices"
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
	browsers, err := d.Store.ListAdminPushSubscriptions(ctx)
	if err != nil || len(browsers) == 0 {
		return false, err
	}
	found, _, err := calling(ctx, d, time.Now())
	return len(found) > 0, err
}

// sendPush is replaced in tests.
var sendPush = func(ctx context.Context, key []byte, to push.Target, text []byte) error {
	return push.NewSender(key).Send(ctx, to, text, pushLife)
}

// pushCall is what web/static/sw.js reads.
type pushCall struct {
	Title     string `json:"title"`
	Text      string `json:"text"`
	Workspace int64  `json:"workspace"`
	Console   int64  `json:"console"`
	First     bool   `json:"first"` // of its workspace: the address of the page doesn't name that one
}

func passCallsOn(ctx context.Context, d *Deps) error {
	now := time.Now()
	found, since, err := calling(ctx, d, now)
	if err != nil {
		return err
	}
	browsers, err := d.Store.ListAdminPushSubscriptions(ctx)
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
		call := pushCall{Title: cmp.Or(c.Title, tool.Name) + " · " + w.Name, Workspace: w.ID, Console: c.ID, First: first[c.WorkspaceID] == c.ID}
		for _, b := range browsers {
			problems = append(problems, callBrowser(ctx, d, key, b, call))
		}
	}
	return errors.Join(problems...)
}

func callBrowser(ctx context.Context, d *Deps, key []byte, b db.PushSubscription, call pushCall) error {
	var target push.Target
	if err := d.Box.OpenJSON(PushLabel, b.TargetEnc, &target); err != nil {
		return err
	}
	call.Text = b.Text
	text, err := json.Marshal(call)
	if err != nil {
		return err
	}
	err = sendPush(ctx, key, target, text)
	if errors.Is(err, push.ErrGone) {
		return d.Store.ForgetPushSubscription(ctx, b.ID)
	}
	return err
}

func init() { EveryApart("calls of coding agents", 10*time.Second, agentsCall, passCallsOn) }
