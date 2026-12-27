package siteops

import (
	"bytes"
	"context"
	_ "embed"
	"encoding/json"
	"os"
	"path"
	"strings"

	"bulwarkcp/internal/agent/exec"
	"bulwarkcp/internal/agent/ops"
	"bulwarkcp/internal/agent/proto"
)

//go:embed wordpress_updates.php
var wordPressUpdater string

const (
	maxWordPressUpdates = 200
	maxWordPressText    = 120
)

// WordPressUpdatesIn goes to a service that runs as the site user. Step is check, minor, all, or finish: a check after an installation.
type WordPressUpdatesIn struct {
	Site    string `json:"site"`
	Docroot string `json:"docroot"`
	PHP     string `json:"php"`
	Host    string `json:"host"`
	HTTPS   bool   `json:"https"`
	Step    string `json:"step"`
}

type WordPressReply struct {
	Error   string                `json:"error"`
	Version string                `json:"version"`
	Updates []ops.WordPressUpdate `json:"updates"`
	Failed  []string              `json:"failed"`
	Broken  bool                  `json:"broken"`
}

// WordPressUpdates runs WordPress' own updater, with the code of all plugins: nothing it says can be trusted.
func WordPressUpdates(ctx context.Context, root *os.Root, in WordPressUpdatesIn) (reply WordPressReply, err error) {
	dir, err := wordPressPath(root, in.Docroot, in.PHP)
	if err != nil {
		return reply, err
	}
	input, err := json.Marshal(struct {
		WordPressUpdatesIn
		Path string `json:"path"`
	}{in, dir})
	if err != nil {
		return reply, err
	}
	out, err := runWordPress(ctx, in.PHP, wordPressUpdater, input)
	if ctx.Err() != nil {
		return reply, ctx.Err()
	}
	return readWordPressReply(out, err)
}

// wordPressPath finds WordPress and the PHP for it.
func wordPressPath(root *os.Root, docroot, php string) (string, error) {
	dir, err := resolve(root, docroot)
	if err != nil {
		return "", err
	}
	if _, err := root.Stat(path.Join(dir, "wp-load.php")); err != nil {
		return "", proto.Errorf("not_found", "there is no WordPress in the public folder")
	}
	return path.Join(root.Name(), dir), executable(PHPBinary(php))
}

func runWordPress(ctx context.Context, php, script string, input []byte) (string, error) {
	return exec.Run(ctx, exec.Cmd{
		Bin: exec.Env, Env: os.Environ(), Stdin: bytes.NewReader(input),
		Args: []string{PHPBinary(php), "-d", "display_errors=0", "-d", "log_errors=0", "-d", "memory_limit=512M", "-r", script},
	})
}

func readWordPressReply(out string, failure error) (reply WordPressReply, err error) {
	_, after, ok := strings.CutLast(out, "\nbcp:")
	if failure != nil || !ok {
		return reply, proto.Errorf("failed", "WordPress or one of its plugins stopped with an error. The PHP log of the site may say more")
	}
	line, _, _ := strings.Cut(after, "\n")
	if err := json.Unmarshal([]byte(line), &reply); err != nil {
		return WordPressReply{}, proto.Errorf("failed", "WordPress gave no valid answer")
	}
	if reply.Error != "" {
		return WordPressReply{}, proto.Errorf("failed", "%s", printable(strings.TrimRight(reply.Error, ".")))
	}
	return reply, nil
}

// Clean limits what the site can put into the panel.
func (r WordPressReply) Clean() WordPressReply {
	short := func(s string) string {
		s = strings.ToValidUTF8(printable(s), "?")
		if runes := []rune(s); len(runes) > maxWordPressText {
			return string(runes[:maxWordPressText]) + "…"
		}
		return s
	}
	out := WordPressReply{Version: short(r.Version), Broken: r.Broken, Updates: []ops.WordPressUpdate{}, Failed: []string{}}
	for _, u := range r.Updates[:min(len(r.Updates), maxWordPressUpdates)] {
		if u.Kind != "core" && u.Kind != "theme" {
			u.Kind = "plugin"
		}
		out.Updates = append(out.Updates, ops.WordPressUpdate{Kind: u.Kind, Name: short(u.Name), From: short(u.From), To: short(u.To)})
	}
	for _, name := range r.Failed[:min(len(r.Failed), maxWordPressUpdates)] {
		out.Failed = append(out.Failed, short(name))
	}
	return out
}
