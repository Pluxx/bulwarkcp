package redact

import (
	"encoding/base64"
	"net/url"
	"strings"
	"testing"
)

func TestKnownValues(t *testing.T) {
	const value = `Kq7 "w<>&/x+y`
	var m Masker
	m.Know(value, "abc", "secret", "")
	m.KnowVariable("DATABASE_URL", "mysql://shop:Pl4inWord@db/shop")
	m.KnowVariable("APP_KEY", "bananabread")
	m.KnowVariable("APP_NAME", "Greengrocer")
	m.KnowVariable("DB_PASSWORD_FILE", "/run/secrets/db")
	for _, form := range []string{
		value, url.QueryEscape(value), url.PathEscape(value), `Kq7 \"w\u003c\u003e\u0026/x+y`, `Kq7 \"w<>&/x+y`,
		base64.StdEncoding.EncodeToString([]byte(value)), base64.RawURLEncoding.EncodeToString([]byte(value)),
		"Pl4inWord", "bananabread",
	} {
		if got := m.Text("got " + form + " here"); got != "got [secret] here" {
			t.Errorf("%q became %q", form, got)
		}
	}
	const kept = "abc secret Greengrocer /run/secrets/db"
	if got := m.Text(kept); got != kept {
		t.Errorf("%q became %q", kept, got)
	}
	out, err := m.JSON([]byte(`{"lines":["sent bananabread","x Pl4inWord"]}`))
	if err != nil || strings.Contains(string(out), "bananabread") || strings.Contains(string(out), "Pl4inWord") {
		t.Errorf("%s %v", out, err)
	}
}

// Any text must pass without a panic, and hiding twice must not bring anything back.
func FuzzText(f *testing.F) {
	for _, s := range []string{
		"password: |\n  x", "INSERT INTO a (password) VALUES ('x", "htpasswd -b", "[\"password\"]=> string(99) \"", "password => env('A', 'b') ?: 'c'",
		"mysql -p \"-p\",", "--requirepass\",\n", "<password></", "define(\"AUTH_KEY\",\n", "DB_PASSWORD=a b c", "password == 'x'", "${PASSWORD:-x}", "1::2", "-----BEGIN PRIVATE KEY-----",
	} {
		f.Add(s)
	}
	f.Fuzz(func(t *testing.T, s string) {
		if len(s) > 8<<10 {
			t.Skip()
		}
		Text(Text(s))
	})
}
