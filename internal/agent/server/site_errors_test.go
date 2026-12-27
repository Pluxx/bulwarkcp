package server

import (
	"encoding/json"
	"fmt"
	"strings"
	"testing"
	"time"

	"bulwarkcp/internal/agent/ops"
)

func loggedErrors(t *testing.T, lines ...string) []ops.SiteError {
	t.Helper()
	table := newErrorTable("shop")
	table.since, table.until = 100, 200
	for _, line := range lines {
		raw, err := json.Marshal(map[string]string{"__REALTIME_TIMESTAMP": "150000000", "_PID": "7", "MESSAGE": line})
		if err != nil {
			t.Fatal(err)
		}
		table.journalLine(raw)
	}
	table.closeAll()
	out, _ := table.result()
	return out
}

func TestErrorsAreRecognized(t *testing.T) {
	for name, test := range map[string]struct {
		log                         string
		kind, level, message, place string
	}{
		"fatal": {"PHP Fatal error:  Uncaught RuntimeException: no stock for bob@example.com in /srv/sites/shop/app/releases/20261225120000/src/Cart.php:12\nStack trace:\n#0 /srv/sites/shop/app/x.php(3): run()\n#1 {main}\n  thrown in /srv/sites/shop/app/releases/20261225120000/src/Cart.php on line 12",
			"php", "fatal", "Uncaught RuntimeException: no stock for [email]", "app/src/Cart.php:12"},
		"warning":     {`PHP Warning:  Undefined array key "bob" in /srv/sites/shop/app/current/index.php on line 4`, "php", "warning", `Undefined array key "…"`, "app/index.php:4"},
		"class":       {`PHP Fatal error:  Uncaught Error: Class "App\Cart" not found in /srv/sites/shop/app/a.php:4`, "php", "fatal", `Uncaught Error: Class "App\Cart" not found`, "app/a.php:4"},
		"temp":        {"PHP Warning:  x in /srv/sites/shop/tmp/phpAbCdEf on line 4", "php", "warning", "x", "tmp/…:4"},
		"symfony":     {`[2026-12-25T14:00:00.123456+01:00] request.CRITICAL: Uncaught PHP Exception App\Bad: "Order 4711 is gone" at Cart.php line 12 {"exception":"[object] (App\\Bad(code: 0): Order 4711 is gone at /srv/sites/shop/app/src/Cart.php:12)"} []`, "php", "fatal", `Uncaught App\Bad: Order N is gone`, "app/src/Cart.php:12"},
		"json":        {`{"message":"It broke for 12 people","context":{},"level":400,"level_name":"ERROR","channel":"app"}`, "php", "error", "It broke for N people", ""},
		"typo3":       {`Fri, 25 Dec 2026 14:00:00 +0100 [CRITICAL] request="0123456789abc" component="TYPO3.CMS.Core.Error.ProductionExceptionHandler": Core: Exception handler (WEB): Uncaught TYPO3 Exception: #1166068590: gone | RuntimeException thrown in file /srv/sites/shop/app/vendor/a.php in line 12. Requested URL: https://shop.test/?id=1&token=abc - {"a":1}`, "php", "fatal", "Core: Exception handler (WEB): Uncaught TYPO3 Exception: #N: gone | RuntimeException", "app/vendor/a.php:12"},
		"node":        {"/srv/sites/shop/app/index.js:12\n    throw new TypeError('x')\n    ^\n\nTypeError: x is not a function\n    at Object.<anonymous> (/srv/sites/shop/app/index.js:12:9)\n    at Module._compile (node:internal/modules/cjs/loader:1:1)", "app", "error", "TypeError: x is not a function", "app/index.js:12"},
		"python":      {"2026-12-25 14:00:00,123 ERROR in app: Exception on /pay [GET]\nTraceback (most recent call last):\n  File \"/srv/sites/shop/app/a.py\", line 3, in <module>\n    b()\n  File \"/srv/sites/shop/app/b.py\", line 9, in b\nValueError: 'secret' is bad", "app", "error", "in app: Exception on /pay [GET]: ValueError: '…' is bad", "app/b.py:9"},
		"traceback":   {"Traceback (most recent call last):\n  File \"/srv/sites/shop/app/a.py\", line 3, in <module>\nKeyboardInterrupt", "app", "error", "KeyboardInterrupt", "app/a.py:3"},
		"go":          {"panic: index out of range [5]\n\ngoroutine 1 [running]:\nmain.main()\n\t/srv/sites/shop/app/main.go:8 +0x1d", "app", "fatal", "panic: index out of range [N]", "app/main.go:8"},
		"logback":     {"14:00:00.123 [main] ERROR c.shop.Cart - it broke", "app", "error", "c.shop.Cart - it broke", ""},
		"pino":        {`{"level":50,"time":1,"msg":"it broke"}`, "app", "error", "it broke", ""},
		"sql":         {`PHP Fatal error:  Uncaught PDOException: SQLSTATE[23000]: Integrity constraint violation: 1062 Duplicate entry 'o'b 'x' for key 'users.email' in /srv/sites/shop/app/a.php:4`, "php", "fatal", "Uncaught PDOException: SQLSTATE[23000]: Integrity constraint violation: N Duplicate entry '…' for key '…'", "app/a.php:4"},
		"laravel":     {`[2026-12-25 14:00:00] production.ERROR: broken (Connection: mysql, SQL: insert into users values (Bob, secret))`, "php", "error", "broken (SQL)", ""},
		"whole trace": {"ERROR: a\n    at b (/srv/sites/shop/app/releases/20261225120000/c.js:1:2)", "app", "error", "a", "app/c.js:1"},
	} {
		got := loggedErrors(t, strings.Split(test.log, "\n")...)
		want := ops.SiteError{Kind: test.kind, Level: test.level, Message: test.message, Place: test.place, Count: 1, First: 150, Last: 150}
		if len(got) != 1 || got[0] != want {
			t.Errorf("%s:\n got %+v\nwant %+v", name, got, want)
		}
		if whole := loggedErrors(t, test.log); len(whole) != 1 || whole[0] != want { // in one entry of the journal
			t.Errorf("%s in one entry: %+v", name, whole)
		}
	}
}

