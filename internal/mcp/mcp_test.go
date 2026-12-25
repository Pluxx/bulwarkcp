package mcp

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestOneCallPerRequest(t *testing.T) {
	calls := 0
	h := Handler("test", []Tool{{Name: "look", Schema: json.RawMessage(`{"type":"object"}`)}}, func(context.Context, string, json.RawMessage) Result {
		calls++
		return Result{Text: "x"}
	})
	const call = `{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"name":"look","arguments":{}}}`
	for name, c := range map[string]struct {
		body    string
		version string
		status  int
		calls   int
	}{
		"one call":            {call, "", 200, 1},
		"batch":               {"[" + call + "," + call + "]", "", 400, 0},
		"batch after spaces":  {" \r\n\t[" + call + "]", "", 400, 0},
		"batch, old version":  {"[" + call + "]", "2025-03-26", 400, 0},
		"batch, new version":  {"[" + call + "]", "2025-06-18", 400, 0},
		"empty batch":         {"[]", "", 400, 0},
		"byte order mark":     {"\ufeff[" + call + "]", "", 400, 0},
		"two after the other": {call + call, "", 200, 1},
		"too large":           {`{"a":"` + strings.Repeat("a", maxBody) + `"}`, "", 413, 0},
	} {
		calls = 0
		r := httptest.NewRequest(http.MethodPost, "/api/mcp", strings.NewReader(c.body))
		r.Header.Set("Content-Type", "application/json")
		r.Header.Set("Accept", "application/json, text/event-stream")
		if c.version != "" {
			r.Header.Set("Mcp-Protocol-Version", c.version)
		}
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		if w.Code != c.status || calls != c.calls {
			t.Errorf("%s: status %d, %d calls: %.200s", name, w.Code, calls, w.Body)
		}
	}
}
