package jobs

import (
	"cmp"
	"context"
	"encoding/base64"
	"errors"
	"fmt"
	"strconv"
	"time"

	"bulwarkcp/internal/secrets"
	"bulwarkcp/internal/store"
	"bulwarkcp/internal/store/db"
)

const (
	defaultAIBudget = 2000 // cents
	microPerCent    = 10_000

	// OwnProvider is a server of the operator's own. It is the only one without a price, and it may do without a key.
	OwnProvider = "own"

	// Before the LLM Module there was one provider, and only settings.
	settingAIVersion   = "ai.version"
	aiVersion          = "2"
	oldAIKeyLabel      = "settings:ai.key:value"
	oldAIProvider      = "anthropic"
	oldAIModel         = "claude-opus-5-6"
	OldOwnServerFormat = "anthropic"
)

// oldAINames are what the LLM Module calls the providers of the version before it.
var oldAINames = map[string]string{oldAIProvider: "Anthropic (Claude)", OwnProvider: "Your own server"}

// AIPurpose is what data is sent for. Each needs a consent of its own for each provider.
type AIPurpose string

const (
	ForAssistant AIPurpose = "assistant"
	ForLogCheck  AIPurpose = "logcheck"
)

// AIProvider is what an owner entered for one provider.
type AIProvider struct {
	Name     string // from the module, to show it while that is away
	Region   string
	key      []byte // sealed
	keyLabel string
	consents map[AIPurpose]string // with the region or address each was given for
}

func (p AIProvider) HasKey() bool { return len(p.key) > 0 }

func (p AIProvider) OpenKey(box *secrets.Box) (string, error) {
	if len(p.key) == 0 {
		return "", nil
	}
	key, err := box.Open(p.keyLabel, p.key)
	if err != nil {
		return "", fmt.Errorf("open the AI key: %w", err)
	}
	return string(key), nil
}

// AIPin is where data goes and what answers there. The history of a conversation belongs to it.
type AIPin struct {
	Provider string `json:"provider"`
	Region   string `json:"region,omitempty"`
	BaseURL  string `json:"base_url,omitempty"`
	Format   string `json:"format,omitempty"`
	Model    string `json:"model"`
}

// SamePlace compares everything but the model.
func (p AIPin) SamePlace(other AIPin) bool {
	p.Model = other.Model
	return p == other
}

// AIConfig is what an owner chose for everything that asks a model. The log check has its own choice of provider and model.
type AIConfig struct {
	Enabled         bool
	Provider, Model string
	SmallModel      string // for explanations, drafts and summaries; empty for the same one
	Budget          int64  // cents a month
	Files           bool   // the assistant may read files of sites
	Summary         bool   // the report starts with a summary in plain words
	BaseURL, Format string // of the own server
	Providers       map[string]AIProvider
	old             bool // the version before the LLM Module wrote last
}

// Pin describes a provider as it is set up now.
func (c AIConfig) Pin(provider, model string) AIPin {
	p := AIPin{Provider: provider, Model: model, Region: c.Providers[provider].Region}
	if provider == OwnProvider {
		p.BaseURL, p.Format = c.BaseURL, c.Format
	}
	return p
}

// place is what a consent is bound to besides the provider.
func (c AIConfig) place(provider string) string {
	if provider == OwnProvider {
		return c.BaseURL
	}
	return c.Providers[provider].Region
}

func (c AIConfig) Consent(purpose AIPurpose, provider string) bool {
	place, given := c.Providers[provider].consents[purpose]
	return given && place == c.place(provider)
}

// May says whether data can go to a provider for a purpose: with consent, and with everything needed to get in.
func (c AIConfig) May(purpose AIPurpose, provider string) bool {
	if provider == OwnProvider {
		return c.BaseURL != "" && c.Consent(purpose, provider)
	}
	return c.Providers[provider].HasKey() && c.Consent(purpose, provider)
}

