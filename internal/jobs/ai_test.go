package jobs

import (
	"maps"
	"slices"
	"testing"
	"time"

	"bulwarkcp/internal/store/db"
)

func newAgent(t *testing.T, d *Deps, policy string) int64 {
	t.Helper()
	user, err := d.Store.CreateUser(t.Context(), db.CreateUserParams{Email: policy, Role: "owner"})
	if err != nil {
		t.Fatal(err)
	}
	id, err := d.Store.CreateAgent(t.Context(), db.CreateAgentParams{Name: policy, OwnerID: user.ID, Policy: policy})
	if err != nil {
		t.Fatal(err)
	}
	return id
}

// Whatever takes back a stored change has to run first, so such a job stays in the queue with the wish to cancel it.
func TestStoppedAgentsLeaveJobsThatMustFinish(t *testing.T) {
	d := newDeps(t)
	agent := newAgent(t, d, "")
	list := map[int64]db.Job{}
	for _, state := range []string{"queued", "running"} {
		for _, kind := range slices.Concat(unstoppable, stoppableOnceRunning, slices.Collect(maps.Keys(wayBack)), []string{"backup.run"}) {
			id, err := Enqueue(t.Context(), d.Store.Queries, d.Box, Spec{Kind: kind})
			if err != nil {
				t.Fatal(err)
			}
			if _, err := d.Store.DB.ExecContext(t.Context(), "UPDATE jobs SET state = ? WHERE id = ?", state, id); err != nil {
				t.Fatal(err)
			}
			if _, err := d.Store.DB.ExecContext(t.Context(), `INSERT INTO change_sets (agent_id, user_id, tool, tier, input, hash, base, summary, diff, reason, undo, created_at, expires_at, job_id)
				VALUES (?, 1, 'x', 'change', '', x'01', x'', '', '', '', '', 1, 1, ?)`, agent, id); err != nil {
				t.Fatal(err)
			}
			list[id] = db.Job{Kind: kind, State: state}
		}
	}
	if err := StopAgents(t.Context(), d.Store.Queries, &agent, "x"); err != nil {
		t.Fatal(err)
	}
	for id, before := range list {
		after, err := d.Store.GetJob(t.Context(), id)
		if err != nil {
			t.Fatal(err)
		}
		if stopped := after.State == "canceled" || after.Cancel != 0; stopped != MayCancel(before) {
			t.Errorf("%s %s: stopped %v", before.State, before.Kind, stopped)
		}
		if after.State == "canceled" && wayBack[before.Kind] != nil {
			t.Errorf("%s %s: what is stored for it stays", before.State, before.Kind)
		}
	}
}

func TestDeletedSiteLeavesPolicies(t *testing.T) {
	d := newDeps(t)
	named, all, odd := newAgent(t, d, "{sites: [shop, blog]}"), newAgent(t, d, `{sites: ["*"]}`), newAgent(t, d, "{deny: &x [shop], sites: *x}")
	if err := forgetSiteInPolicies(t.Context(), d.Store, "shop"); err != nil {
		t.Fatal(err)
	}
	for id, want := range map[int64]string{named: "{sites: [blog]}\n", all: `{sites: ["*"]}`, odd: "{deny: &x [shop], sites: *x}"} {
		a, err := d.Store.GetAgent(t.Context(), id)
		if err != nil || a.Policy != want || (a.Paused != 0) != (id == odd) {
			t.Errorf("%+v, %v", a, err)
		}
	}
}

func TestAICleanup(t *testing.T) {
	d, now := newDeps(t), time.Now()
	user, err := d.Store.CreateUser(t.Context(), db.CreateUserParams{Email: "a@example.com", Role: "owner", CreatedAt: now.Unix()})
	if err != nil {
		t.Fatal(err)
	}
	for _, days := range []int{1, 31, 91} {
		at := now.AddDate(0, 0, -days).Unix()
		if _, err := d.Store.CreateConversation(t.Context(), db.CreateConversationParams{UserID: user.ID, MessagesEnc: []byte{}, UpdatedAt: at}); err != nil {
			t.Fatal(err)
		}
		if _, err := d.Store.AddToolCall(t.Context(), db.AddToolCallParams{UserID: user.ID, Tool: "x", Input: "{}", Outcome: "ok", At: at}); err != nil {
			t.Fatal(err)
		}
		if _, err := d.Store.CreateChangeSet(t.Context(), db.CreateChangeSetParams{UserID: user.ID, Tool: "x", Tier: "change", Hash: []byte{1}, Base: []byte{}, CreatedAt: at, ExpiresAt: at + 900}); err != nil {
			t.Fatal(err)
		}
	}
	for _, task := range tasks {
		if task.name == "ai cleanup" {
			if err := task.run(t.Context(), d); err != nil {
				t.Fatal(err)
			}
		}
	}
	for query, want := range map[string]int{
		"SELECT count(*) FROM ai_conversations":                    1,
		"SELECT count(*) FROM tool_calls":                          2,
		"SELECT count(*) FROM change_sets WHERE state = 'expired'": 2,
	} {
		var n int
		if err := d.Store.DB.QueryRowContext(t.Context(), query).Scan(&n); err != nil || n != want {
			t.Errorf("%s: %d, want %d (%v)", query, n, want, err)
		}
	}
}
