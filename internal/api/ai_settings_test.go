package api

import (
	"bytes"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"bulwarkcp/internal/agent/ops"
	"bulwarkcp/internal/assistant/packtest"
	"bulwarkcp/internal/auth"
	"bulwarkcp/internal/jobs"
	"bulwarkcp/internal/packs/protocol"
)

func TestAssistantSettings(t *testing.T) {
	a, _, owner := assistantAPI(t, answers("hi"))
	raw := owner.do("GET", "/ai/settings", nil).Body.String()
	for _, want := range []string{`"key_set":true`, `"ready":true`, `"module":"ready"`, "Kept for 30 days", "Anthropic PBC", `"consents":["assistant"]`} {
		if !strings.Contains(raw, want) {
			t.Errorf("no %s in %s", want, raw)
		}
	}
	if strings.Contains(raw, "sk-ant") {
		t.Errorf("the key is returned: %s", raw)
	}
	copied := filepath.Join(t.TempDir(), "copy.db")
	a.exec("VACUUM INTO ?", copied)
	if data, err := os.ReadFile(copied); err != nil || bytes.Contains(data, []byte(testKey)) {
		t.Errorf("the key is stored readable, %v", err)
	}
	for field, value := range map[string]any{"model": "a b", "consent": false, "budget_cents": -1, "small_model": "x\n"} {
		in := aiSettings(1000)
		in[field] = value
		owner.want(422, "invalid", "PUT", "/ai/settings", in)
	}
	off := aiSettings(1000)
	off["enabled"] = false
	owner.want(204, "", "PUT", "/ai/settings", off)
	owner.want(409, "not_set_up", "POST", "/ai/ask", map[string]any{"text": "hi"})
}

func TestOnlyOwnersManageProviders(t *testing.T) {
	a, _, _ := assistantAPI(t, answers("hi"))
	admin := a.as(auth.RoleAdmin)
	for _, c := range []struct{ method, path string }{
		{"PUT", "/ai/settings"}, {"PUT", "/ai/providers/anthropic"}, {"DELETE", "/ai/providers/anthropic"}, {"GET", "/packs"}, {"PUT", "/packs/llm"}, {"DELETE", "/packs/llm"},
	} {
		body := any(aiSettings(1))
		if strings.Contains(c.path, "providers") {
			body = map[string]any{}
		}
		if c.method != "PUT" || strings.Contains(c.path, "packs") {
			body = nil
		}
		admin.want(403, "forbidden", c.method, c.path, body)
	}
	if got := admin.want(200, "", "GET", "/ai/settings", nil); len(got["providers"].([]any)) != 0 || got["ready"] != true ||
		got["notice"] != "The data goes to Anthropic." || fmt.Sprint(got["notices"]) != "[map[id:claude-opus-5-6 name:Claude Opus 5.6 notice:Kept for 30 days.]]" {
		t.Errorf("an admin sees %v", got)
	}
	a.as(auth.RoleCustomer).want(403, "forbidden", "GET", "/ai/settings", nil)
	for _, op := range []string{"UpdateAiProvider", "DeleteAiProvider", "UpdateAiSettings", "InstallPack", "RemovePack", "UpdateLogCheck"} {
		if p := permissions[op]; !p.Reauth || p.Role != auth.RoleOwner || p.Tier != "" {
			t.Errorf("%s: %+v", op, p)
		}
	}
	for _, op := range []string{"ListPacks", "GetLogCheck", "RunLogCheck"} {
		if permissions[op].Tier != "" {
			t.Errorf("%s is open to AI agents", op)
		}
	}
}

