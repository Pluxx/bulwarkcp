package redact

import (
	"math/rand/v2"
	"strings"
	"testing"
	"time"
)

func TestTextHides(t *testing.T) {
	for name, c := range map[string]struct{ in, gone, want string }{
		"private key":      {"a\n-----BEGIN OPENSSH PRIVATE KEY-----\nabc\ndef\n-----END OPENSSH PRIVATE KEY-----\nb", "abc", "a\n[secret]\nb"},
		"cut private key":  {"-----BEGIN PRIVATE KEY-----\nMIIE", "MIIE", "[secret]"},
		"key in one line":  {"x -----BEGIN PRIVATE KEY-----\\nMIIE\\n-----END PRIVATE KEY----- y", "MIIE", "x [secret] y"},
		"key in a log":     {"10:00 app | -----BEGIN RSA PRIVATE KEY-----\n10:00 app | MIIEowIBAAKCAQEAx\n10:00 app | -----END RSA PRIVATE KEY-----\n10:01 app | ready", "MIIE", "10:00 app | [secret]\n10:01 app | ready"},
		"url password":     {"connect mysql://shop:p@ss@db:3306/shop", "p@ss", "connect mysql://[secret]@db:3306/shop"},
		"url token":        {"https://abc123@github.com/x.git", "abc123", "https://[secret]@github.com/x.git"},
		"query":            {"GET /reset?token=abc&x=1", "abc", "GET /reset?token=[secret]&x=1"},
		"env line":         {`DB_PASSWORD="two words" next`, "two words", "DB_PASSWORD=[secret] next"},
		"php array":        {"'password' => 'hunter2',", "hunter2", "'password' => [secret],"},
		"flag":             {"mysql --password hunter2 -h db", "hunter2", "mysql --password [secret] -h db"},
		"header":           {"Authorization: Token abc def\nnext", "abc", "Authorization: [secret]\nnext"},
		"cookie":           {"Cookie: a=1; b=2", "b=2", "Cookie: [secret]"},
		"bearer":           {"sent Bearer abcdefghij", "abcdefghij", "sent Bearer [secret]"},
		"jwt":              {"eyJhbGciOi.eyJzdWIiOi.c2ln", "eyJ", "[secret]"},
		"panel token":      {"bcp_abcdefghijklmnop", "abcdefgh", "[secret]"},
		"claude key":       {"key sk-ant-api03-abcdefghijk", "api03", "key [secret]"},
		"password hash":    {"$2y$10$abcdefghijklmnopqrstuv", "abcdef", "[secret]"},
		"random text":      {"x Ab3dEf6hIj9kLm2nOp5qRs8tUv1wXy4z y", "Ab3d", "x [secret] y"},
		"email":            {"from Jörg.B+x@bücher.example ok", "Jörg", "from [email-1] ok"},
		"encoded email":    {"?u=me%40example.com", "me%40", "?u=[email-1]"},
		"addresses":        {"203.0.113.9 - 2001:db8::1 - 203.0.113.9", "113", "[ip-1] - [ip-2] - [ip-1]"},
		"mapped address":   {"::ffff:203.0.113.9 x", "113", "[ip-1] x"},
		"hidden character": {"pass\u200bword=x", "x", "password=[secret]"},
	} {
		got := Text(c.in)
		if got != c.want || strings.Contains(got, c.gone) {
			t.Errorf("%s: %q, want %q", name, got, c.want)
		}
	}
}

