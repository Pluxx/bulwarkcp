package jobs

import (
	"context"
	"encoding/json"
	"errors"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"bulwarkcp/internal/features"
	"bulwarkcp/internal/push"
	"bulwarkcp/internal/store/db"
)

func TestAgentsCallOnce(t *testing.T) {
	r, agent := newRun(t)
	w := newWorkspace(t, r, "demo")
	c, err := r.Store.CreateConsole(t.Context(), db.CreateConsoleParams{WorkspaceID: w.ID, Tool: "claude-code", Folder: ".", CreatedAt: 1})
	if err != nil {
		t.Fatal(err)
	}
	if err := features.Set(t.Context(), r.Store, codingFeature, true); err != nil {
		t.Fatal(err)
	}
	agent.on("coding.status", func(map[string]any) (any, error) {
		return map[string]any{"consoles": []any{map[string]any{"id": c.ID, "workspace": "demo", "waiting_at": 1000}}}, nil
	})
	due := func() bool {
		t.Helper()
		yes, err := agentsCall(t.Context(), r.Deps)
		if err != nil {
			t.Fatal(err)
		}
		return yes
	}
	if due() {
		t.Error("nobody listens")
	}
	for _, sql := range []string{
		"INSERT INTO users (id, email, name, role, password_hash, created_at) VALUES (90, 'a@example.com', 'A', 'admin', '', 1), (91, 'b@example.com', 'B', 'viewer', '', 1)",
		"INSERT INTO sessions (id, token_hash, user_id, state, csrf, created_at, seen_at, ip, user_agent) VALUES (90, x'01', 90, 'full', '', 1, 1, '', ''), (91, x'02', 91, 'full', '', 1, 1, '', '')",
	} {
		if _, err := r.Store.DB.ExecContext(t.Context(), sql); err != nil {
			t.Fatal(err)
		}
	}
	for session, address := range map[int64]string{90: "https://one", 91: "https://two"} {
		sealed, err := r.Box.SealJSON(PushLabel, push.Target{Endpoint: address})
		if err == nil {
			err = r.Store.SavePushSubscription(t.Context(), db.SavePushSubscriptionParams{SessionID: session, Browser: []byte(address), TargetEnc: sealed, Text: "waits", Agents: 1, CreatedAt: 1})
		}
		if err != nil {
			t.Fatal(err)
		}
	}
	if !due() {
		t.Fatal("the call is lost")
	}
	var sent []string
	answer := error(nil)
	old := sendPush
	t.Cleanup(func() { sendPush = old })
	sendPush = func(_ context.Context, _ []byte, to push.Target, text []byte) error {
		sent = append(sent, to.Endpoint+string(text))
		return answer
	}
	answer = push.ErrGone
	if err := passCallsOn(t.Context(), r.Deps); err != nil {
		t.Fatal(err)
	}
	if len(sent) != 1 || !strings.HasPrefix(sent[0], "https://one") || !strings.Contains(sent[0], `"title":"Claude Code · demo","text":"waits"`) {
		t.Error(sent)
	}
	if left, _ := r.Store.ListAdminPushSubscriptions(t.Context()); len(left) != 0 {
		t.Error("a browser that is gone stays")
	}
	if found, _, err := calling(t.Context(), r.Deps, time.Now().Add(time.Hour)); err != nil || len(found) != 0 {
		t.Errorf("it calls twice: %v %v", found, err)
	}
}