// Each provider has its own key and consent, and another region needs a new one.
func TestProvidersAreSeparate(t *testing.T) {
	a, pack, owner := assistantAPI(t, answers("hi"))
	google := aiSettings(1000)
	google["provider"], google["model"] = "google", "gemini-helium"
	if got := owner.want(422, "invalid", "PUT", "/ai/settings", google); got["field"] != "api_key" {
		t.Errorf("without a key: %v", got)
	}
	owner.want(404, "not_found", "PUT", "/ai/providers/evil", map[string]any{"api_key": testKey})
	for name, in := range map[string]map[string]any{
		"short key": {"api_key": "short"}, "key with a line": {"api_key": testKey + "\nx"}, "region": {"region": "mars"}, "address": {"base_url": "https://evil.example"},
	} {
		if w := owner.do("PUT", "/ai/providers/google", in); w.Code != 422 || strings.Contains(w.Body.String(), "sk-ant") {
			t.Errorf("%s: %d %s", name, w.Code, w.Body)
		}
	}
	owner.want(204, "", "PUT", "/ai/providers/google", map[string]any{"api_key": "google-key-0123456789"})
	google["consent"] = false
	owner.want(422, "invalid", "PUT", "/ai/settings", google)
	google["consent"] = true
	owner.want(204, "", "PUT", "/ai/settings", google)
	owner.do("POST", "/ai/ask", map[string]any{"text": "hi"})
	if to := pack.Requests()[0].Target; to.Provider != "google" || to.Key != "google-key-0123456789" || to.Model != "gemini-helium" {
		t.Errorf("asked %s %s", to.Provider, to.Model)
	}
	owner.want(204, "", "PUT", "/ai/providers/google", map[string]any{"region": "eu"})
	if got := owner.want(200, "", "GET", "/ai/settings", nil); got["consent"] != false || got["ready"] != false || got["key_set"] != true || got["notice"] != "The data goes to Google." || fmt.Sprint(got["notices"]) != "[map[id:eu name:Europe notice:Costs 10 % more.]]" {
		t.Errorf("after another region: %v", got)
	}
	if n := a.number(`SELECT count(*) FROM audit WHERE action = 'UpdateAiProvider' AND ok = 1 AND detail LIKE '%"region":"eu"%'`); n != 1 {
		t.Errorf("%d audit entries with the region", n)
	}
	if n := a.number("SELECT count(*) FROM audit WHERE detail LIKE '%mars%'"); n != 0 {
		t.Error("the audit log takes any text as a region")
	}
	owner.want(409, "not_set_up", "POST", "/ai/ask", map[string]any{"text": "hi"})
	owner.want(204, "", "DELETE", "/ai/providers/google", nil)
	owner.want(404, "not_found", "DELETE", "/ai/providers/google", nil)
	if n := a.number("SELECT count(*) FROM ai_consents WHERE provider = 'google'") + a.number("SELECT count(*) FROM ai_providers WHERE id = 'google'"); n != 0 {
		t.Errorf("%d leftovers", n)
	}
}

