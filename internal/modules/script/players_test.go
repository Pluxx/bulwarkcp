package script

import (
	"encoding/json"
	"fmt"
	"maps"
	"net/http"
	"os"
	"slices"
	"strings"
	"testing"

	"bulwarkcp/internal/modules"
	"bulwarkcp/internal/recipes"
	files "bulwarkcp/recipes"
)

// game answers commands like Paper 1.21.4 does, with the prompt of rcon-cli in front.
type game struct {
	*server
	says map[string]string
}

func newGame(t *testing.T, kind string) *game {
	t.Helper()
	text, err := os.ReadFile("../../../modules/minecraft-players.star")
	if err != nil {
		t.Fatal(err)
	}
	header, err := modules.ParseHeader(string(text))
	if err != nil || !header.Background || len(header.Hosts) != 0 {
		t.Fatalf("header %+v: %v", header, err)
	}
	recipe, known, err := recipes.Find(files.Files, header.Recipes[0])
	if err != nil || !known {
		t.Fatal(known, err)
	}
	s := &server{t: t, runner: web(t, http.NotFound), script: string(text), recipe: recipe}
	s.req = modules.Request{Protocol: modules.Version, Script: s.script, Background: true, Context: modules.Context{
		Language: "en", Recipe: recipe.ID, Running: true, Fields: map[string]string{"type": kind, "version": "1.21.4", "whitelist": "", "ops": ""},
	}}
	check := s.req
	check.Call = modules.CallCheck
	if a := s.runner.Run(t.Context(), &check); a.Failure != nil {
		t.Fatal(a.Failure)
	}
	return &game{server: s, says: map[string]string{
		"list uuids":      "There are 0 of a max of 20 players online: ",
		"whitelist list":  "There are no whitelisted players",
		"banlist players": "There are no bans",
	}}
}

func (g *game) online(names ...string) {
	for i, name := range names {
		names[i] = name + " (069a79f4-44e9-4726-a5be-fca90e38aaf5)"
	}
	g.says["list uuids"] = fmt.Sprintf("There are %d of a max of 20 players online: %s", len(names), strings.Join(names, ", "))
}

// run answers questions for the console like the panel, with the recipe's patterns.
func (g *game) run(req modules.Request) modules.Answer {
	g.t.Helper()
	for range 3 {
		if err := req.Check(); err != nil {
			g.t.Fatal(err)
		}
		a := g.runner.Run(g.t.Context(), &req)
		if a.Ask == nil {
			return a
		}
		if err := g.recipe.CheckCommands(recipes.ConsoleRead, a.Ask.Commands); err != nil {
			g.t.Fatal(err)
		}
		for _, c := range a.Ask.Commands {
			says, known := g.says[strings.TrimPrefix(c, "minecraft:")]
			req.Context.Console = append(req.Context.Console, modules.Console{Command: c, Lines: []string{"> " + says, "> "}, OK: known})
		}
		if a.Ask.Action != "" {
			req.Call, req.Action, req.Args = modules.CallAction, a.Ask.Action, a.Ask.Args
		}
	}
	g.t.Fatal("asks without end")
	return modules.Answer{}
}

func (g *game) ask(action string, args ...string) modules.Answer {
	g.t.Helper()
	req := g.req
	req.Call = modules.CallPage
	if action != "" {
		req.Call, req.Action, req.Args = modules.CallAction, action, map[string]string{}
	}
	for i := 0; i < len(args); i += 2 {
		req.Args[args[i]] = args[i+1]
	}
	return g.run(req)
}

// do expects a change that the recipe allows, and applies it.
func (g *game) do(action string, args ...string) modules.Change {
	g.t.Helper()
	a := g.ask(action, args...)
	if a.Change == nil {
		g.t.Fatalf("%s %v: %+v", action, args, a.Failure)
	}
	c := *a.Change
	if err := g.recipe.CheckChange(c.Fields, c.Env); err != nil {
		g.t.Error(action, err)
	}
	if err := g.recipe.CheckCommands(recipes.ConsoleChange, c.Commands); err != nil {
		g.t.Error(action, err)
	}
	maps.Copy(g.req.Context.Fields, c.Fields)
	g.env, g.req.Context.Notes = c.Env, c.Notes
	if c.Background != nil {
		g.req.Context.Background = *c.Background
		if !*c.Background {
			g.req.Context.Memo = ""
		}
	}
	return c
}

// tick returns the commands. It keeps the memo like the panel.
func (g *game) tick(day string, at int64) []string {
	g.t.Helper()
	req := g.req
	req.Call = modules.CallTick
	req.Context.Clock = &modules.Clock{Now: at, Today: day, Zone: "Europe/Berlin"}
	a := g.run(req)
	if a.Keep == nil {
		g.t.Fatalf("tick: %+v", a)
	}
	if err := g.recipe.CheckCommands(recipes.ConsoleBackground, a.Keep.Commands); err != nil {
		g.t.Error(err)
	}
	if a.Keep.Memo != nil {
		g.req.Context.Memo = *a.Keep.Memo
	}
	return a.Keep.Commands
}

