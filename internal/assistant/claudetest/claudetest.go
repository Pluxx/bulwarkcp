// Package claudetest is a stand-in for the Claude API in tests.
package claudetest

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"regexp"
	"slices"
	"sync"
	"testing"
)

// Reply is one scripted answer. Blocks are content blocks in the form of the API.
type Reply struct {
	Status int // other than 200: an API error
	Error  string
	Stop   string
	Blocks []map[string]any
}

func Text(s string) map[string]any { return map[string]any{"type": "text", "text": s} }

func Thinking(signature string) map[string]any {
	return map[string]any{"type": "thinking", "thinking": "", "signature": signature}
}

// Note is a progress update, which arrives as thinking with text.
func Note(text string) map[string]any {
	return map[string]any{"type": "thinking", "note": text, "signature": "n"}
}

func ToolUse(id, name string, input any) map[string]any {
	return map[string]any{"type": "tool_use", "id": id, "name": name, "input": input}
}

var label = regexp.MustCompile(`\[ip-[0-9a-f]+\]`)

// AnyIP stands for the last masked address of the request, which a test can't know in advance.
const AnyIP = "[ip-*]"

// Server answers with the replies in order and repeats the last one. Requests holds the bodies it got.
type Server struct {
	URL      string
	mu       sync.Mutex
	replies  []Reply
	requests []map[string]json.RawMessage
	headers  []http.Header
}

func New(t *testing.T, replies ...Reply) *Server {
	s := &Server{replies: replies}
	srv := httptest.NewServer(s)
	t.Cleanup(srv.Close)
	s.URL = srv.URL
	return s
}

// Then sets the next replies.
func (s *Server) Then(replies ...Reply) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.replies = replies
}

func (s *Server) Requests() []map[string]json.RawMessage {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.requests
}

func (s *Server) Header(i int) http.Header {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.headers[i]
}

func (s *Server) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	raw, _ := io.ReadAll(r.Body)
	var body map[string]json.RawMessage
	_ = json.Unmarshal(raw, &body)
	s.mu.Lock()
	s.requests, s.headers = append(s.requests, body), append(s.headers, r.Header.Clone())
	reply := s.replies[0]
	if len(s.replies) > 1 {
		s.replies = s.replies[1:]
	}
	s.mu.Unlock()
	if reply.Status != 0 && reply.Status != http.StatusOK {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(reply.Status)
		_ = json.NewEncoder(w).Encode(map[string]any{"type": "error", "error": map[string]string{"type": "error", "message": reply.Error}})
		return
	}
	w.Header().Set("Content-Type", "text/event-stream")
	known := slices.DeleteFunc(label.FindAllString(string(raw), -1), func(l string) bool { return l == "[ip-1a2b3c4d]" }) // the example in the rules
	send := func(kind string, data map[string]any) {
		data["type"] = kind
		raw, _ := json.Marshal(data)
		if len(known) > 0 {
			raw = bytes.ReplaceAll(raw, []byte(AnyIP), []byte(known[len(known)-1]))
		}
		fmt.Fprintf(w, "event: %s\ndata: %s\n\n", kind, raw)
	}
	send("message_start", map[string]any{"message": map[string]any{
		"id": "msg_1", "type": "message", "role": "assistant", "model": "claude-opus-5-6", "content": []any{}, "stop_reason": nil,
		"usage": map[string]any{"input_tokens": 100, "cache_read_input_tokens": 10, "cache_creation_input_tokens": 5, "output_tokens": 1},
	}})
	for i, block := range reply.Blocks {
		start, delta := parts(block)
		send("content_block_start", map[string]any{"index": i, "content_block": start})
		send("content_block_delta", map[string]any{"index": i, "delta": delta})
		send("content_block_stop", map[string]any{"index": i})
	}
	send("message_delta", map[string]any{"delta": map[string]any{"stop_reason": reply.Stop, "stop_sequence": nil}, "usage": map[string]any{"output_tokens": 20}})
	send("message_stop", map[string]any{})
}

func parts(block map[string]any) (start, delta map[string]any) {
	switch block["type"] {
	case "text":
		return map[string]any{"type": "text", "text": ""}, map[string]any{"type": "text_delta", "text": block["text"]}
	case "thinking":
		if note, ok := block["note"]; ok {
			return map[string]any{"type": "thinking", "thinking": "", "signature": "n"}, map[string]any{"type": "thinking_delta", "thinking": note}
		}
		return map[string]any{"type": "thinking", "thinking": "", "signature": ""}, map[string]any{"type": "signature_delta", "signature": block["signature"]}
	}
	raw, _ := json.Marshal(block["input"])
	if s, ok := block["input"].(string); ok { // cut-off JSON
		raw = []byte(s)
	}
	return map[string]any{"type": "tool_use", "id": block["id"], "name": block["name"], "input": map[string]any{}}, map[string]any{"type": "input_json_delta", "partial_json": string(raw)}
}