func TestNewsForBrowsers(t *testing.T) {
	r, _ := newRun(t)
	now := time.Now().Unix()
	run := func(sql string, args ...any) {
		t.Helper()
		if _, err := r.Store.DB.ExecContext(t.Context(), sql, args...); err != nil {
			t.Fatal(err)
		}
	}
	run("INSERT INTO users (id, email, name, role, password_hash, created_at) VALUES (90, 'a@example.com', 'A', 'admin', '', 1), (91, 'b@example.com', 'B', 'admin', '', 1), (92, 'c@example.com', 'C', 'developer', '', 1)")
	for user := int64(90); user <= 92; user++ {
		run("INSERT INTO sessions (id, token_hash, user_id, state, csrf, created_at, seen_at, ip, user_agent) VALUES (?1, ?2, ?1, 'full', '', 1, 1, '', '')", user, []byte{byte(user)})
	}
	subscribe := func(session int64, name string, alerts, jobs, since int64) {
		t.Helper()
		sealed, err := r.Box.SealJSON(PushLabel, push.Target{Endpoint: name})
		if err == nil {
			err = r.Store.SavePushSubscription(t.Context(), db.SavePushSubscriptionParams{SessionID: session, Browser: []byte(name), TargetEnc: sealed, DoneText: "done", FailedText: "failed", Alerts: alerts, Jobs: jobs, CreatedAt: since})
		}
		if err != nil {
			t.Fatal(err)
		}
	}
	subscribe(90, "both", 1, 1, 1)
	subscribe(91, "alerts", 1, 0, 1)
	subscribe(92, "developer", 1, 1, 1)
	var sent []string
	var mu sync.Mutex
	failures := 0
	old, pause := sendPush, pushPause
	t.Cleanup(func() { sendPush, pushPause = old, pause })
	pushPause = 0
	sendPush = func(_ context.Context, _ []byte, to push.Target, text []byte) error {
		mu.Lock()
		defer mu.Unlock()
		if failures > 0 {
			failures--
			return errors.New("the push service answered with 503")
		}
		var call pushCall
		err := json.Unmarshal(text, &call)
		sent = append(sent, to.Endpoint+": "+call.Title+" "+call.Text)
		return err
	}
	expect := func(what string, want ...string) {
		t.Helper()
		sent = nil
		waits, err := newsWaits(t.Context(), r.Deps)
		if err == nil && waits {
			err = passNewsOn(t.Context(), r.Deps)
		}
		slices.Sort(sent)
		if err != nil || !slices.Equal(sent, want) {
			t.Errorf("%s: %q %v", what, sent, err)
		}
	}
	name := ServerName(t.Context(), r.Store)
	raise := func(key, severity string) {
		t.Helper()
		if err := RaiseAlert(t.Context(), r.Deps, Alert{Key: key, Severity: severity, Title: key}); err != nil {
			t.Fatal(err)
		}
	}
	expect("nothing yet")
	raise("disk", "warning")
	raise("hint", "info")
	expect("an alert", "alerts: disk "+name, "both: disk "+name)
	raise("disk", "warning")
	expect("the same alert again")
	raise("disk", "critical")
	expect("a worse alert", "alerts: disk "+name, "both: disk "+name)

	run("INSERT INTO alert_mutes (until) VALUES (?)", now+100)
	raise("muted", "warning")
	expect("a muted alert")
	subscribe(90, "both", 1, 1, now+50) // came back during the mute
	run("DELETE FROM alert_mutes")
	failures = 2
	expect("the mute is over", "alerts: muted "+name, "both: muted "+name)

	job := func(title, state string, user any, seconds, finished int64) {
		t.Helper()
		run("INSERT INTO jobs (kind, title, args_enc, state, user_id, actor, created_at, started_at, finished_at) VALUES ('x', ?, x'', ?, ?, '', 1, ?, ?)", title, state, user, finished-seconds, finished)
	}
	subscribe(90, "both", 1, 1, 1)
	job("long", "done", 90, 60, now)
	job("short", "done", 90, 2, now)
	job("broken", "failed", 90, 2, now)
	job("of another", "done", 91, 60, now)
	job("of nobody", "failed", nil, 60, now)
	job("long ago", "failed", 90, 60, now-3600)
	job("canceled", "canceled", 90, 60, now)
	expect("jobs", "both: broken failed", "both: long done")
	expect("jobs again")

	subscribe(90, "both", 1, 1, now+100) // came back after it
	raise("seen", "warning")
	expect("what the panel shows anyway", "alerts: seen "+name)
}
