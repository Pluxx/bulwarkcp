package siteops

import (
	"context"
	_ "embed"
	"encoding/json"
	"os"
	"strings"
	"time"

	"bulwarkcp/internal/agent/ops"
	"bulwarkcp/internal/agent/proto"
)

//go:embed wordpress_extensions.php
var wordPressExtensions string

const (
	maxWordPressExtensions = 1000
	wordPressWithPlugins   = 90 * time.Second // a plugin may hang; there has to be time left without it
)

// WordPressExtensionIn goes to a service that runs as the site user. Action is list, activate, deactivate or delete.
type WordPressExtensionIn struct {
	Site    string `json:"site"`
	Docroot string `json:"docroot"`
	PHP     string `json:"php"`
	Host    string `json:"host"`
	HTTPS   bool   `json:"https"`
	Action  string `json:"action"`
	Kind    string `json:"kind"`
	Slug    string `json:"slug"`
}

type WordPressExtensionsReply struct {
	Error      string                   `json:"error"`
	Done       bool                     `json:"done"` // of a change
	Version    string                   `json:"version"`
	Extensions []ops.WordPressExtension `json:"extensions"`
}

// WordPressExtensions lets WordPress itself do the work. A list needs no plugin. For a change they are loaded, because they may have to
// tidy up, but one that crashes or refuses can still be switched off and deleted: then WordPress does it without any of them.
func WordPressExtensions(ctx context.Context, root *os.Root, in WordPressExtensionIn) (WordPressExtensionsReply, error) {
	if in.Action == "list" {
		return changeWordPress(ctx, root, in, true)
	}
	limited, cancel := context.WithTimeout(ctx, wordPressWithPlugins)
	defer cancel()
	reply, err := changeWordPress(limited, root, in, false)
	if err == nil || in.Action == "activate" || ctx.Err() != nil {
		return reply, err
	}
	return changeWordPress(ctx, root, in, true)
}

func changeWordPress(ctx context.Context, root *os.Root, in WordPressExtensionIn, bare bool) (reply WordPressExtensionsReply, err error) {
	dir, err := wordPressPath(root, in.Docroot, in.PHP)
	if err != nil {
		return reply, err
	}
	input, err := json.Marshal(struct {
		WordPressExtensionIn
		Path string `json:"path"`
		Bare bool   `json:"bare"`
	}{in, dir, bare})
	if err != nil {
		return reply, err
	}
	out, err := runWordPress(ctx, in.PHP, wordPressExtensions, input)
	return readExtensionsReply(out, in.Action != "list", err)
}

func readExtensionsReply(out string, change bool, failure error) (reply WordPressExtensionsReply, err error) {
	_, after, ok := strings.CutLast(out, "\nbcp:")
	if failure != nil || !ok {
		return reply, proto.Errorf("failed", "WordPress or one of its plugins stopped with an error. The PHP log of the site may say more")
	}
	line, _, _ := strings.Cut(after, "\n")
	if json.Unmarshal([]byte(line), &reply) != nil || change && !reply.Done && reply.Error == "" {
		return WordPressExtensionsReply{}, proto.Errorf("failed", "WordPress gave no valid answer")
	}
	if reply.Error != "" {
		return WordPressExtensionsReply{}, proto.Errorf("failed", "%s", printable(strings.TrimRight(reply.Error, ".")))
	}
	return reply, nil
}

// Clean limits what the site can put into the panel.
func (r WordPressExtensionsReply) Clean() ops.SiteWordpressExtensionsOut {
	out := ops.SiteWordpressExtensionsOut{Version: shortText(r.Version), Extensions: []ops.WordPressExtension{}}
	seen := map[[2]string]bool{}
	for _, e := range r.Extensions {
		if e.Kind != "theme" {
			e.Kind = "plugin"
		}
		e.Slug, e.Name, e.Version, e.Update = shortText(e.Slug), shortText(e.Name), shortText(e.Version), shortText(e.Update)
		if key := [2]string{e.Kind, e.Slug}; e.Slug == "" || seen[key] {
			continue
		} else if seen[key] = true; len(seen) > maxWordPressExtensions {
			break
		}
		out.Extensions = append(out.Extensions, e)
	}
	return out
}

func shortText(s string) string {
	s = printable(s)
	if runes := []rune(s); len(runes) > maxWordPressText {
		return string(runes[:maxWordPressText]) + "…"
	}
	return s
}
