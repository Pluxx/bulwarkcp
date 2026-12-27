package jobs

import (
	"encoding/base64"
	"net/url"
	"strings"
	"testing"

	"bulwarkcp/internal/agent/ops"
	"bulwarkcp/internal/store/db"
)

func TestMaskValues(t *testing.T) {
	const secret = `p&ss "w/rd"+<é>`
	mask := maskValues([]string{secret, "hunter2", "abc1", "abc", "true", "8080", "20001", "longer-secret", "longer-secret-2"}, shortestMask)
	for text, want := range map[string]string{
		secret:                        "***",
		`{"key":"p&ss \"w/rd\"+<é>"}`: `{"key":"***"}`,
		`{"key":"p\u0026ss \"w/rd\"+\u003cé\u003e"}`:                     `{"key":"***"}`,
		"/?key=" + url.QueryEscape(secret):                               "/?key=***",
		"/" + url.PathEscape(secret) + "/":                               "/***/",
		"/" + strings.ReplaceAll(url.QueryEscape(secret), "+", "%20"):    "/***",
		"Basic " + base64.StdEncoding.EncodeToString([]byte(secret)):     "Basic ***",
		"jwt." + base64.RawURLEncoding.EncodeToString([]byte(secret)):    "jwt.***",
		"key=hunter2, hunter2":                                           "key=***, ***",
		"hunter22 xhunter2 éhunter2 hunter2":                             "hunter22 xhunter2 éhunter2 ***",
		"abc1abc1 abc1":                                                  "abc1abc1 ***",
		"base64 " + base64.StdEncoding.EncodeToString([]byte("hunter2")): "base64 ***",
		"true abc 8080 of 20001":                                         "true abc 8080 of ***",
		"longer-secret-2 longer-secret":                                  "*** ***",
		"":                                                               "",
	} {
		if got := mask(text); got != want {
			t.Errorf("%q: %q, want %q", text, got, want)
		}
	}
}

func TestStackScrubberKeepsShortWords(t *testing.T) {
	r, _ := newRun(t)
	sealed, err := r.Box.SealJSON(StackEnvLabel("mc"), []ops.Env{{Name: "TYPE", Value: "PAPER"}, {Name: "RCON", Value: "rcon/password"}})
	if err != nil {
		t.Fatal(err)
	}
	scrub, err := StackScrubber(r.Box, db.Stack{Name: "mc", EnvEnc: sealed})
	if err != nil {
		t.Fatal(err)
	}
	if got := scrub("PAPER rcon/password rcon%2Fpassword"); got != "PAPER *** ***" {
		t.Error(got)
	}
}
