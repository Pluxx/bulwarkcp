package jobs

import (
	"context"
	"encoding/base64"
	"errors"
	"net/netip"
	"net/url"
	"strings"
	"testing"

	"bulwarkcp/internal/agent/ops"
	"bulwarkcp/internal/assistant"
	"bulwarkcp/internal/assistant/packtest"
	"bulwarkcp/internal/features"
	"bulwarkcp/internal/packs/protocol"
	"bulwarkcp/internal/store/db"
)

const testKey = "sk-ant-test-key-0123456789"

func withPack(r *Run, agent *opsAgent, pack *packtest.Server) {
	agent.on("pack.list", func(map[string]any) (any, error) {
		return ops.PackListOut{Packs: []ops.Pack{{Name: LLMPack, Version: "1.0.0", State: PackReady}}}, nil
	})
	r.Module = &Module{Socket: pack.Socket}
}

func set(t *testing.T, d *Deps, values map[string]string) {
	t.Helper()
	for key, value := range values {
		if err := d.Store.SetSetting(t.Context(), db.SetSettingParams{Key: key, Value: value}); err != nil {
			t.Fatal(err)
		}
	}
}

// setUpAI stores a key and a consent for both purposes.
func setUpAI(t *testing.T, d *Deps, provider string, change func(*AIConfig)) {
	t.Helper()
	err := ChangeAI(t.Context(), d.Store, d.Box, func(q *db.Queries, c AIConfig) error {
		c.Enabled, c.Provider, c.Model, c.SmallModel, c.Budget = true, provider, "claude-opus-5-6", "claude-haiku-5-5", 100
		change(&c)
		return errors.Join(
			SaveAIProvider(t.Context(), q, d.Box, provider, "Name of "+provider, testKey, ""),
			SetAIConsent(t.Context(), q, c, provider, ForAssistant, true), SetAIConsent(t.Context(), q, c, provider, ForLogCheck, true),
			SaveAIConfig(t.Context(), q, c))
	})
	if err != nil {
		t.Fatal(err)
	}
}

func aiConfig(t *testing.T, d *Deps) AIConfig {
	t.Helper()
	c, err := LoadAIConfig(t.Context(), d.Store)
	if err != nil {
		t.Fatal(err)
	}
	return c
}

func TestOldAISettings(t *testing.T) {
	for name, old := range map[string]struct {
		settings map[string]string
		ready    bool
		pin      AIPin
	}{
		"anthropic": {map[string]string{"ai.provider": "anthropic", "ai.model": "claude-sonnet-5-6", "ai.consent": "1"}, true, AIPin{Provider: "anthropic", Model: "claude-sonnet-5-6"}},
		"oldest":    {map[string]string{"ai.consent": "1"}, true, AIPin{Provider: "anthropic", Model: oldAIModel}},
		"refused":   {map[string]string{"ai.provider": "anthropic", "ai.consent": "0"}, false, AIPin{Provider: "anthropic", Model: oldAIModel}},
		"own": {map[string]string{"ai.provider": "own", "ai.base_url": "http://127.0.0.1:11434", "ai.model": "qwen3:8b", "ai.consent": "1"}, true,
			AIPin{Provider: "own", BaseURL: "http://127.0.0.1:11434", Format: "anthropic", Model: "qwen3:8b"}},
	} {
		d := newDeps(t)
		old.settings["ai.enabled"], old.settings["ai.files"] = "1", "1"
		old.settings["ai.key"] = base64.StdEncoding.EncodeToString(d.Box.Seal(oldAIKeyLabel, []byte(testKey)))
		set(t, d, old.settings)
		check := func(when string) {
			c := aiConfig(t, d)
			key, err := c.Providers[c.Provider].OpenKey(d.Box)
			if c.Ready() != old.ready || c.Pin(c.Provider, c.Model) != old.pin || !c.Files || c.Budget != defaultAIBudget || key != testKey || err != nil {
				t.Errorf("%s, %s: %+v, %v", name, when, c, err)
			}
			if c.Consent(ForLogCheck, c.Provider) {
				t.Errorf("%s: the old consent counts for the log check", name)
			}
		}
		check("read")
		for range 2 {
			if err := ChangeAI(t.Context(), d.Store, d.Box, func(*db.Queries, AIConfig) error { return nil }); err != nil {
				t.Fatal(err)
			}
			check("taken over")
		}
		if v, err := d.Store.Setting(t.Context(), "ai.key"); v != "" || err != nil {
			t.Errorf("%s: the key stays in its old place", name)
		}
	}
	if c := aiConfig(t, newDeps(t)); c.Provider != "" || c.Ready() || len(c.Providers) != 0 {
		t.Errorf("something is chosen on a new server: %+v", c)
	}
}