func TestLinesThatAreNoErrors(t *testing.T) {
	for _, line := range []string{
		"PHP Notice:  x in /a.php on line 1", "PHP Deprecated:  x in /a.php on line 1", "[2026-12-25T14:00:00+01:00] php.INFO: Deprecated: x {} []",
		`[2026-12-25T14:00:00+01:00] request.ERROR: Uncaught PHP Exception Symfony\Component\HttpKernel\Exception\NotFoundHttpException: "No route found" at Router.php line 4 {} []`,
		`INFO:     203.0.113.7:1 - "GET /?x= ERROR HTTP/1.1" 404`, "203.0.113.7 GET /1 ERROR", "An ERROR is nothing", "Error pages: 4", "2026-12-25 14:00:00 WARN x", `{"level":30,"msg":"ERROR"}`,
		"    at x (/a.js:1:2)", "#0 /a.php(3): x()", "", "listening on 3000", "{\"level\":", strings.Repeat("(", 100000),
	} {
		if got := loggedErrors(t, line); len(got) != 0 {
			t.Errorf("%.80q: %+v", line, got)
		}
	}
	table := newErrorTable("shop")
	table.since, table.until = 100, 200
	for _, raw := range []string{
		`{"__REALTIME_TIMESTAMP":"150000000","_PID":"1","MESSAGE":"ERROR: x"}`, `{"__REALTIME_TIMESTAMP":"99999999","_PID":"2","MESSAGE":"ERROR: x"}`,
		`{"__REALTIME_TIMESTAMP":"200000000","_PID":"2","MESSAGE":"ERROR: x"}`, `{"_PID":"2","MESSAGE":"ERROR: x"}`, `{`, `{"__REALTIME_TIMESTAMP":"150000000","MESSAGE":null}`,
	} {
		table.journalLine([]byte(raw))
	}
	if len(table.open) != 0 {
		t.Errorf("%+v", table.open)
	}
}

func TestNginxErrors(t *testing.T) {
	table := newErrorTable("shop")
	at := time.Date(2026, 12, 25, 14, 0, 0, 0, time.UTC)
	table.since, table.until = at.Unix(), at.Unix()+10
	when := errorLogTime(time.UTC)
	for _, line := range []string{
		`[error] 1#1: *5 open() "/srv/sites/shop/app/favicon.ico" failed (2: No such file or directory), client: 203.0.113.7, server: x`,
		`[error] 1#1: *5 access forbidden by rule, client: 203.0.113.7, server: x, request: "GET /upstream timed out"`,
		`[warn] 1#1: *5 a client request body is buffered to a temporary file /x, client: 203.0.113.7`,
		`[crit] 1#1: *5 SSL_do_handshake() failed (SSL: error:0A00006C) while SSL handshaking, client: 203.0.113.7`,
		`[error] 1#1: *5 FastCGI sent in stderr: "Primary script unknown" while reading response header from upstream, client: 203.0.113.7`,
		`[error] 1#1: *5 connect() failed (111: Connection refused) while connecting to upstream, client: 203.0.113.7, request: "GET /bob"`,
		`[error] 1#1: *6 connect() failed (111: Connection refused) while connecting to upstream, client: 203.0.113.8, request: "GET /eve"`,
		`[crit] 1#1: *5 open() "/srv/sites/shop/app/bob" failed (13: Permission denied), client: 203.0.113.7`,
		`[error] 1#1: *5 FastCGI sent in stderr: "PHP message: PHP Warning:  x in /srv/sites/shop/app/a.php on line 3" while reading response header from upstream, client: 203.0.113.7`,
	} {
		table.nginxLine([]byte("2026/12/25 14:00:01 "+line), when)
	}
	table.nginxLine([]byte("2026/12/25 13:59:59 [error] 1#1: *5 old, client: x"), when)
	table.nginxLine([]byte("2026/12/25 14:00:10 [error] 1#1: *5 later, client: x"), when)
	got, _ := table.result()
	if len(got) != 3 || got[1].Message != "connect() failed (N: Connection refused) while connecting to upstream" || got[1].Count != 2 || got[1].Kind != "web" ||
		got[2].Message != `open() "…" failed (N: Permission denied)` || got[0].Kind != "php" || got[0].Place != "app/a.php:3" {
		t.Errorf("%+v", got)
	}
}