func (g *game) sends(c modules.Change, restarts bool, want ...string) {
	g.t.Helper()
	if !slices.Equal(c.Commands, want) || c.Sets() != restarts {
		g.t.Errorf("%s: sends %q, restarts %v", c.Title, c.Commands, c.Sets())
	}
}

func TestPlayersPage(t *testing.T) {
	g := newGame(t, "PAPER")
	g.req.Context.Fields["ops"], g.req.Context.Fields["whitelist"] = "Alex_1", "Notch"
	g.online("Steve", "Alex_1")
	g.says["whitelist list"] = "There are 2 whitelisted player(s): jeb_, Notch"
	g.says["banlist players"] = "There are 3 ban(s):Grief3r was banned by Rcon: cheating.Steve was banned by Rcon: Hier gilt: neinHerobrine was banned by Rcon: Banned by an operator."
	page := g.ask("").Blocks
	contains(t, "page", page, "Playing now: 2", `"text":"Alex_1","note":"Operator"`, "Whitelist: on", "jeb_", `"note":"Also in the form of the app"`,
		`"action":"unban","args":{"player":"Grief3r"}`, `"action":"unban","args":{"player":"Steve"}`, "this name may be wrong")
	raw, _ := json.Marshal(page)
	if strings.Contains(string(raw), `"action":"unban","args":{"player":"neinHerobrine"}`) {
		t.Error("offers to unban a name that is only a guess")
	}

	g.says = map[string]string{"list uuids": "x"}
	contains(t, "no answer", g.ask("").Blocks, "doesn't answer yet")
	g.req.Context.Running = false
	contains(t, "stopped", g.ask("").Blocks, "isn't running")
	if a := g.ask("kick", "player", "Steve", "reason", ""); a.Failure != nil || len(a.Change.Commands) != 1 { // the panel refuses it and offers to start
		t.Errorf("stopped: %+v", a)
	}
	g.req.Context.Language = "de"
	contains(t, "German", g.ask("times").Blocks, "Spielzeit", "Grenzen")
}

// What players write reaches the script as text of the console.
func TestPlayersHostileConsole(t *testing.T) {
	g := newGame(t, "VANILLA")
	g.says["list uuids"] = "There are 3 of a max of 20 players online: @a (x), Steve\nop Evil (y), <b>x</b> (z), Alex (u)"
	g.says["banlist players"] = "There are 1 ban(s):Evil was banned by x: a was banned by b: c. was banned by"
	raw, _ := json.Marshal(g.ask("").Blocks)
	for _, bad := range []string{`"player":"@a"`, `op Evil`, `"player":"\u003cb`} {
		if strings.Contains(string(raw), bad) {
			t.Errorf("%s in a button", bad)
		}
	}
	for _, name := range []string{"@a", "", "a b", "Steve\nstop", "Ünal", strings.Repeat("a", 17), "/op", "x;y"} {
		for _, action := range []string{"kick", "ban", "unban", "op_add", "op_remove", "whitelist_add", "whitelist_remove"} {
			if a := g.ask(action, "player", name, "reason", "x"); a.Failure == nil || a.Failure.Code != "refused" {
				t.Errorf("%s %q: %+v", action, name, a.Change)
			}
		}
	}
	for _, reason := range []string{"@a", "a\u202eb", "§cred", "/stop", `"x"`, "[x]", "-x", strings.Repeat("x", 91)} {
		if a := g.ask("kick", "player", "Steve", "reason", reason); a.Failure == nil {
			t.Errorf("reason %q: %q", reason, a.Change.Commands)
		}
	}
}

func TestPlayersCommands(t *testing.T) {
	g := newGame(t, "PAPER")
	contains(t, "reason first", g.ask("kick", "player", "Steve").Blocks, `"reason"`, `"args":{"player":"Steve"}`)
	g.sends(g.do("kick", "player", "Steve", "reason", " Bis  später, Jörg "), false, "minecraft:kick Steve Bis später, Jörg.")
	g.sends(g.do("ban", "player", "Steve", "reason", ""), false, "minecraft:ban Steve")
	g.sends(g.do("ban", "player", "Steve", "reason", "No!"), false, "minecraft:ban Steve No!")
	g.sends(g.do("unban", "player", "Steve"), false, "minecraft:pardon Steve")
	c := g.do("whitelist_add", "player", "jeb_")
	g.sends(c, false, "minecraft:whitelist add jeb_")
	contains(t, "whitelist is off", c.Warnings, "everybody can join")
	g.sends(g.do("whitelist_switch", "on", "yes"), false, "minecraft:whitelist on")
	g.sends(g.do("whitelist_remove", "player", "jeb_"), false, "minecraft:whitelist remove jeb_")
	g.sends(g.do("op_add", "player", "Alex"), false, "minecraft:op Alex")
	contains(t, "operators", g.ask("").Blocks, `"action":"op_remove","args":{"player":"Alex"}`, "Whitelist: on")
	g.sends(g.do("op_remove", "player", "alex"), false, "minecraft:deop alex")
	if strings.Contains(g.req.Context.Notes, "Alex") {
		t.Errorf("still in the notes: %s", g.req.Context.Notes)
	}
	g = newGame(t, "FABRIC")
	g.sends(g.do("op_add", "player", "Alex"), false, "op Alex")
}