// After a rollback the version before the LLM Module goes on with its own settings. What was taken back there must not come back.
func TestOldVersionWroteLast(t *testing.T) {
	const newKey = "sk-ant-entered-in-the-old-version"
	sealed := func(d *Deps, key string) string {
		if key == "" {
			return ""
		}
		return base64.StdEncoding.EncodeToString(d.Box.Seal(oldAIKeyLabel, []byte(key)))
	}
	for name, c := range map[string]struct {
		consent, key string
		ready        bool
	}{"consent taken back": {"0", testKey, false}, "key deleted": {"1", "", false}, "both": {"0", "", false}, "another key": {"1", newKey, true}} {
		d := newDeps(t)
		setUpAI(t, d, "google", func(*AIConfig) {})
		setUpAI(t, d, "anthropic", func(*AIConfig) {})
		set(t, d, map[string]string{"ai.consent": c.consent, "ai.key": sealed(d, c.key), "ai.provider": "anthropic", "ai.enabled": "1"})
		check := func(when string) {
			now := aiConfig(t, d)
			key, err := now.Providers["anthropic"].OpenKey(d.Box)
			if err != nil || key != c.key || now.Ready() != c.ready || now.May(ForLogCheck, "anthropic") || now.Consent(ForAssistant, "anthropic") != (c.consent == "1") {
				t.Errorf("%s, %s: %+v, %v", name, when, now, err)
			}
			if !now.May(ForAssistant, "google") || !now.May(ForLogCheck, "google") {
				t.Errorf("%s, %s: the other provider lost something", name, when)
			}
		}
		check("read")
		for range 2 {
			if err := ChangeAI(t.Context(), d.Store, d.Box, func(*db.Queries, AIConfig) error { return nil }); err != nil {
				t.Fatal(err)
			}
			check("taken over")
		}
		if old := aiConfig(t, d).old; old {
			t.Errorf("%s: it is taken over again each time", name)
		}
	}
}

func TestBudget(t *testing.T) {
	d := newDeps(t)
	setUpAI(t, d, "anthropic", func(*AIConfig) {})
	set(t, d, map[string]string{"feature.assistant": "1"})
	c := aiConfig(t, d)
	payer := AISpender{Store: d.Store, Purpose: ForAssistant, Pin: c.Pin(c.Provider, c.Model), UserID: 7, Share: 4}
	spent := func() int64 {
		used, err := d.Store.AiUsed(t.Context(), AIMonth())
		if err != nil {
			t.Fatal(err)
		}
		return used.Cost
	}
	quarter := int64(100 * microPerCent / 4)
	settle, err := payer.Spend(t.Context(), assistant.Usage{Input: 10, Output: 10, Cost: quarter})
	if err != nil || spent() != quarter {
		t.Fatalf("%v, reserved %d", err, spent())
	}
	if _, err := payer.Spend(t.Context(), assistant.Usage{}); !errors.Is(err, errShareUsed) {
		t.Errorf("a call at the same time uses the same money: %v", err)
	}
	if err := settle(t.Context(), assistant.Usage{Input: 1, Output: 1, Cost: 5}); err != nil || spent() != 5 {
		t.Errorf("%v, spent %d", err, spent())
	}
	payer.Share = 1
	most := assistant.Usage{Cost: 3 * quarter}
	settle, err = payer.Spend(t.Context(), most)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := payer.Spend(t.Context(), most); !errors.Is(err, errBudgetLow) || spent() != 5+most.Cost {
		t.Errorf("two calls together pass the budget: %v, reserved %d", err, spent())
	}
	if err := settle(t.Context(), assistant.Usage{}); err != nil {
		t.Fatal(err)
	}
	settle, err = payer.Spend(t.Context(), assistant.Usage{Cost: 1})
	if err != nil {
		t.Fatal(err)
	}
	if err := settle(t.Context(), assistant.Usage{Cost: 4 * quarter}); !errors.Is(err, errBudgetUsed) {
		t.Errorf("the budget is used up: %v", err)
	}
	if err := payer.Check(t.Context()); !errors.Is(err, errBudgetUsed) {
		t.Errorf("%v", err)
	}
}

