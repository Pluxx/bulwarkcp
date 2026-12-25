package main

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestBridge(t *testing.T) {
	panel := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		switch {
		case r.Header.Get("Authorization") != "Bearer second":
			w.WriteHeader(http.StatusUnauthorized)
		case bytes.Contains(body, []byte("notifications")):
			w.WriteHeader(http.StatusAccepted)
		case bytes.Contains(body, []byte("paused")):
			w.WriteHeader(http.StatusForbidden)
			_, _ = w.Write([]byte(`{"code":"agent_paused","message":"This agent is paused."}`))
		default:
			_, _ = w.Write([]byte("{\"jsonrpc\":\"2.0\",\n\"id\":1,\"result\":{}}"))
		}
	}))
	defer panel.Close()
	var out bytes.Buffer
	b := newBridge(&out, func(_ context.Context, renew bool) (string, error) {
		if renew {
			return "second", nil
		}
		return "first", nil
	})
	b.url = panel.URL
	in := `{"jsonrpc":"2.0","id":1,"method":"tools/list"}` + "\n\n" + `{"jsonrpc":"2.0","method":"notifications/initialized"}` + "\n" + `{"jsonrpc":"2.0","id":"x","method":"paused"}` + "\n"
	if err := b.run(t.Context(), strings.NewReader(in)); err != nil {
		t.Fatal(err)
	}
	lines := strings.Split(strings.TrimSpace(out.String()), "\n")
	if len(lines) != 2 || !strings.Contains(out.String(), `{"jsonrpc":"2.0","id":1,"result":{}}`) || !strings.Contains(out.String(), `"message":"This agent is paused."`) {
		t.Errorf("answers: %q", lines)
	}
	for _, line := range lines {
		if !json.Valid([]byte(line)) {
			t.Errorf("not one message a line: %q", line)
		}
	}
}