// Names in the form come back with each start of the image, so they have to leave the form as well.
func TestPlayersInTheForm(t *testing.T) {
	g := newGame(t, "PAPER")
	g.req.Context.Fields["whitelist"], g.req.Context.Fields["ops"] = "Notch,jeb_", "Notch"
	c := g.do("whitelist_remove", "player", "notch")
	g.sends(c, true, "minecraft:whitelist remove notch")
	if c.Fields["whitelist"] != "jeb_" || len(c.Fields) != 1 {
		t.Errorf("fields %v", c.Fields)
	}
	if c = g.do("whitelist_remove", "player", "jeb_"); c.Fields["whitelist"] != "" {
		t.Errorf("fields %v", c.Fields)
	}
	contains(t, "without a name in the form", g.ask("").Blocks, "Whitelist: on")
	c = g.do("op_remove", "player", "Notch")
	g.sends(c, true, "minecraft:deop Notch")
	if v, set := c.Fields["ops"]; !set || v != "" {
		t.Errorf("fields %v", c.Fields)
	}
	g.req.Context.Fields["whitelist"] = "Notch"
	c = g.do("whitelist_switch", "on", "no")
	g.sends(c, true, "minecraft:whitelist off")
	contains(t, "switch off", c.Fields, `"whitelist":""`)
	contains(t, "off", g.ask("").Blocks, "Whitelist: off")
}

func TestPlayingTime(t *testing.T) {
	const day, next = "2026-12-26", "2026-12-27"
	g := newGame(t, "PAPER")
	g.req.Context.Fields["ops"] = "Boss"
	for _, bad := range []string{"", "0", "1441", "-5", "1e3", "٣"} {
		if a := g.ask("limit", "player", "Steve", "minutes", bad, "ops", "free"); a.Failure == nil {
			t.Errorf("%q minutes: %+v", bad, a.Change)
		}
	}
	g.req.Context.Language = "de"
	c := g.do("limit", "player", "Steve", "minutes", "10", "ops", "free")
	g.sends(c, false)
	if c.Background == nil || !*c.Background {
		t.Fatal("a limit without counting")
	}

	at := int64(1_800_000_000)
	minute := func(day string, want ...string) {
		t.Helper()
		if got := g.tick(day, at); !slices.Equal(got, want) {
			t.Errorf("%s, minute %d: %q", day, (at-1_800_000_000)/60, got)
		}
		at += 60
	}
	minute(day)
	if g.req.Context.Memo != "" {
		t.Errorf("notes something about nobody: %s", g.req.Context.Memo)
	}
	g.online("steve", "Boss", "Alex") // names count without upper and lower case
	for range 5 {
		minute(day) // 0:30 to 4:30
	}
	if memo := g.req.Context.Memo; strings.Contains(memo, "alex") || strings.Contains(memo, "boss") || len(memo) > 120 {
		t.Errorf("more than needed: %s", memo)
	}
	contains(t, "page", g.ask("times").Blocks, "4 von 10 Min.")
	minute(day, "minecraft:tell steve Deine Spielzeit für heute endet in 5 Min.") // 5:30
	for range 4 {
		minute(day)
	}
	over := "minecraft:kick steve Deine Spielzeit für heute ist vorbei. Bis morgen!"
	minute(day, over)
	g.online("Alex")
	minute(day)
	before := g.req.Context.Memo
	minute(day)
	if g.req.Context.Memo != before {
		t.Error("writes although nothing has changed")
	}
	g.online("steve")
	minute(day, over) // back on the same day
	minute(next)      // midnight
	if !strings.Contains(g.req.Context.Memo, `"steve":[30,0]`) {
		t.Errorf("the new day: %s", g.req.Context.Memo)
	}
	at += 3 * 60 * 60 // the panel was off
	minute(next)
	if !strings.Contains(g.req.Context.Memo, `"steve":[210,0]`) {
		t.Errorf("a gap: %s", g.req.Context.Memo)
	}
	at -= 24 * 60 * 60 // the clock was put back
	minute(next)
	if !strings.Contains(g.req.Context.Memo, `"steve":[210,0]`) {
		t.Errorf("time that runs backwards: %s", g.req.Context.Memo)
	}

	// Everybody has a limit, only operators don't, unless they have their own.
	g.do("limit", "player", "", "minutes", "1", "ops", "free")
	g.online("Boss", "Alex")
	minute(next, "minecraft:tell Alex Deine Spielzeit für heute endet in 1 Min.")
	minute(next, "minecraft:kick Alex Deine Spielzeit für heute ist vorbei. Bis morgen!")
	g.do("limit", "player", "", "minutes", "1", "ops", "same")
	minute(next, "minecraft:kick Alex Deine Spielzeit für heute ist vorbei. Bis morgen!", "minecraft:tell Boss Deine Spielzeit für heute endet in 1 Min.")

	c = g.do("unlimit")
	if c.Background == nil || !*c.Background {
		t.Error("Steve still has a limit")
	}
	g.online()
	minute(next)
	if memo := g.req.Context.Memo; strings.Contains(memo, "alex") || strings.Contains(memo, "boss") || !strings.Contains(memo, "steve") {
		t.Errorf("without a limit nothing is kept: %s", memo)
	}
	if c = g.do("unlimit", "player", "steve"); c.Background == nil || *c.Background {
		t.Error("goes on without a limit")
	}
	if strings.Contains(strings.ToLower(g.req.Context.Notes), "steve") {
		t.Errorf("the name stays: %s", g.req.Context.Notes)
	}
}