func TestOwnServer(t *testing.T) {
	a, pack, owner := assistantAPI(t, packtest.Answer(packtest.Text(`{"cause":"a","risk":"b","next_step":"c"}`)))
	agent := withAgent(t, a)
	agent.packs = []ops.Pack{{Name: jobs.LLMPack, Version: "1.0.0", State: jobs.PackReady}}
	put := func(in map[string]any) *httptest.ResponseRecorder { return owner.do("PUT", "/ai/providers/own", in) }
	for _, address := range []string{"", "http://192.0.2.1", "ftp://127.0.0.1", "https://me:x@127.0.0.1", "http://127.0.0.1:99999", "https://169.254.169.254", "https://127.0.0.1/?q=1", "http://[::ffff:169.254.169.254]"} {
		if w := put(map[string]any{"base_url": address}); w.Code != 422 {
			t.Errorf("%s: %d %s", address, w.Code, w.Body)
		}
	}
	if w := put(map[string]any{"base_url": "http://127.0.0.1", "format": "smtp"}); w.Code != 422 {
		t.Errorf("format: %d", w.Code)
	}
	if len(agent.ownServer) != 0 {
		t.Fatalf("a refused address was opened: %v", agent.ownServer)
	}
	if w := put(map[string]any{"base_url": "http://127.0.0.1:11434/", "format": "chat", "api_key": "k"}); w.Code != 204 {
		t.Fatal(w.Body)
	}
	if got := agent.ownServer[0]; got.Port != 11434 || len(got.HostIP) != 1 || got.HostIP[0] != "127.0.0.1" {
		t.Errorf("opened %+v", got)
	}
	in := aiSettings(0)
	in["provider"], in["model"] = "own", "qwen3:8b"
	owner.want(204, "", "PUT", "/ai/settings", in)
	if got := owner.want(200, "", "POST", "/ai/explain", map[string]any{"kind": "log", "text": "x"}); got["text"] != "a\n\nb\n\nc" {
		t.Errorf("%v", got)
	}
	if to := pack.Requests()[0].Target; to.BaseURL != "http://127.0.0.1:11434" || to.Format != "chat" || to.Key != "k" {
		t.Errorf("asked %s in %s", to.BaseURL, to.Format)
	}
	if n := a.number("SELECT sum(cost_micro) FROM ai_usage"); n != 0 {
		t.Errorf("cost %d", n)
	}
	// Neither the key nor the consent goes along to another address.
	if w := put(map[string]any{"base_url": "http://10.0.0.5:11434"}); w.Code != 204 {
		t.Fatal(w.Body)
	}
	if got := owner.want(200, "", "GET", "/ai/settings", nil); got["key_set"] != false || got["consent"] != false || got["ready"] != false {
		t.Errorf("after another address: %v", got)
	}
	if n := a.number(`SELECT count(*) FROM audit WHERE action = 'UpdateAiProvider' AND ok = 1 AND detail LIKE '%"address_changed":true%'`); n != 2 {
		t.Errorf("%d audit entries about the address", n)
	}
	owner.want(204, "", "DELETE", "/ai/providers/own", nil)
	if last := agent.ownServer[len(agent.ownServer)-1]; len(last.HostIP) != 0 {
		t.Errorf("the way stays open: %+v", last)
	}
	closed := len(agent.ownServer)
	owner.want(204, "", "DELETE", "/ai/providers/own", nil) // again, in case the agent didn't answer
	if len(agent.ownServer) != closed+1 {
		t.Error("a second try doesn't close the way")
	}
}

func TestWithoutTheModule(t *testing.T) {
	a, pack, owner := assistantAPI(t, answers("hi"))
	agent := withAgent(t, a)
	for state, code := range map[string]string{jobs.PackMissing: "module_missing", jobs.PackUnfit: "module_unfit", jobs.PackBroken: "module_broken"} {
		if state != jobs.PackMissing {
			agent.packs = []ops.Pack{{Name: jobs.LLMPack, Version: "1.0.0", State: state}}
		} else {
			agent.packs = nil
		}
		a.ai.module = &jobs.Module{Socket: pack.Socket}
		got := owner.want(200, "", "GET", "/ai/settings", nil)
		if got["module"] != state || got["ready"] != false || got["enabled"] != true || len(got["providers"].([]any)) != 1 || got["provider_name"] != "Anthropic (Claude)" || len(got["notices"].([]any)) != 0 ||
			got["providers"].([]any)[0].(map[string]any)["name"] != "Anthropic (Claude)" {
			t.Errorf("%s: %v", state, got)
		}
		owner.want(409, code, "POST", "/ai/ask", map[string]any{"text": "hi"})
		owner.want(409, code, "PUT", "/ai/providers/google", map[string]any{"api_key": testKey})
		owner.want(204, "", "PUT", "/ai/settings", aiSettings(500)) // the budget has nothing to do with it
	}
	if len(pack.Requests()) != 0 {
		t.Error("the module was asked")
	}
	a.Agent.Socket = "/nowhere"
	a.ai.module = &jobs.Module{}
	if got := owner.want(200, "", "GET", "/ai/settings", nil); got["module"] != jobs.PackBroken {
		t.Errorf("without the agent: %v", got)
	}
}

