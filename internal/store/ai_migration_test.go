package store

import (
	"path/filepath"
	"testing"
)

// Conversations from before the LLM Module belong to the one provider there was.
func TestConversationsGetTheirProvider(t *testing.T) {
	for stored, want := range map[string]string{"": "anthropic", "anthropic": "anthropic", "own": "own"} {
		s, err := Open(filepath.Join(t.TempDir(), "panel.db"))
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { s.Close() })
		p, err := s.migrations()
		if err != nil {
			t.Fatal(err)
		}
		if _, err := p.UpTo(t.Context(), 7); err != nil {
			t.Fatal(err)
		}
		if _, err := s.DB.Exec(`INSERT INTO settings (key, value) VALUES ('ai.provider', ?); INSERT INTO users (id, name, email, role, created_at, password_hash) VALUES (1, 'x', 'x@example.com', 'owner', 1, 'x');
			INSERT INTO ai_conversations (user_id, title, messages_enc, updated_at) VALUES (1, 'x', x'00', 1)`, stored); err != nil {
			t.Fatal(err)
		}
		if err := s.Migrate(t.Context()); err != nil {
			t.Fatal(err)
		}
		// The previous version still writes without the new column.
		if _, err := s.DB.Exec("INSERT INTO ai_conversations (user_id, title, messages_enc, updated_at) VALUES (1, 'y', x'00', 2)"); err != nil {
			t.Fatal(err)
		}
		var old, late string
		if err := s.DB.QueryRow("SELECT (SELECT provider FROM ai_conversations WHERE title = 'x'), (SELECT provider FROM ai_conversations WHERE title = 'y')").Scan(&old, &late); err != nil || old != want || late != "" {
			t.Errorf("%q became %q and %q, %v", stored, old, late, err)
		}
	}
}