func TestPlayingTimeOfMany(t *testing.T) {
	g := newGame(t, "PAPER")
	g.do("limit", "player", "", "minutes", "1", "ops", "free")
	names := make([]string, 0, 700)
	for i := range cap(names) {
		names = append(names, fmt.Sprintf("Player_%09d", i))
	}
	g.online(names...)
	if got := g.tick("2026-12-26", 1_800_000_000); len(got) != 20 {
		t.Errorf("%d commands", len(got))
	}
	if got := g.tick("2026-12-26", 1_800_000_060); len(got) != 20 || len(g.req.Context.Memo) > 32<<10 {
		t.Errorf("%d commands, %d bytes", len(got), len(g.req.Context.Memo))
	}
}

func TestWorlds(t *testing.T) {
	g := newGame(t, "PAPER")
	g.req.Context.Running = false // needs no console
	c := g.do("new_world", "name", "Sky Block", "seed", "")
	g.sends(c, true)
	if g.env["LEVEL"] != "world-sky-block" || c.Fields["seed"] != "sky-block" {
		t.Errorf("env %v, fields %v", c.Env, c.Fields)
	}
	contains(t, "page", g.ask("worlds").Blocks, `"action":"world","args":{"world":"world"}`, "world-sky-block")
	contains(t, "twice", g.ask("new_world", "name", "sky-block").Failure, "in the list already")
	for _, bad := range []string{"", "../x", "a/b", "nether.", "a b c d", strings.Repeat("a", 21), "Höhle", "a\nb/"} {
		if a := g.ask("new_world", "name", bad); a.Failure == nil {
			t.Errorf("%q: %+v", bad, a.Change)
		}
	}
	for _, bad := range []string{"logs", "world-other", "world-sky-block"} {
		if a := g.ask("world", "world", bad); a.Failure == nil {
			t.Errorf("switch to %q: %+v", bad, a.Change)
		}
	}
	g.req.Context.Fields["version"] = "1.21.5"
	c = g.do("world", "world", "world")
	contains(t, "older world", c.Warnings, "Minecraft 1.21.4", "1.21.5")
	if g.env["LEVEL"] != "world" || len(c.Fields) != 0 {
		t.Errorf("env %v, fields %v", c.Env, c.Fields)
	}
}

// Both languages say the same.
func TestPlayersTexts(t *testing.T) {
	text, err := os.ReadFile("../../../modules/minecraft-players.star")
	if err != nil {
		t.Fatal(err)
	}
	keys := func(name string) (out []string) {
		_, rest, _ := strings.Cut(string(text), "\n"+name+" = {\n")
		block, _, _ := strings.Cut(rest, "\n}\n")
		for line := range strings.Lines(block) {
			key, value, _ := strings.Cut(line, ": ")
			for _, part := range strings.Split(value, "{")[1:] {
				hole, _, _ := strings.Cut(part, "}")
				key += " " + hole
			}
			out = append(out, strings.TrimSpace(key))
		}
		return out
	}
	en, de := keys("EN"), keys("DE")
	if len(en) < 50 || len(en) != len(de) {
		t.Fatalf("%d and %d texts", len(en), len(de))
	}
	for i := range en {
		if en[i] != de[i] {
			t.Errorf("%s and %s", en[i], de[i])
		}
	}
}
