package recipes

import (
	"strings"
	"testing"
)

func TestConsoleOfMinecraft(t *testing.T) {
	r := recipe(t, "minecraft-java")
	good := map[ConsoleUse][]string{
		ConsoleRead:       {"list", "minecraft:list uuids", "banlist players", "whitelist list"},
		ConsoleChange:     {"kick Steve", "minecraft:kick Alex_1 Die Größe zählt: nicht!", "ban Steve x", "pardon Steve", "op Steve", "minecraft:deop Steve", "whitelist on", "whitelist add Steve"},
		ConsoleBackground: {"tell Steve Noch 5 Minuten.", "minecraft:kick Steve Bis morgen!"},
	}
	for use, list := range good {
		for _, command := range list {
			if err := r.CheckCommands(use, []string{command}); err != nil {
				t.Errorf("%s: %v", use, err)
			}
			if use != ConsoleRead && r.CheckCommands(ConsoleRead, []string{command}) == nil {
				t.Errorf("%q counts as reading", command)
			}
		}
	}
	// What a script, or a player with a clever name, could try.
	for _, bad := range []string{
		"", "stop", "list\nstop", "list\r", "list ", " list", "list  uuids", "/list", "-list", "LIST", "minecraft:minecraft:list", "bukkit:list", "list uuids; stop",
		"kick @a", "kick @a[name=x]", "ban @a x", "op @s", "op *", "op Steve Alex", "op Steve\u2028Alex", "op St\u200beve", "op Стив", "op Steve_with_17_chars",
		"kick Steve /op Alex", "kick Steve @a", "kick Steve \"x\"", "kick Steve {\"text\":\"x\"}", "kick Steve §c", "kick Steve a\\nb", "kick Steve a\nop Alex", "kick Steve a\u0000",
		"kick Steve \u202eabc", "kick Steve \u3164", "kick Steve a\u115f", "kick Steve  two", "kick Steve x ", "kick Steve " + strings.Repeat("x", 101), "kick Steve " + strings.Repeat("語", 100) + strings.Repeat("語", 60),
		"ban-ip 1.2.3.4", "whitelist reload", "whitelist add @a", "whitelist add", "whitelist", "banlist ips", "execute as @a run op Steve", "give Steve diamond", "gamerule x true",
		"tell @a hi", "msg Steve hi", "tellraw Steve []", "say hi",
	} {
		for use := range good {
			if r.CheckCommands(use, []string{"list", bad}) == nil || r.CheckCommands(use, []string{bad}) == nil {
				t.Errorf("%s: %q is allowed", use, bad)
			}
		}
	}
	for _, name := range []string{"op Steve", "ban Steve x", "whitelist off", "pardon Steve", "kick Steve"} {
		if r.CheckCommands(ConsoleBackground, []string{name}) == nil {
			t.Errorf("%q without a person", name)
		}
	}
	other := recipe(t, "valheim")
	if other.CheckCommands(ConsoleRead, []string{"list"}) == nil || other.CheckCommands(ConsoleRead, nil) != nil {
		t.Error("an app without the section")
	}
}

func TestWorldsAreFoldersOfTheirOwn(t *testing.T) {
	r := recipe(t, "minecraft-java")
	for _, good := range []string{"world", "world-skyblock", "world-old-2"} {
		if err := r.CheckChange(nil, map[string]string{"LEVEL": good}); err != nil {
			t.Error(err)
		}
	}
	for _, bad := range []string{"plugins", "world_nether", "world/../plugins", "../world", "/data/world", ".", "world-", "world-%date%", "world-A", "world-a b", "world-a\n"} {
		if r.CheckChange(nil, map[string]string{"LEVEL": bad}) == nil {
			t.Errorf("%q: accepted", bad)
		}
	}
}

func TestCommandPatterns(t *testing.T) {
	for _, good := range []string{"list", "(a:)?list( x)?", "(on|off) x", "kick [a-z]{1,16}", `say [\p{L}\p{Nd} .!?]{1,9}`, "(kick|ban) [a-z]{1,3}( [a-z]{1,3})?"} {
		if err := checkCommandPattern(good); err != nil {
			t.Errorf("%s: %v", good, err)
		}
	}
	for _, bad := range []string{
		"", "(list)?", "[a-z]{1,9}", "say .", "say .{1,9}", "say [a-z]+", "say [a-z]*", "say [a-z]{1,}", `say \S{1,9}`, "say [^ ]{1,9}", `say [ -~]{1,9}`, "say @a", "/list",
		`say [a-z\n]{1,3}`, `say [\s]{1,3}`, "say\tx", "say \u00a0x", "li[s-t] x", "say [a-z", "say ^x", "say x$", `say \b`, `say [\p{Cf}]`, `say "x"`, "(list|[a-z]{1,2}) x", "(a )?[b-c] x", "say [а-я|]{1,2}", "say [[-_]",
	} {
		if checkCommandPattern(bad) == nil {
			t.Errorf("%q: accepted", bad)
		}
	}
}