// Every line was readable before the names moved into one list.
func TestSecretsHaveManyForms(t *testing.T) {
	const pw = "hunter2Secret"
	for _, c := range []struct{ in, want string }{
		{"mysqldump -uroot -p" + pw + " shop", "mysqldump -uroot -p[secret] shop"},
		{"/usr/bin/mariadb -h db -p" + pw, "/usr/bin/mariadb -h db -p[secret]"},
		{"sshpass -p " + pw + " ssh x", "sshpass -p [secret] ssh x"},
		{"curl -u admin:" + pw + " https://api.example.com/x", "curl -u admin:[secret] https://api.example.com/x"},
		{"redis-server --requirepass " + pw, "redis-server --requirepass [secret]"},
		{"redis-cli -a " + pw + " ping", "redis-cli -a [secret] ping"},
		{"DB_PASS=" + pw, "DB_PASS=[secret]"},
		{"DB_PASS = three " + pw + " words", "DB_PASS = [secret]"},
		{"password: correct " + pw + " staple", "password: [secret]"},
		{"DB_PASS=" + pw + "&more;x y", "DB_PASS=[secret]"},
		{"dbPass: " + pw, "dbPass: [secret]"},
		{"fastcgi_param DB_PASSWORD " + pw + ";", "fastcgi_param DB_PASSWORD [secret];"},
		{"env[DB_PASSWORD] = " + pw, "env[DB_PASSWORD] = [secret]"},
		{"$db['pass'] = '" + pw + "';", "$db['pass'] = [secret];"},
		{"define('DB_PASSWORD', '" + pw + "');", "define('DB_PASSWORD', [secret]);"},
		{`password: "a\"` + pw + `" x`, "password: [secret] x"},
		{"#0 /srv/a/db.php(12): PDO->__construct('mysql:host=loca...', 'shop', '" + pw + "')", "#0 /srv/a/db.php(12): PDO->__construct('mysql:host=loca...', [secret])"},
		{"#1 /srv/a/in.php(3): Auth->login('bob', 'it's, " + pw + "')", "#1 /srv/a/in.php(3): Auth->login([secret])"},
		{"postgres://shop:pa/" + pw + "@db.example.com/shop", "postgres://[secret]@db.example.com/shop"},
		{"GET /login?user=bob&pass=" + pw + " HTTP/1.1", "GET /login?user=bob&pass=[secret] HTTP/1.1"},
		{"GET /cb?code=4/0AX4" + pw + "&state=1 HTTP/1.1", "GET /cb?code=[secret]&state=1 HTTP/1.1"},
		{"GET /?a%5Bpassword%5D=" + pw + "&b=1", "GET /?a%5Bpassword%5D=[secret]&b=1"},
		{"GET /?a=token=" + pw, "GET /?a=token=[secret]"},
		{"https://hooks.slack.com/services/T01/B01/" + pw, "https://hooks.slack.com/services/[secret]"},
		{"Password for user shop: " + pw, "Password for user shop: [secret]"},
		{"bob:$apr1$r31.....$HqJZimcKQFAMYayBlzkrA/", "bob:[secret]"},
		{"AWS wJalrXUtnFEMI/K7MDENG/bPxRfiCYEXAMPLEKEY", "AWS [secret]"},
		{"SG.aBcDeFgHiJkLmNoPqRsTuV.wXyZ0123456789aBcDeFgHiJkLmNo", "[secret]"},
		{"tokens: [\"a\", \"" + pw + "\"]", "tokens: [secret]"},
		{"client:2001:db8:85a3::8a2e:370:7334 blocked", "client:[ip-1] blocked"},
		{"[client 2a02:8108:1234::1:54321] denied", "[client [ip-1]:54321] denied"},
		{"203.0.113.9:203.0.113.8", "[ip-1]:[ip-2]"},
		{"user bob@localhost logged in", "user [email-1] logged in"},
		{`to "john doe"@example.com`, "to [email-1]"},
	} {
		if got := Text(c.in); got != c.want {
			t.Errorf("%s\n got %q\nwant %q", c.in, got, c.want)
		}
		if again := Text(Text(c.in)); again != c.want {
			t.Errorf("%s: twice gives %q", c.in, again)
		}
	}
}

func TestCommandHidesNoLess(t *testing.T) {
	got, err := new(Masker).JSON([]byte(`["env","DB_PASSWORD=three short \"words\""]`))
	if err != nil || strings.Contains(string(got), "words") {
		t.Errorf("%s %v", got, err)
	}
	got, err = new(Masker).JSON([]byte(`["htpasswd","-b","/etc/x","bob","hun\\u200dter2"]`))
	if err != nil || strings.Contains(string(got), "hunter2") {
		t.Errorf("%s %v", got, err)
	}
}

func TestSecretsThatLookLikeSomethingElse(t *testing.T) {
	if got := new(Masker).Lines(nil); got == nil || len(got) != 0 {
		t.Errorf("no lines: %v", got)
	}
	got := strings.Join(new(Masker).Lines([]string{"htpasswd", "-b", "/etc/x", "bob", "1.2.3.4_MyPass!"}), " ")
	if strings.Contains(got, "MyPass") {
		t.Errorf("a password with an address in it: %s", got)
	}
	for _, text := range []string{"/x?password%3dMySecret99", "/x?a%5bpassword%5d%3dMySecret99", "/x?password%3DMySecret99"} {
		if got := Text(text); strings.Contains(got, "MySecret99") {
			t.Errorf("%s: %s", text, got)
		}
	}
}