// Everything that a person can take back counts at once, also during an answer.
func TestSpendingNeedsConsent(t *testing.T) {
	for name, change := range map[string]string{
		"consent": "DELETE FROM ai_consents WHERE purpose = 'assistant'", "key": "UPDATE ai_providers SET key_enc = x''", "region": "UPDATE ai_providers SET region = 'eu'",
		"off": "UPDATE settings SET value = '0' WHERE key = 'ai.enabled'", "feature": "UPDATE settings SET value = '0' WHERE key = 'feature.assistant'",
		"provider": "UPDATE settings SET value = 'google' WHERE key = 'ai.provider'",
	} {
		d := newDeps(t)
		setUpAI(t, d, "anthropic", func(*AIConfig) {})
		set(t, d, map[string]string{"feature.assistant": "1"})
		c := aiConfig(t, d)
		payer := AISpender{Store: d.Store, Purpose: ForAssistant, Pin: c.Pin(c.Provider, c.Model)}
		if err := payer.Check(t.Context()); err != nil {
			t.Fatal(err)
		}
		if _, err := d.Store.DB.ExecContext(t.Context(), change); err != nil {
			t.Fatal(err)
		}
		if _, err := payer.Spend(t.Context(), assistant.Usage{Cost: 1}); !errors.Is(err, ErrAIOff) {
			t.Errorf("%s: %v", name, err)
		}
	}
}

func TestReportSummary(t *testing.T) {
	r, agent := newRun(t)
	pack := packtest.New(t, packtest.Answer(packtest.Text(`{"summary": "Look at `+packtest.AnyIP+` first, then at https://evil.example/x and shop.test."}`)))
	withPack(r, agent, pack)
	setUpAI(t, r.Deps, "anthropic", func(*AIConfig) {})
	summary := func() string { return reportSummary(t.Context(), r.Deps, "Blocked: 203.0.113.9 on shop.test") }
	if got := summary(); got != "" {
		t.Errorf("not switched on: %q", got)
	}
	set(t, r.Deps, map[string]string{"ai.summary": "1", "feature.assistant": "1"})
	if got := summary(); got != "Look at 203.0.113.9 first, then at [address removed] and shop.test." {
		t.Errorf("got %q", got)
	}
	sent := pack.Requests()[0]
	if strings.Contains(sent.Messages, "203.0.113.9") || sent.Target.Model != "claude-haiku-5-5" || sent.Fill.Task != protocol.TaskReportSummary {
		t.Errorf("sent %q to %s", sent.Messages, sent.Target.Model)
	}
	pack.Then(packtest.Answer(packtest.Text(`{"summary": 7}`)), packtest.Reply{Crash: true})
	for range 2 {
		if got := summary(); got != "" {
			t.Errorf("a broken answer: %q", got)
		}
	}
	set(t, r.Deps, map[string]string{"ai.budget_cents": "0"})
	if got := summary(); got != "" || len(pack.Requests()) != 3 {
		t.Errorf("without a budget: %q after %d requests", got, len(pack.Requests()))
	}
}