func (c AIConfig) Ready() bool { return c.Enabled && c.Model != "" && c.May(ForAssistant, c.Provider) }

// ModelFor returns the cheaper model for small tasks, if there is one.
func (c AIConfig) ModelFor(small bool) string {
	if small {
		return cmp.Or(c.SmallModel, c.Model)
	}
	return c.Model
}

func aiKeyLabel(provider string) string { return "ai_providers:" + provider + ":key" }

func LoadAIConfig(ctx context.Context, st *store.Store) (AIConfig, error) {
	return loadAIConfig(ctx, st.Queries)
}

func settingIn(ctx context.Context, q *db.Queries, key string) (string, error) {
	return (&store.Store{Queries: q}).Setting(ctx, key)
}

func loadAIConfig(ctx context.Context, q *db.Queries) (c AIConfig, err error) {
	v := map[string]string{}
	for _, name := range []string{"version", "enabled", "consent", "provider", "base_url", "format", "model", "small_model", "budget_cents", "files", "summary", "key"} {
		if v[name], err = settingIn(ctx, q, "ai."+name); err != nil {
			return c, fmt.Errorf("read the AI settings: %w", err)
		}
	}
	c = AIConfig{
		Enabled: v["enabled"] == "1", Provider: v["provider"], BaseURL: v["base_url"], Format: v["format"], Model: v["model"],
		SmallModel: v["small_model"], Budget: defaultAIBudget, Files: v["files"] == "1", Summary: v["summary"] == "1", Providers: map[string]AIProvider{},
	}
	if v["budget_cents"] != "" {
		if c.Budget, err = strconv.ParseInt(v["budget_cents"], 10, 64); err != nil {
			return c, fmt.Errorf("read the AI budget: %w", err)
		}
	}
	// Only the version before the LLM Module writes ai.consent. It does so again after a rollback, and then its key and consent count,
	// also when they were taken back there.
	c.old = v["version"] != aiVersion || v["consent"] != ""
	if v["version"] == aiVersion {
		if err := c.readProviders(ctx, q); err != nil {
			return c, err
		}
	}
	if !c.old {
		return c, nil
	}
	return c, c.readOld(v)
}

// readOld understands the settings of the version before the LLM Module, so that they go on working without a new consent. They replace
// everything that is stored for their provider.
func (c *AIConfig) readOld(v map[string]string) error {
	if v["provider"] == "" && v["key"] == "" && v["consent"] == "" { // nobody ever saved them
		return nil
	}
	if c.Provider == OwnProvider {
		c.Format = OldOwnServerFormat
	} else {
		c.Provider, c.BaseURL = oldAIProvider, ""
	}
	c.Model = cmp.Or(c.Model, oldAIModel)
	key, err := base64.StdEncoding.DecodeString(v["key"])
	if err != nil {
		return fmt.Errorf("read the AI key: %w", err)
	}
	consents := map[AIPurpose]string{}
	if v["consent"] == "1" {
		consents[ForAssistant] = c.place(c.Provider)
	}
	c.Providers[c.Provider] = AIProvider{Name: oldAINames[c.Provider], key: key, keyLabel: oldAIKeyLabel, consents: consents}
	return nil
}

func (c *AIConfig) readProviders(ctx context.Context, q *db.Queries) error {
	rows, err := q.ListAiProviders(ctx)
	if err != nil {
		return fmt.Errorf("read the AI providers: %w", err)
	}
	for _, r := range rows {
		c.Providers[r.ID] = AIProvider{Name: r.Name, Region: r.Region, key: r.KeyEnc, keyLabel: aiKeyLabel(r.ID), consents: map[AIPurpose]string{}}
	}
	consents, err := q.ListAiConsents(ctx)
	if err != nil {
		return fmt.Errorf("read the AI consents: %w", err)
	}
	for _, g := range consents {
		if p, ok := c.Providers[g.Provider]; ok {
			p.consents[AIPurpose(g.Purpose)] = g.Place
		}
	}
	return nil
}