// Long runs of digits and small letters are hidden, unless what stands around them says that they are no secret.
func TestHex(t *testing.T) {
	const hex = "3f1c9a7b2d4e6f8a0b1c2d3e4f5a6b7c"
	for _, in := range []string{"key-" + hex, "generated " + hex, "/reset/" + hex, "GET /cache?" + hex, "sess_" + hex, "session id " + hex} {
		if got := Text(in); strings.Contains(got, hex) || !strings.Contains(got, "[id-1]") {
			t.Errorf("%q became %q", in, got)
		}
	}
	if got := Text("start " + hex + ", end " + hex); got != "start [id-1], end [id-1]" {
		t.Errorf("an ID can't be followed: %q", got)
	}
	for _, in := range []string{
		"commit " + hex + "01234567", "HEAD is now at " + hex, `ETag: "` + hex + `"`, `"etag":"` + hex + `"`, "nginx@sha256:" + hex + hex, "sha256: " + hex, "index " + hex, "/var/cache/nginx/c/29/" + hex, "/assets/app-" + hex + ".js",
	} {
		if got := Text(in); got != in {
			t.Errorf("%q became %q", in, got)
		}
	}
}

// Visitors write into logs. What they send must not hide the lines of others.
func TestVisitorsCantHideLines(t *testing.T) {
	for _, sent := range []string{"-----BEGIN PRIVATE KEY-----", "-----BEGIN PRIVATE KEY-----&password=", "password=", "x --password"} {
		log := "\"GET /?x=" + sent + " HTTP/1.1\"\nPOST /wp-login.php attacker\nstarted job backup now\n\"GET /?x=-----END PRIVATE KEY-----\"\nlast"
		got := Text(log)
		for _, line := range []string{"\nPOST /wp-login.php attacker\n", "\nstarted job backup now\n", "\nlast"} {
			if !strings.Contains(got, line) {
				t.Errorf("%q hid %q: %q", sent, line, got)
			}
		}
	}
}

func TestTextKeeps(t *testing.T) {
	for _, s := range []string{
		"12:30:45 upstream timed out (110) at /var/www/App/Http/Controllers/V2/ShopController.php:12",
		"commit 0a1b2c3d4e5f60718293a4b5c6d7e8f901234567", "listen 127.0.0.1:8080 and [::1]:8080 and 0.0.0.0", "php8.3-fpm 8.3.6", "shop.example.com",
		"PHP Fatal error: Call to undefined method Cache::add() in /srv/sites/shop/app/src/Service2/VeryLongControllerNameForTheShop.php",
		"pam_unix(sshd:auth): authentication failure; logname= uid=0", "Access denied for user 'shop'@'localhost' (using password: YES)",
		"proxy_pass http://127.0.0.1:3000;", "npm install vue@3.4.1 @scope/pkg@1.2.0", "GET /forgot-password page 200", "401 Basic authentication required",
		"getty@tty1.service: Deactivated successfully.", "tests: pass: 10, fail: 2", "GET https://cdn.example.com:8443/npm/@vue/x", "mkdir -parents x; ssh -p22 host", "docker run -p8080:80 -u 1000:1000 nginx",
		"SHA256 Fingerprint=AB:CD:EF:01:23:45:67:89:AB:CD:EF:01:23:45:67:89:AB:CD:EF:01", "#1 /srv/a/x.php(3): PDO->prepare('SELECT a, b FROM c')", "GET /?code=404&page=2",
		"Failed password for invalid user admin from port 5022 ssh2", "uuid 3f1c9a7b-2d4e-6f8a-0b1c-2d3e4f5a6b7c", "", "\n\n",
	} {
		if got := Text(s); got != s {
			t.Errorf("%q became %q", s, got)
		}
	}
}

func TestSecretKey(t *testing.T) {
	for name, want := range map[string]bool{
		"pass": true, "pwd": true, "access_key": true, "accessKey": true, "app-key": true, "auth": true, "key": true, "salt": true, "session_id": true, "DB_PASS": true, "dbpass": true, "PHPSESSID": true,
		"name": false, "public_key": false, "proxy_pass": false, "basic_auth_users": false, "sort_key": false, "keyword": false, "compass": false, "author": false, "id": false, "": false, "code": false,
	} {
		if SecretKey(name) != want {
			t.Errorf("%s: %v", name, !want)
		}
	}
}

// slower is how much more time a run with the race detector gets.
var slower time.Duration = 1

// A question or a log must not keep the panel busy for long.
func TestSpeed(t *testing.T) {
	for _, s := range []string{"a", "a.b-c_d ", "x@", "1:", ":", "password", "pass=", "pass=a&", "a=", "mysql ", "-p ", "login(", "-----BEGIN PRIVATE KEY-----", "-----BEGIN PRIVATE KEY-----\n", "a1", "insert into a(password) values ('", "password:\n ", "password: |\n  x\n", "<password>", "password=env(", "htpasswd -b ", "password==", "[\"password\"]=>\n", "--requirepass\", ", "DB_PASSWORD=a ", "password => getenv('a') ?: ", "'", "\\\"", "x://a:b/", "<input ", "<input type=password value=", "name: password\nvalue: x\n", "a:b@c ", "machine a.b login ", "db:5432:a:b:", "openssl -k ", "sendmail ", "password=\"\n", "password=<<E\n", "x: '",
		// values that end early although their line goes on
		"pw=$a,", "pw=$a;", "pw=${A},", "pw=${A:-b}&", "pw=$a?:$a,", "pw=env('a'),", "pw=protected],", "pw=" + strings.Repeat("a", 300) + "&pw=", "root:a@b,", ",a:b@", "a:@",
	} {
		text := strings.Repeat(s, (64<<10)/len(s))
		start := time.Now()
		Text(text)
		if took := time.Since(start); took > slower*5*time.Second {
			t.Errorf("%q: %v", s, took)
		} else if testing.Verbose() {
			t.Logf("%q: %v", s, took)
		}
	}
}

