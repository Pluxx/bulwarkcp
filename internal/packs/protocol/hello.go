package protocol

// Hello describes a pack. It costs nothing to ask: no key, no network.
type Hello struct {
	Name      string     `json:"name"`
	Version   string     `json:"version"`
	Protocol  int        `json:"protocol"`
	Providers []Provider `json:"providers"`
}

// Provider is a company, or a server of the operator's own, that runs models.
type Provider struct {
	ID       string `json:"id"`
	Name     string `json:"name"`
	Company  string `json:"company"`
	Country  string `json:"country"`
	NeedsKey bool   `json:"needs_key"`
	KeyURL   string `json:"key_url,omitzero"` // where an owner gets one
	// Own is a server whose address the owner enters. It costs nothing, and its models aren't known here.
	Own     bool     `json:"own,omitzero"`
	Formats []Choice `json:"formats,omitzero"` // of an own server
	Regions []Choice `json:"regions,omitzero"` // other addresses of the same provider
	Models  []Model  `json:"models,omitzero"`
	// DefaultModel is offered for conversations, SmallModel for the log check, summaries and drafts.
	DefaultModel string `json:"default_model,omitzero"`
	SmallModel   string `json:"small_model,omitzero"`
	// Notice says who gets the data and what happens to it there, as far as the provider states it. What is sent depends on
	// the feature and is said by the panel.
	Notice string `json:"notice"`
}

type Choice struct {
	ID     string `json:"id"`
	Name   string `json:"name"`
	Notice string `json:"notice,omitzero"`
}

// Model has prices in US dollars for a million tokens.
type Model struct {
	ID     string  `json:"id"`
	Name   string  `json:"name"`
	Input  float64 `json:"input"`
	Output float64 `json:"output"`
	Notice string  `json:"notice,omitzero"` // what differs from the provider's
}

// Provider returns the one with this ID, or nil.
func (h Hello) Provider(id string) *Provider {
	for i := range h.Providers {
		if h.Providers[i].ID == id {
			return &h.Providers[i]
		}
	}
	return nil
}
