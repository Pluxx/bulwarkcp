package jobs

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"net/url"
	"slices"
	"strings"
	"sync"
	"time"

	"bulwarkcp/internal/agent/ops"
	"bulwarkcp/internal/assistant"
	"bulwarkcp/internal/packs/protocol"
	"bulwarkcp/internal/redact"
	"bulwarkcp/internal/secrets"
	"bulwarkcp/internal/store"
)

const (
	LLMPack = "llm"

	// packSocket is where systemd starts the LLM Module.
	packSocket = "/run/bulwarkcp/pack-llm.sock"
	moduleAge  = time.Minute
	helloLimit = 10 * time.Second
)

// States of a pack. All but the first come from the agent, too.
const (
	PackMissing = "missing"
	PackReady   = "ready"
	PackUnfit   = "unfit"
	PackBroken  = "broken"
)

// Module remembers what the LLM Module says about itself: each question to it starts a process.
type Module struct {
	Socket string // for tests

	mu      sync.Mutex
	changed string // setting settingPacksChanged at the last look
	at      time.Time
	state   string
	version string // that hello belongs to
	hello   protocol.Hello
}

func (m *Module) pack() protocol.Client { return protocol.Client{Socket: cmp.Or(m.Socket, packSocket)} }

// Look returns the state, and the catalogue when it is PackReady.
func (m *Module) Look(ctx context.Context, st *store.Store, agent *ops.Client) (string, protocol.Hello, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	changed, err := st.Setting(ctx, settingPacksChanged)
	if err != nil {
		return PackBroken, protocol.Hello{}, fmt.Errorf("read the state of the packs: %w", err)
	}
	if m.state == "" || m.changed != changed || time.Since(m.at) > moduleAge {
		state, err := m.look(ctx, agent, m.changed != changed)
		if err != nil {
			return PackBroken, protocol.Hello{}, err
		}
		m.state, m.changed, m.at = state, changed, time.Now()
	}
	if m.state != PackReady {
		return m.state, protocol.Hello{}, nil
	}
	return m.state, m.hello, nil
}

func (m *Module) look(ctx context.Context, agent *ops.Client, again bool) (string, error) {
	out, err := agent.PackList(ctx, ops.PackListIn{})
	if err != nil {
		return "", fmt.Errorf("list the packs: %w", err)
	}
	i := slices.IndexFunc(out.Packs, func(p ops.Pack) bool { return p.Name == LLMPack })
	if i < 0 {
		return PackMissing, nil
	}
	pack := out.Packs[i]
	if pack.State != PackReady || (!again && pack.Version == m.version) {
		return pack.State, nil
	}
	ask, cancel := context.WithTimeout(ctx, helloLimit)
	defer cancel()
	hello, err := m.pack().Hello(ask)
	switch {
	case ctx.Err() != nil: // says nothing about the module
		return "", ctx.Err()
	case errors.Is(err, protocol.ErrProtocol):
		return PackUnfit, nil
	case err != nil:
		return PackBroken, nil
	}
	m.version, m.hello = pack.Version, cleanHello(hello)
	return PackReady, nil
}

const maxModuleText = 2000

func clip(s string, limit int) string {
	if r := []rune(s); len(r) > limit {
		return string(r[:limit-1]) + "…"
	}
	return s
}

func moduleText(s string) string {
	return clip(strings.Join(strings.Fields(redact.Clean(s)), " "), maxModuleText)
}

func cleanChoices(list []protocol.Choice) []protocol.Choice {
	out := make([]protocol.Choice, len(list))
	for i, c := range list {
		out[i] = protocol.Choice{ID: c.ID, Name: moduleText(c.Name), Notice: moduleText(c.Notice)}
	}
	return out
}

// cleanHello trusts no text of the module, which ends up in pages and links.
func cleanHello(h protocol.Hello) protocol.Hello {
	providers := make([]protocol.Provider, len(h.Providers))
	for i, p := range h.Providers {
		p.Name, p.Company, p.Country, p.Notice = moduleText(p.Name), moduleText(p.Company), moduleText(p.Country), moduleText(p.Notice)
		if u, err := url.Parse(p.KeyURL); err != nil || u.Scheme != "https" || u.Hostname() == "" || u.User != nil {
			p.KeyURL = ""
		}
		p.Own, p.NeedsKey = p.ID == OwnProvider, p.ID != OwnProvider // the panel decides what is free, not the module
		p.Formats, p.Regions = cleanChoices(p.Formats), cleanChoices(p.Regions)
		p.Models = slices.Clone(p.Models)
		for j := range p.Models {
			p.Models[j].Name, p.Models[j].Notice = moduleText(p.Models[j].Name), moduleText(p.Models[j].Notice)
		}
		providers[i] = p
	}
	h.Providers = providers
	return h
}

// ErrModule says that the module can't be used at the moment. Its text is the state.
type ErrModule string

func (e ErrModule) Error() string { return "the LLM Module is " + string(e) }

// Client prepares calls to what the pin names. The key is the one that is stored now.
func (m *Module) Client(ctx context.Context, st *store.Store, agent *ops.Client, box *secrets.Box, c AIConfig, pin AIPin) (assistant.Client, error) {
	state, hello, err := m.Look(ctx, st, agent)
	if err != nil {
		return assistant.Client{}, err
	}
	if state != PackReady {
		return assistant.Client{}, ErrModule(state)
	}
	key, err := c.Providers[pin.Provider].OpenKey(box)
	if err != nil {
		return assistant.Client{}, err
	}
	out := assistant.Client{Pack: m.pack(), Free: pin.Provider == OwnProvider, Target: protocol.Target{
		Provider: pin.Provider, Model: pin.Model, Key: protocol.Secret(key), Region: pin.Region, BaseURL: pin.BaseURL, Format: pin.Format,
	}}
	if p := hello.Provider(pin.Provider); p != nil {
		if i := slices.IndexFunc(p.Models, func(model protocol.Model) bool { return model.ID == pin.Model }); i >= 0 {
			out.Price = assistant.Price{Input: p.Models[i].Input, Output: p.Models[i].Output}
		}
	}
	return out, nil
}

var sharedModule Module

// SharedModule is the one of this process.
func SharedModule() *Module { return &sharedModule }

func (d *Deps) module() *Module { return cmp.Or(d.Module, SharedModule()) }
