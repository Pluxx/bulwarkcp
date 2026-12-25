package jobs

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strconv"
	"time"

	"bulwarkcp/internal/agent/ops"
	"bulwarkcp/internal/store/db"
)

const (
	packInstall = "pack.install"
	packRemove  = "pack.remove"

	// settingPacksChanged tells the other process that what it remembers about a pack is out of date.
	settingPacksChanged = "packs.changed"
)

type PackInfo struct{ Name, Title, Summary, Cost string }

// Packs are the optional packages that the panel knows (ADR 029).
var Packs = []PackInfo{{
	Name: LLMPack, Title: "LLM Module",
	Summary: "Connects the panel with AI providers: Anthropic, Google, OpenAI, Mistral, DeepSeek or a server of your own. The assistant and the AI of the log check need it.",
	Cost:    "About 15 MB of disk space. It uses memory only while an AI answers.",
}}

type (
	PackArgs struct {
		Name string `json:"name"`
	}
	PackRemoveArgs struct {
		Name          string `json:"name"`
		Conversations bool   `json:"conversations"` // delete them, too
	}
)

func packTitle(name string) string {
	if i := slices.IndexFunc(Packs, func(p PackInfo) bool { return p.Name == name }); i >= 0 {
		return Packs[i].Title
	}
	return name
}

func PackInstallSpec(name string) Spec {
	return Spec{Kind: packInstall, Title: "Install the " + packTitle(name), Lock: SystemLock, Args: PackArgs{Name: name}}
}

func PackRemoveSpec(a PackRemoveArgs) Spec {
	return Spec{Kind: packRemove, Title: "Remove the " + packTitle(a.Name), Lock: SystemLock, Args: a}
}

func packChanged(ctx context.Context, r *Run) error {
	err := r.Store.SetSetting(ctx, db.SetSettingParams{Key: settingPacksChanged, Value: strconv.FormatInt(time.Now().UnixNano(), 10)})
	return errors.Join(err, systemChanged(ctx, r))
}

func installPack(ctx context.Context, r *Run, a PackArgs) error {
	out, err := r.Agent.PackInstall(ctx, ops.PackInstallIn{Name: a.Name})
	after := context.WithoutCancel(ctx)
	if err != nil {
		return errors.Join(err, packChanged(after, r))
	}
	r.Result = "Installed version " + out.Version
	return errors.Join(allowStoredServer(after, r), packChanged(after, r), checkPacks(after, r.Deps))
}

// allowStoredServer opens the way to the own server again, which is part of what a removal deletes.
func allowStoredServer(ctx context.Context, r *Run) error {
	c, err := LoadAIConfig(ctx, r.Store)
	if err != nil || c.BaseURL == "" {
		return err
	}
	if err := AllowAIServer(ctx, r.Agent, c.BaseURL); err != nil {
		return fmt.Errorf("the pack is installed, but it can't reach your AI server; save its address in the settings again: %w", err)
	}
	return nil
}

// RemovePack is for the command line, where no job runs.
func RemovePack(ctx context.Context, d *Deps, name string) error {
	return removePack(ctx, &Run{Deps: d}, PackRemoveArgs{Name: name})
}

func removePack(ctx context.Context, r *Run, a PackRemoveArgs) error {
	ctx = context.WithoutCancel(ctx)
	// Before the pack, so that no key can stay behind when the removal ends halfway. A second run finds nothing and goes on.
	err := r.Store.Tx(ctx, func(q *db.Queries) error {
		return errors.Join(q.DeleteAiProviders(ctx), q.WithdrawAiConsents(ctx, nil), q.DeleteAiSettings(ctx))
	})
	if err != nil {
		return fmt.Errorf("delete the keys and settings of the pack: %w", err)
	}
	if _, err := r.Agent.PackRemove(ctx, ops.PackRemoveIn{Name: a.Name}); err != nil {
		return errors.Join(fmt.Errorf("the keys and settings are deleted, but the pack is still there; remove it again: %w", err), packChanged(ctx, r))
	}
	r.Result = "Deleted the pack with its API keys, consents and settings. The conversations stay readable."
	if a.Conversations { // last, since nothing brings them back if the removal fails
		conversations, err := r.Store.DeleteAllConversations(ctx)
		if err != nil {
			return errors.Join(fmt.Errorf("the pack is deleted, but its conversations are still there; install it and remove it again: %w", err), packChanged(ctx, r), checkPacks(ctx, r.Deps))
		}
		r.Result = fmt.Sprintf("Deleted the pack with its API keys, consents and settings, and %d conversations.", conversations)
	}
	return errors.Join(packChanged(ctx, r), checkPacks(ctx, r.Deps))
}

func packAlert(name string) string { return "pack:" + name }

// checkPacks opens an alert for each pack that doesn't work, and closes the others.
func checkPacks(ctx context.Context, d *Deps) error {
	out, err := d.Agent.PackList(ops.WithActor(ctx, "system"), ops.PackListIn{})
	if err != nil {
		return fmt.Errorf("list the packs: %w", err)
	}
	var problems []error
	for _, known := range Packs {
		i := slices.IndexFunc(out.Packs, func(p ops.Pack) bool { return p.Name == known.Name })
		if i < 0 || out.Packs[i].State == PackReady {
			problems = append(problems, ClearAlert(ctx, d, packAlert(known.Name)))
			continue
		}
		a := Alert{Key: packAlert(known.Name), Cause: out.Packs[i].State, Severity: "warning", Title: "The " + known.Title + " doesn't work", Detail: "Everything that needs it is paused. Install it again under System, Components."}
		if out.Packs[i].State == PackUnfit {
			a.Title, a.Detail = "The "+known.Title+" doesn't fit this version of the panel", "Everything that needs it is paused. Update it under System, Components."
		}
		problems = append(problems, RaiseAlert(ctx, d, a))
	}
	return errors.Join(problems...)
}

func init() {
	Handle(packInstall, installPack)
	Handle(packRemove, removePack)
	Every("packs", 24*time.Hour, checkPacks) // first shortly after the start, so also after an update of the panel
}