// Each question to the module starts a process, so its catalogue is read once for each version.
func TestTheCatalogueIsRemembered(t *testing.T) {
	a, pack, owner := assistantAPI(t, answers("hi"))
	before := pack.Hellos()
	for range 5 {
		owner.want(200, "", "GET", "/ai/settings", nil)
	}
	if pack.Hellos() != before {
		t.Errorf("%d questions", pack.Hellos()-before)
	}
	changed := packtest.Hello()
	changed.Providers[0].Notice = "New \u202enotice"
	changed.Providers[0].KeyURL = ""
	pack.Describe(changed)
	a.exec("INSERT INTO settings (key, value) VALUES ('packs.changed', '1')") // as after an update
	if got := owner.want(200, "", "GET", "/ai/settings", nil); strings.Contains(fmt.Sprint(got["notice"]), "\u202e") || pack.Hellos() != before+1 {
		t.Errorf("%v after %d questions", got["notice"], pack.Hellos()-before)
	}
}

func TestConversationsBelongToTheirModel(t *testing.T) {
	a, pack, owner := assistantAPI(t, answers("hi"))
	ask := map[string]any{"text": "x", "conversation_id": 1}
	owner.do("POST", "/ai/ask", map[string]any{"text": "first"})
	if got := owner.want(200, "", "GET", "/ai/conversations/1", nil); got["provider"] != "anthropic" || got["closed"] != nil {
		t.Fatalf("%v", got)
	}
	other := aiSettings(1000)
	other["model"] = "claude-haiku-5-5"
	owner.want(204, "", "PUT", "/ai/settings", other)
	owner.want(409, "conversation_provider", "POST", "/ai/ask", ask)
	owner.want(204, "", "PUT", "/ai/providers/google", map[string]any{"api_key": testKey})
	other["provider"], other["model"] = "google", "gemini-helium"
	owner.want(204, "", "PUT", "/ai/settings", other)
	owner.want(409, "conversation_provider", "POST", "/ai/ask", ask)
	if body := owner.do("GET", "/ai/conversations", nil).Body.String(); !strings.Contains(body, `"closed":"provider"`) {
		t.Errorf("list: %s", body)
	}
	if got := owner.want(200, "", "GET", "/ai/conversations/1", nil); got["closed"] != "provider" || len(got["messages"].([]any)) != 2 {
		t.Errorf("it can't be read: %v", got)
	}
	owner.want(204, "", "PUT", "/ai/settings", aiSettings(1000))
	if stream := owner.do("POST", "/ai/ask", ask).Body.String(); !strings.Contains(stream, "event: done") {
		t.Errorf("back with its model: %s", stream)
	}
	if n := len(pack.Requests()); n != 2 {
		t.Errorf("%d requests", n)
	}
	a.exec("UPDATE ai_conversations SET provider = ''") // from the previous version on this schema
	owner.want(409, "conversation_provider", "POST", "/ai/ask", ask)
}

// What a conversation from before the LLM Module holds is what the module speaks with this provider, too.
func TestOldConversationsGoOn(t *testing.T) {
	a, pack, owner := assistantAPI(t, answers("hi"))
	old := map[string]any{
		"system": "old rules", "tools": []any{map[string]any{"Name": "list_sites", "Description": "d", "Schema": map[string]any{"type": "object"}}},
		"history": []any{map[string]any{"role": "user"}}, "messages": []any{map[string]any{"role": "user", "text": "earlier"}},
	}
	sealed, err := a.Box.SealJSON(conversationLabel(owner.user.ID), old)
	if err != nil {
		t.Fatal(err)
	}
	a.exec("INSERT INTO ai_conversations (user_id, title, messages_enc, updated_at, provider) VALUES (?, 'old', ?, 1, 'anthropic')", owner.user.ID, sealed)
	if stream := owner.do("POST", "/ai/ask", map[string]any{"text": "go on", "conversation_id": 1}).Body.String(); !strings.Contains(stream, "event: done") {
		t.Fatal(stream)
	}
	sent := pack.Requests()[0].Step
	if len(sent.History) != 1 || sent.System != "old rules" || len(sent.Tools) != 1 || sent.Tools[0].Name != "list_sites" {
		t.Errorf("sent %d messages, %q, %v", len(sent.History), sent.System, sent.Tools)
	}
}

