package jobs

import (
	"context"
	"strings"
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
			err = r.Store.SavePushSubscription(t.Context(), db.SavePushSubscriptionParams{SessionID: session, Browser: []byte(address), TargetEnc: sealed, Text: "waits", CreatedAt: 1})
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
