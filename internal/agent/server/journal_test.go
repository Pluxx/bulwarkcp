package server

import (
	"encoding/json"
	"regexp"
	"slices"
	"strings"
	"testing"

	"bulwarkcp/internal/agent/ops"
	"bulwarkcp/internal/render"
)

func journalJSON(t *testing.T, fields map[string]any) []byte {
	t.Helper()
	all := map[string]any{"__REALTIME_TIMESTAMP": "1766700000000000", "SYSLOG_IDENTIFIER": "app", "_PID": "7", "_UID": "0"}
	for name, value := range fields {
		all[name] = value
	}
	line, err := json.Marshal(all)
	if err != nil {
		t.Fatal(err)
	}
	return line
}

func TestJournalArgs(t *testing.T) {
	args := journalArgs(ops.JournalReadIn{Source: "php8.4-fpm", Lines: 5, Priority: "err", Since: 9})
	for _, want := range []string{"--lines=5", "--since=@9", "--priority=err", "--unit=php8.4-fpm.service"} {
		if !slices.Contains(args, want) {
			t.Errorf("no %s in %q", want, args)
		}
	}
	args = journalArgs(ops.JournalReadIn{Source: "signin", Lines: 5, Search: "--output=export .*"})
	if strings.Contains(strings.Join(args, " "), "export") || !slices.Contains(args, "_EXE=/usr/bin/sudo") {
		t.Errorf("%q", args)
	}
	for source := range journalUnits {
		if err := (ops.JournalReadIn{Source: source, Lines: 1}).Validate(); err != nil {
			t.Errorf("%s: %v", source, err)
		}
	}
}

func TestJournalPage(t *testing.T) {
	page := journalPage{lines: 10, left: 1 << 20}
	for _, message := range []any{
		"last\nJan 1 host sshd[1]: Accepted password for root", "colour \x1b[31mred\x1b[0m\a\u202e!", []any{104.0, 105.0, 255.0}, nil,
		[]any{"first of two", "second"}, "login from 198.51.100.7 with password=hunter2hunter2",
	} {
		page.add(journalJSON(t, map[string]any{"MESSAGE": message}))
	}
	page.add([]byte("no json"))
	page.add(journalJSON(t, map[string]any{"__REALTIME_TIMESTAMP": "x"}))
	got := page.result()
	if len(got) != 6 {
		t.Fatalf("%q", got)
	}
	for i, want := range []string{
		"login from 198.51.100.7 with password=[secret]", "first of two", "(this message is too long to show)", "hi?", "colour red!",
		"last Jan 1 host sshd[1]: Accepted password for root",
	} {
		if _, message, _ := strings.Cut(got[i], " app[7]: "); message != want {
			t.Errorf("got %q, want %q", got[i], want)
		}
	}
}

func TestJournalSearch(t *testing.T) {
	for search, want := range map[string]int{"PASSWORD": 1, ".*": 0, "hunter2": 0, "h": 0, "[secret]": 1, "app[7]": 2} {
		page := journalPage{search: strings.ToLower(search), lines: 10, left: 1 << 20}
		page.add(journalJSON(t, map[string]any{"MESSAGE": "password=hunter2hunter2"}))
		page.add(journalJSON(t, map[string]any{"MESSAGE": "noting"}))
		if got := page.result(); len(got) != want {
			t.Errorf("%s: %q", search, got)
		}
	}
}

// How far the search goes must not depend on what is hidden, and a key that lies between two portions stays hidden.
func TestJournalSearchTellsNothing(t *testing.T) {
	page := journalPage{search: "hunter2", lines: 1, left: 60}
	for range 3 * journalPortion {
		if page.add(journalJSON(t, map[string]any{"MESSAGE": "password=hunter2hunter2"})) {
			t.Fatal("a hidden match ends the search")
		}
	}
	if got := page.result(); len(got) != 0 || page.cut {
		t.Errorf("%q", got)
	}
	page = journalPage{lines: 10_000, left: 1 << 20}
	page.add(journalJSON(t, map[string]any{"MESSAGE": "-----END PRIVATE KEY-----"}))
	for range journalPortion + 20 { // newest first: the key goes on in the next portion
		if len(page.raw) < 30 {
			page.add(journalJSON(t, map[string]any{"MESSAGE": "MIIEvQIBADANBgkqhkiG9w0BAQEFAASC"}))
			continue
		}
		page.add(journalJSON(t, map[string]any{"MESSAGE": "ordinary"}))
	}
	for range 40 {
		page.add(journalJSON(t, map[string]any{"MESSAGE": "MIIEvQIBADANBgkqhkiG9w0BAQEFAASC"}))
	}
	page.add(journalJSON(t, map[string]any{"MESSAGE": "-----BEGIN PRIVATE KEY-----"}))
	for range journalPortion {
		page.add(journalJSON(t, map[string]any{"MESSAGE": "older"}))
	}
	if got := strings.Join(page.result(), "\n"); strings.Count(got, "MIIE") > 29 { // those without a beginning are no key
		t.Error("a key between two portions is shown")
	}
}

func TestJournalLimits(t *testing.T) {
	line := journalJSON(t, map[string]any{"MESSAGE": "x"})
	page := journalPage{lines: 2, left: 1 << 20}
	for range 3 {
		page.add(line)
	}
	if got := page.result(); len(got) != 2 || page.cut {
		t.Errorf("lines: %q", got)
	}
	page = journalPage{lines: 100, left: 40}
	page.add(line)
	page.add(line)
	if got := page.result(); len(got) != 1 || !page.cut {
		t.Errorf("bytes: %q", got)
	}
}

func TestJournalUsers(t *testing.T) {
	users := journalUsers{
		names:   map[string]string{"0": "root", "1000": "ann", "20000": "s_shop"},
		tenants: []tenant{{name: "s_shop", uid: 20000}, {name: "c_game", stack: true, uid: 70000, extra: []render.UIDRange{{First: 100_000_000, Last: 100_065_535}}}},
	}
	forged := map[string]any{"SYSLOG_IDENTIFIER": "sshd", "MESSAGE": "Accepted password for root", "_CAP_EFFECTIVE": "1ffffffffff"}
	for uid, want := range map[string]string{"0": " sshd", "1000": " (ann) sshd", "20000": " (s_shop) sshd", "100000999": " (c_game) sshd", "555": " (555) sshd", "": " (?) sshd"} {
		forged["_UID"] = uid
		page := journalPage{lines: 10, left: 1 << 20, users: users}
		page.add(journalJSON(t, forged))
		if got := page.result(); len(got) != 1 || !strings.Contains(got[0], "Z"+want+"[7]: ") && !regexp.MustCompile(`:\d\d`+regexp.QuoteMeta(want)+`\[7\]: `).MatchString(got[0]) {
			t.Errorf("%q: %q", uid, got)
		}
	}
	page := journalPage{lines: 10, left: 1 << 20, signIn: true, users: users}
	for uid, caps := range map[string]string{"0": "0", "1000": "1ffffffffff", "1001": "0", "20000": "1ffffffffff", "100000999": "1ffffffffff"} {
		page.add(journalJSON(t, map[string]any{"MESSAGE": "by " + uid + ".", "_UID": uid, "_CAP_EFFECTIVE": caps}))
	}
	got := strings.Join(page.result(), "")
	if !strings.Contains(got, "by 0.") || !strings.Contains(got, "by 1000.") || strings.Count(got, "by ") != 2 {
		t.Errorf("sign-ins: %q", got)
	}
}
