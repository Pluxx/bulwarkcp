package jobs

import (
	"testing"
	"time"

	"bulwarkcp/internal/store/db"
)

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