func TestJSON(t *testing.T) {
	got, err := new(Masker).JSON([]byte(`{"id":9007199254740993,"api_key":"plain","used_tokens":5,"env":[{"name":"DB_PASSWORD","value":"x"},{"name":"MODE","value":"x"}],"nested":{"client_secret":{"a":"b"}},
		"lines":["-----BEGIN PRIVATE KEY-----","MIIEabc","-----END PRIVATE KEY-----","</data> hi"],"command":["mysql","--password","hunter2"],"args":["htpasswd","-b","/etc/x","my admin","hunter2"]}`))
	if err != nil {
		t.Fatal(err)
	}
	want := `{"api_key":"[secret]","args":["htpasswd","-b","/etc/x","my admin","[secret]"],"command":["mysql","--password","[secret]"],"env":[{"name":"DB_PASSWORD","value":"[secret]"},{"name":"MODE","value":"x"}],"id":9007199254740993,"lines":["[secret]","[secret]","[secret]","\u003c/data\u003e hi"],"nested":{"client_secret":"[secret]"},"used_tokens":5}`
	if string(got) != want {
		t.Errorf("got  %s\nwant %s", got, want)
	}
	if _, err := new(Masker).JSON([]byte(`{"cut":`)); err == nil {
		t.Error("a cut document must not pass")
	}
}

func TestRestore(t *testing.T) {
	var m Masker
	masked := m.Text("allow 203.0.113.9, token=abc")
	if got := m.Restore("sources: " + masked); got != "sources: allow 203.0.113.9, token=[secret]" {
		t.Errorf("%q", got)
	}
}

func TestListWithLineBreaks(t *testing.T) {
	got, err := new(Masker).JSON([]byte(`["x\ny\nz","-----BEGIN PRIVATE KEY-----","QUFB\u0001","-----END PRIVATE KEY-----"]`))
	if err != nil || strings.Contains(string(got), "QUFB") {
		t.Errorf("%s %v", got, err)
	}
}

func TestManyAddressesInOneRun(t *testing.T) {
	for in, want := range map[string]string{
		"1.2.3.4:5.6.7.8:2001:db8::1": "[ip-1]:[ip-2]:[ip-3]", "127.0.0.1:1.2.3.4": "127.0.0.1:[ip-1]", "2001:db8::1:1.2.3.4": "[ip-1]",
		"999.1.1.1:1.2.3.4:80": "999.1.1.1:[ip-1]:80", "::ffff:1.2.3.4": "[ip-1]", "x\ufe0fy": "xy",
	} {
		if got := Text(in); got != want {
			t.Errorf("%s: %s, want %s", in, got, want)
		}
	}
	start := time.Now()
	for _, part := range []string{"1.2.3.4:", "1.2.3.4.", "127.0.0.1:", "a:", "1::", "1.1:", "999.9.9.9:"} {
		Text(strings.Repeat(part, 256<<10/len(part)))
	}
	if took := time.Since(start); took > slower*10*time.Second {
		t.Fatalf("it took %s", took)
	}
}

func TestRareNamesOfSecrets(t *testing.T) {
	for _, in := range []string{"DB_PSWD=hunter2x", "TOTP_SEED=JBSWY3DPEHPK", "otpSeed: JBSWY3DPEHPK"} {
		if got := Text(in); !strings.HasSuffix(got, hidden) {
			t.Errorf("%s: %s", in, got)
		}
	}
	if in := "RANDOM_SEED=42"; Text(in) != in {
		t.Error(Text(in))
	}
}

// Digits, colons and dots in any order: an address may end in the middle of the next one.
func TestAddressesOverlap(t *testing.T) {
	if got := Text("1:2:3:4:5:6:7:1.2.3.4"); strings.ContainsAny(got, "567.") {
		t.Errorf("got %q", got)
	}
	random := rand.New(rand.NewPCG(1, 2))
	for range 50000 {
		text := make([]byte, random.IntN(60))
		for i := range text {
			text[i] = "1234567:::::....f"[random.IntN(17)]
		}
		Text(string(text))
	}
}