// ChangeAI runs change in one transaction with the current settings. Old ones are brought to the new form first.
func ChangeAI(ctx context.Context, st *store.Store, box *secrets.Box, change func(q *db.Queries, c AIConfig) error) error {
	return st.Tx(ctx, func(q *db.Queries) error {
		c, err := loadAIConfig(ctx, q)
		if err != nil {
			return err
		}
		if err := adoptAI(ctx, q, box, c); err != nil {
			return fmt.Errorf("take over the AI settings: %w", err)
		}
		if c, err = loadAIConfig(ctx, q); err != nil {
			return err
		}
		return change(q, c)
	})
}

func adoptAI(ctx context.Context, q *db.Queries, box *secrets.Box, c AIConfig) error {
	if !c.old {
		return nil
	}
	if p, ok := c.Providers[c.Provider]; ok {
		key, err := p.OpenKey(box)
		if err != nil {
			return err
		}
		if err := errors.Join(q.DeleteAiProvider(ctx, c.Provider), q.WithdrawAiConsents(ctx, &c.Provider)); err != nil {
			return err
		}
		if err := SaveAIProvider(ctx, q, box, c.Provider, p.Name, key, p.Region); err != nil {
			return err
		}
		if err := SetAIConsent(ctx, q, c, c.Provider, ForAssistant, c.Consent(ForAssistant, c.Provider)); err != nil {
			return err
		}
	}
	for _, name := range []string{"key", "consent"} { // a key that is deleted later must not stay here
		if err := q.SetSetting(ctx, db.SetSettingParams{Key: "ai." + name, Value: ""}); err != nil {
			return err
		}
	}
	if err := SaveAIConfig(ctx, q, c); err != nil {
		return err
	}
	return q.SetSetting(ctx, db.SetSettingParams{Key: settingAIVersion, Value: aiVersion})
}

func onOff(v bool) string {
	if v {
		return "1"
	}
	return "0"
}

// SaveAIConfig stores the choices, but not the providers. Call it inside of ChangeAI.
func SaveAIConfig(ctx context.Context, q *db.Queries, c AIConfig) error {
	for name, value := range map[string]string{
		"enabled": onOff(c.Enabled), "provider": c.Provider, "base_url": c.BaseURL, "format": c.Format, "model": c.Model, "small_model": c.SmallModel,
		"budget_cents": strconv.FormatInt(c.Budget, 10), "files": onOff(c.Files), "summary": onOff(c.Summary),
	} {
		if err := q.SetSetting(ctx, db.SetSettingParams{Key: "ai." + name, Value: value}); err != nil {
			return fmt.Errorf("save the AI settings: %w", err)
		}
	}
	return nil
}

func SaveAIProvider(ctx context.Context, q *db.Queries, box *secrets.Box, id, name, key, region string) error {
	sealed := []byte{}
	if key != "" {
		sealed = box.Seal(aiKeyLabel(id), []byte(key))
	}
	if err := q.SaveAiProvider(ctx, db.SaveAiProviderParams{ID: id, Name: name, KeyEnc: sealed, Region: region}); err != nil {
		return fmt.Errorf("save the AI provider: %w", err)
	}
	return nil
}

// SetAIConsent gives or takes back a consent for a provider as c describes it, with its region or address.
func SetAIConsent(ctx context.Context, q *db.Queries, c AIConfig, provider string, purpose AIPurpose, given bool) (err error) {
	if given {
		err = q.GiveAiConsent(ctx, db.GiveAiConsentParams{Provider: provider, Purpose: string(purpose), Place: c.place(provider), At: time.Now().Unix()})
	} else {
		err = q.WithdrawAiConsent(ctx, db.WithdrawAiConsentParams{Provider: provider, Purpose: string(purpose)})
	}
	if err != nil {
		return fmt.Errorf("save the consent: %w", err)
	}
	return nil
}