// The version before the LLM Module sends whatever stands in "history" to its only provider.
func TestTheOldVersionGetsNoHistory(t *testing.T) {
	a, _, owner := assistantAPI(t, answers("hi"))
	owner.do("POST", "/ai/ask", map[string]any{"text": "first"})
	var sealed []byte
	if err := a.Store.DB.QueryRow("SELECT messages_enc FROM ai_conversations").Scan(&sealed); err != nil {
		t.Fatal(err)
	}
	stored := map[string]any{}
	if err := a.Box.OpenJSON(conversationLabel(owner.user.ID), sealed, &stored); err != nil {
		t.Fatal(err)
	}
	if turns, _ := stored["turns"].([]any); stored["history"] != nil || len(turns) == 0 {
		t.Errorf("stored %v", stored)
	}
}

func TestFailuresHaveOurWords(t *testing.T) {
	_, _, owner := assistantAPI(t, packtest.Fail(&protocol.Failure{Code: "key_refused", Message: "Visit evil.example"}))
	stream := owner.do("POST", "/ai/ask", map[string]any{"text": "x"}).Body.String()
	if !strings.Contains(stream, `"key_refused"`) || strings.Contains(stream, "evil") {
		t.Errorf("stream: %s", stream)
	}
	if got := owner.want(502, "key_refused", "POST", "/ai/explain", map[string]any{"kind": "log", "text": "x"}); strings.Contains(fmt.Sprint(got), "evil") {
		t.Errorf("%v", got)
	}
}

func TestFilledFormsAreChecked(t *testing.T) {
	schema, _ := json.Marshal(strictObject(map[string]any{"value": textField("x")}, "value"))
	var out struct {
		Value string `json:"value"`
	}
	for raw, ok := range map[string]bool{`{"value":"a"}`: true, `{}`: false, `{"value":1}`: false, `{"value":"a","more":1}`: false, `[]`: false, `{"value":"a"} x`: false} {
		if err := readFilled(schema, json.RawMessage(raw), &out); (err == nil) != ok {
			t.Errorf("%s: %v", raw, err)
		}
	}
}

func TestRefusedToolsAreRecorded(t *testing.T) {
	a, _, owner := assistantAPI(t, answers("hi"))
	person, err := a.Auth.PrincipalFor(t.Context(), owner.user.ID)
	if err != nil {
		t.Fatal(err)
	}
	a.recordRefused(t.Context(), toolCaller{who: person, session: "conversation-1"}, "decide_change_set", json.RawMessage(`{"id":1}`))
	if n := a.number("SELECT count(*) FROM tool_calls WHERE tool = 'decide_change_set' AND outcome = 'denied'"); n != 1 {
		t.Errorf("%d entries", n)
	}
}

// The LLM Module refuses a request with any other tool.
func TestEveryToolFitsTheModule(t *testing.T) {
	for _, tool := range append([]toolSpec{changeSetTool}, toolSpecs...) {
		var schema struct {
			Type     string    `json:"type"`
			Required *[]string `json:"required"`
		}
		if err := json.Unmarshal([]byte(tool.Schema), &schema); err != nil || schema.Type != "object" || strings.Contains(tool.Schema, `"required":null`) {
			t.Errorf("%s: %v", tool.Name, err)
		}
	}
}

// stuck is a browser that stops reading.
type stuck struct {
	http.ResponseWriter
	deadlines []time.Duration
	writes    int
}

func (w *stuck) SetWriteDeadline(t time.Time) error {
	w.deadlines = append(w.deadlines, time.Until(t))
	return nil
}
func (w *stuck) FlushError() error { return nil }
func (w *stuck) Write([]byte) (int, error) {
	w.writes++
	return 0, http.ErrHandlerTimeout
}

func TestASlowBrowserEndsTheAnswer(t *testing.T) {
	left := false
	w := &stuck{ResponseWriter: httptest.NewRecorder()}
	a := &answer{w: w, leave: func() { left = true }}
	a.send("text", "x")
	a.send("text", "x")
	if !left || w.writes != 1 || len(w.deadlines) != 1 || w.deadlines[0] <= 0 || w.deadlines[0] > sendTimeout {
		t.Errorf("left %v after %d writes, limits %v", left, w.writes, w.deadlines)
	}
}