func TestMessagesAreMasked(t *testing.T) {
	const secret = "s3cr3tTok3nOfBob99"
	for _, text := range []string{
		"password=" + secret, "Bearer " + secret + secret, "GET https://a.test/pay?token=" + secret, "open /pay?x=" + secret, "https://a.test/#" + secret,
		"user '" + secret + "'", "user \"" + secret + "\\\" x", "`" + secret, "id " + secret, "mysql://root:" + secret + "@db/x", "Key (email)=(" + secret + ") already exists",
		"near '" + secret + "' or 'x' at line 1", "query with params [\"a\", \"" + secret + "\"]: x",
	} {
		if got := maskMessage(text, "shop"); strings.Contains(got, secret) || got == "" {
			t.Errorf("%s: %s", text, got)
		}
	}
	for text, want := range map[string]string{
		"from 203.0.113.7 and 2001:db8::1 by a@b.test":                   "from [ip] and [ip] by [email]",
		"order12345 of 3f2504e0-4f89-11d3-9a0c-0305e82c3301 in sha256":   "orderN of [id] in sha256",
		"Table 'shop.users' doesn't exist, isn't it":                     "Table 'shop.users' doesn't exist, isn't it",
		"SQLSTATE[HY000] [2002] Connection refused":                      "SQLSTATE[HY000] [N] Connection refused",
		"require(/srv/sites/shop/app/a.php): Failed":                     "require(app/a.php): Failed",
		`The service "App\A" needs the service "mailer"`:                 `The service "App\A" needs the service "mailer"`,
		"Allowed memory size of 134217728 bytes exhausted\u202e\x1b[31m": "Allowed memory size of N bytes exhausted[31m",
	} {
		if got := maskMessage(text, "shop"); got != want {
			t.Errorf("%s:\n got %s\nwant %s", text, got, want)
		}
	}
	if got := maskMessage(strings.Repeat("ü ", 9000), "shop"); len(got) > errorMessage+len("…") {
		t.Errorf("%d bytes", len(got))
	}
}

func word(i int) string {
	return strings.Map(func(r rune) rune { return r - '0' + 'a' }, fmt.Sprint(i))
}

func TestErrorsOfAnAttackerHaveLimits(t *testing.T) {
	var lines []string
	for i := range 20000 {
		lines = append(lines, "PHP Warning:  no "+word(i)+" in /srv/sites/shop/app/a.php on line 3", "ERROR: "+word(i))
	}
	lines = append(lines, "PHP Fatal error:  real in /srv/sites/shop/app/b.php on line 9")
	got := loggedErrors(t, lines...)
	if len(got) != 1+messagesPerPlace+1+messagesNowhere+1 || got[0].Place != "app/b.php:9" {
		t.Fatalf("%d errors, first %+v", len(got), got[0])
	}
	if got[1].Message != manyMessages || got[1].Count < 19000 {
		t.Errorf("%+v", got[1])
	}
}

func TestRealErrorsComeBeforeAFlood(t *testing.T) {
	var lines []string
	for i := range errorsShown {
		lines = append(lines, "ERROR: "+word(i), fmt.Sprintf("PHP Warning:  x in /srv/sites/shop/app/a.php on line %d", i+1))
	}
	lines = append(lines, "FATAL: "+word(1)) // has a limit of its own
	got := loggedErrors(t, lines...)
	if len(got) != errorsShown || got[0].Level != "fatal" {
		t.Fatalf("%d errors, first %+v", len(got), got[0])
	}
	for _, e := range got[1:] {
		if e.Place == "" {
			t.Fatalf("%+v is there instead of one with a place", e)
		}
	}
}

func TestPlaceIsTheLastOne(t *testing.T) {
	for _, line := range []string{
		`[2026-12-25T14:00:00+00:00] app.CRITICAL: x {"exception":"[object] (RuntimeException(code: 0): no \" at /srv/sites/shop/app/fake.php:1) at /srv/sites/shop/app/real.php:7)"} []`,
		`Fri, 25 Dec 2026 14:00:00 +0000 [CRITICAL] request="ab" component="TYPO3.CMS": Core: x thrown in file /fake.php in line 1 | Error thrown in file /srv/sites/shop/app/real.php in line 7. Requested URL: https://a.test/`,
	} {
		if got := loggedErrors(t, line); len(got) != 1 || got[0].Place != "app/real.php:7" {
			t.Errorf("%s: %+v", line, got)
		}
	}
}