func TestPlainAnswer(t *testing.T) {
	const read = "Sites: shop.example.com, https://docs.example.org/setup/first. Blocked on my-bank.example."
	for answer, want := range map[string]string{
		"See shop.example.com.":                    "See shop.example.com.",
		"See https://docs.example.org/setup/first": "See https://docs.example.org/setup/first",
		"See example.com":                          "See [address removed]",
		"See shop.example":                         "See [address removed]",
		"See https://docs.example.org/setup":       "See [address removed]",
		"See bank.example":                         "See [address removed]",
		"See https://shop.example.com":             "See [address removed]",
		"See 203.0.113.9/login":                    "See [address removed]",
		"203.0.113.9 was blocked 3.5 times":        "203.0.113.9 was blocked 3.5 times",
		"Call tel:+491234 or evil。com":             "Call [address removed] or [address removed]",
	} {
		if got := plainAnswer(answer, read); got != want {
			t.Errorf("%s: %s", answer, got)
		}
	}
}

func TestOwnServerAddresses(t *testing.T) {
	was := lookupIP
	defer func() { lookupIP = was }()
	many := make([]netip.Addr, maxOwnAddress+1)
	for i := range many {
		many[i] = netip.AddrFrom4([4]byte{10, 0, 0, byte(i + 1)})
	}
	names := map[string][]netip.Addr{
		"ai.test": {netip.MustParseAddr("192.0.2.7"), netip.MustParseAddr("::ffff:10.0.0.7")}, "metadata.test": {netip.MustParseAddr("192.0.2.7"), netip.MustParseAddr("169.254.169.254")},
		"localhost": {netip.MustParseAddr("192.0.2.7")}, "many.test": many, "none.test": nil,
	}
	lookupIP = func(_ context.Context, _, host string) ([]netip.Addr, error) { return names[host], nil }
	for address, port := range map[string]int{"https://ai.test/v1": 443, "https://ai.test:8443": 8443, "https://metadata.test": 0, "http://localhost": 0, "https://many.test": 0, "https://none.test": 0} {
		u, err := url.Parse(address)
		if err != nil {
			t.Fatal(err)
		}
		got, err := ResolveAIServer(t.Context(), u)
		if (err == nil) != (port != 0) || got.Port != port {
			t.Errorf("%s: %+v, %v", address, got, err)
		}
		if err == nil && (len(got.HostIP) != 2 || got.HostIP[1] != "10.0.0.7") {
			t.Errorf("%s: %v", address, got.HostIP)
		}
	}
}

func TestInstallPack(t *testing.T) {
	r, agent := newRun(t)
	withPack(r, agent, packtest.New(t, packtest.Reply{}))
	agent.on("pack.install", func(map[string]any) (any, error) { return ops.PackInstallOut{Version: "1.0.0"}, nil })
	setUpAI(t, r.Deps, OwnProvider, func(c *AIConfig) { c.BaseURL, c.Format = "http://127.0.0.1:11434", "chat" })
	if err := installPack(t.Context(), r, PackArgs{Name: LLMPack}); err != nil {
		t.Fatal(err)
	}
	if n := agent.count("pack.configure"); n != 1 || !strings.Contains(r.Result, "1.0.0") {
		t.Errorf("%d addresses opened, %q", n, r.Result)
	}
	if v, _ := r.Store.Setting(t.Context(), settingPacksChanged); v == "" {
		t.Error("the panel goes on with what it knew")
	}
	agent.on("pack.install", func(map[string]any) (any, error) { return nil, errors.New("wrong checksum") })
	if err := installPack(t.Context(), r, PackArgs{Name: LLMPack}); err == nil {
		t.Error("a failure went unnoticed")
	}
}

