package jobs

import (
	"context"
	"encoding/base64"
	"errors"
	"net/http"
	"net/netip"
	"net/url"
	"strconv"
	"time"

	"bulwarkcp/internal/assistant"
	"bulwarkcp/internal/features"
	"bulwarkcp/internal/secrets"
	"bulwarkcp/internal/store"
	"bulwarkcp/internal/store/db"
)

const (
	aiKeyLabel      = "settings:ai.key:value"
	defaultAIBudget = 2000 // cents
	microPerCent    = 10_000

	AnthropicProvider = "anthropic"
	OwnProvider       = "own"
)

// AIConfig is what an owner chose for the assistant.
type AIConfig struct {
	Enabled, Consent bool
	Provider         string // anthropic, or own for a server of the operator
	BaseURL          string
	Model            string
	SmallModel       string // for explanations and drafts; empty for the same one
	Budget           int64  // cents a month
	Files            bool   // the assistant may read files of sites
	Summary          bool   // the report starts with a summary in plain words
	Key              []byte // sealed
}

func LoadAIConfig(ctx context.Context, st *store.Store) (c AIConfig, err error) {
	values := map[string]string{}
	for _, name := range []string{"enabled", "consent", "provider", "base_url", "model", "small_model", "budget_cents", "files", "summary", "key"} {
		if values[name], err = st.Setting(ctx, "ai."+name); err != nil {
			return c, err
		}
	}
	c = AIConfig{
		Enabled: values["enabled"] == "1", Consent: values["consent"] == "1", Provider: AnthropicProvider, BaseURL: values["base_url"], Model: values["model"],
		SmallModel: values["small_model"], Budget: defaultAIBudget, Files: values["files"] == "1", Summary: values["summary"] == "1",
	}
	if values["provider"] == OwnProvider {
		c.Provider = OwnProvider
	}
	if c.Model == "" {
		c.Model = assistant.DefaultModel
	}
	if v := values["budget_cents"]; v != "" {
		if c.Budget, err = strconv.ParseInt(v, 10, 64); err != nil {
			return c, err
		}
	}
	c.Key, err = base64.StdEncoding.DecodeString(values["key"])
	return c, err
}

func SaveAIConfig(ctx context.Context, q *db.Queries, c AIConfig) error {
	on := func(v bool) string {
		if v {
			return "1"
		}
		return "0"
	}
	for name, value := range map[string]string{
		"enabled": on(c.Enabled), "consent": on(c.Consent), "provider": c.Provider, "base_url": c.BaseURL, "model": c.Model, "small_model": c.SmallModel,
		"budget_cents": strconv.FormatInt(c.Budget, 10), "files": on(c.Files), "summary": on(c.Summary), "key": base64.StdEncoding.EncodeToString(c.Key),
	} {
		if err := q.SetSetting(ctx, db.SetSettingParams{Key: "ai." + name, Value: value}); err != nil {
			return err
		}
	}
	return nil
}

func (c AIConfig) Own() bool { return c.Provider == OwnProvider }

func (c AIConfig) Ready() bool { return c.Enabled && c.Consent && (c.Own() || len(c.Key) > 0) }

func (c AIConfig) OpenKey(box *secrets.Box) (string, error) {
	if len(c.Key) == 0 {
		return "", nil
	}
	key, err := box.Open(aiKeyLabel, c.Key)
	return string(key), err
}

func (c *AIConfig) SetKey(box *secrets.Box, plain string) {
	c.Key = nil
	if plain != "" {
		c.Key = box.Seal(aiKeyLabel, []byte(plain))
	}
}

// Client talks to the chosen provider. For small tasks it uses the cheaper model, if there is one.
func (c AIConfig) Client(box *secrets.Box, small bool) (assistant.Client, error) {
	key, err := c.OpenKey(box)
	out := assistant.Client{Key: key, Model: c.Model, Own: c.Own()}
	if small && c.SmallModel != "" {
		out.Model = c.SmallModel
	}
	if c.Own() {
		out.BaseURL = c.BaseURL
		// Without redirects the key and the data only ever go to the address the owner entered.
		out.HTTP = &http.Client{CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	}
	return out, err
}

// CheckAIServer accepts https anywhere, and plain http only inside the own network.
func CheckAIServer(address string) error {
	u, err := url.Parse(address)
	if err != nil || u.Hostname() == "" || u.User != nil || u.RawQuery != "" || u.Fragment != "" || (u.Scheme != "https" && u.Scheme != "http") {
		return errors.New("enter a full address, such as http://127.0.0.1:11434")
	}
	if u.Scheme == "https" || u.Hostname() == "localhost" {
		return nil
	}
	if ip, err := netip.ParseAddr(u.Hostname()); err == nil && (ip.IsLoopback() || ip.IsPrivate()) {
		return nil
	}
	return errors.New("use https, or the IP address of a server in your own network")
}

func AIMonth() string { return time.Now().UTC().Format("2006-01") }

var ErrAIOff = &assistant.Failure{Code: "switched_off", Message: "The assistant was switched off."}

// SpendAI returns the function that records what a call used and says when the month's budget is gone. Before each model
// call it is asked with nothing used. share is the part of the budget one person may use; 1 for all of it.
func SpendAI(st *store.Store, userID, share int64) func(context.Context, assistant.Usage) error {
	return func(ctx context.Context, used assistant.Usage) error {
		c, err := LoadAIConfig(ctx, st) // again each time, since an answer can take minutes
		if err != nil {
			return err
		}
		month := AIMonth()
		if used == (assistant.Usage{}) {
			if !c.Ready() || !features.Enabled(ctx, st, "assistant") {
				return ErrAIOff
			}
		} else if err := st.AddAiUsage(ctx, db.AddAiUsageParams{Month: month, UserID: userID, InputTokens: used.Input, OutputTokens: used.Output, CostMicro: used.Cost}); err != nil {
			return err
		}
		if c.Own() {
			return nil
		}
		total, err := st.AiUsed(ctx, month)
		if err != nil {
			return err
		}
		if total.Cost >= c.Budget*microPerCent {
			return &assistant.Failure{Code: "budget_used", Message: "The AI budget of this month is used up. An owner can raise it in the settings."}
		}
		if share <= 1 {
			return nil
		}
		own, err := st.AiCostBy(ctx, db.AiCostByParams{Month: month, UserID: userID})
		if err == nil && own >= c.Budget*microPerCent/share {
			err = &assistant.Failure{Code: "budget_used", Message: "Your share of this month's AI budget is used up. An owner can raise the budget in the settings."}
		}
		return err
	}
}