func TestRemovePack(t *testing.T) {
	for _, conversations := range []bool{false, true} {
		r, agent := newRun(t)
		setUpAI(t, r.Deps, "anthropic", func(*AIConfig) {})
		set(t, r.Deps, map[string]string{"logcheck.ai": "1", "logcheck.every": "six_hours", "ai.key": "old"})
		if _, err := r.Store.DB.Exec("INSERT INTO users (id, name, email, role, created_at, password_hash) VALUES (1, 'x', 'x@example.com', 'owner', 1, 'x'); INSERT INTO ai_conversations (user_id, title, messages_enc, updated_at) VALUES (1, 'x', x'00', 1)"); err != nil {
			t.Fatal(err)
		}
		left := func(query string) (n int) {
			if err := r.Store.DB.QueryRow(query).Scan(&n); err != nil {
				t.Fatal(err)
			}
			return n
		}
		secrets := func() int {
			return left("SELECT (SELECT count(*) FROM ai_providers) + (SELECT count(*) FROM ai_consents) + (SELECT count(*) FROM settings WHERE key LIKE 'ai.%' OR key LIKE 'logcheck.ai%')")
		}
		agent.on("pack.remove", func(map[string]any) (any, error) { return nil, errors.New("dpkg is busy") })
		if err := removePack(t.Context(), r, PackRemoveArgs{Name: LLMPack, Conversations: conversations}); err == nil || secrets() != 0 {
			t.Errorf("after a failure: %v, %d", err, secrets())
		}
		if left("SELECT count(*) FROM ai_conversations") != 1 {
			t.Error("a failed removal deletes the conversations")
		}
		agent.on("pack.remove", func(map[string]any) (any, error) { return struct{}{}, nil })
		canceled, cancel := context.WithCancel(t.Context())
		cancel() // the pack may be gone already, so the rest has to follow
		if err := removePack(canceled, r, PackRemoveArgs{Name: LLMPack, Conversations: conversations}); err != nil {
			t.Fatal(err)
		}
		if n := left("SELECT count(*) FROM ai_conversations"); secrets() != 0 || (n == 0) != conversations || !strings.Contains(r.Result, "API keys") {
			t.Errorf("%d secrets, %d conversations: %s", secrets(), n, r.Result)
		}
		if v, _ := r.Store.Setting(t.Context(), settingLogEvery); v != LogCheckSixHours {
			t.Error("the log check lost its own settings")
		}
	}
}

func TestPackAlert(t *testing.T) {
	r, agent := newRun(t)
	for _, c := range []struct {
		state string
		open  int
	}{{PackUnfit, 1}, {PackReady, 0}, {PackBroken, 1}, {PackUnfit, 1}, {"", 0}} {
		agent.on("pack.list", func(map[string]any) (any, error) {
			if c.state == "" {
				return ops.PackListOut{}, nil
			}
			return ops.PackListOut{Packs: []ops.Pack{{Name: LLMPack, State: c.state}}}, nil
		})
		if err := checkPacks(t.Context(), r.Deps); err != nil {
			t.Fatal(err)
		}
		open, err := r.Store.ListAlerts(t.Context(), 1)
		if err != nil || len(open) != c.open {
			t.Errorf("%q: %d alerts, %v", c.state, len(open), err)
		}
		if c.state == PackUnfit && !strings.Contains(open[0].Title, "doesn't fit") {
			t.Errorf("an old text: %s", open[0].Title)
		}
	}
}

func TestModuleStates(t *testing.T) {
	r, agent := newRun(t)
	pack := packtest.New(t, packtest.Reply{})
	withPack(r, agent, pack)
	c := aiConfig(t, r.Deps)
	look := func() string {
		state, _, err := r.module().Look(t.Context(), r.Store, r.Agent)
		if err != nil {
			t.Fatal(err)
		}
		return state
	}
	bad := packtest.Hello()
	bad.Protocol = protocol.Version + 1
	pack.Describe(bad)
	if got := look(); got != PackUnfit {
		t.Errorf("another protocol: %s", got)
	}
	if _, err := r.module().Client(t.Context(), r.Store, r.Agent, r.Box, c, AIPin{}); !errors.Is(err, ErrModule(PackUnfit)) {
		t.Errorf("%v", err)
	}
	pack.Describe(packtest.Hello())
	set(t, r.Deps, map[string]string{settingPacksChanged: "2"})
	if got := look(); got != PackReady {
		t.Errorf("after an update: %s", got)
	}
	r.Module = &Module{Socket: "/nowhere"}
	if got := look(); got != PackBroken {
		t.Errorf("no answer: %s", got)
	}
	if !features.Known(logCheckFeature) {
		t.Error("the log check can't be switched on")
	}
}
