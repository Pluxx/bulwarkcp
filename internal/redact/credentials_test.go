package redact

import (
	"slices"
	"strings"
	"testing"
)

func TestCredentialsAtFixedPlaces(t *testing.T) {
	for _, in := range []string{
		"machine api.github.com login me password Zq7hunter", "machine db1\n  login me\n  account x\n  password Zq7hunter\n", "default login me password Zq7hunter",
		`echo "machine web login me password Zq7hunter" >> ~/.netrc`, "x machine 10.0.0.5 login me password Zq7'hunter",
		"localhost:5432:shop:bob:Zq7hunter", "*:*:*:postgres:Zq7 hunter", `db.example.com:6432:shop:a\:b:Zq7:hunter`, `echo "db:5432:*:bob:Zq7hunter" > ~/.pgpass`, "/var/run/postgresql:5432:shop:bob:Zq7hunter", "[::1]:5433:shop:bob:Zq7hunter",
		"sendmail_path = /usr/sbin/sendmail -t -i -S smtp.example.com:587 -au bob -ap Zq7hunter", "/usr/sbin/sendmail -t -aubob -apZq7hunter", `["swaks", "-au", "bob", "-ap", "Zq7hunter"]`, "sendmail -ap 'Zq7 hunter' -t",
		"openssl enc -aes-256-cbc -d -in a.enc -k Zq7hunter", "openssl enc -K 'Zq7hunter' -iv 0", `["openssl","enc","-k","Zq7hunter"]`, "openssl rsa -in a.key -passin pass:Zq7hunter",
		"shop:Zq7hunter@db", "connect to root:hunter@mariadb now", "dsn=shop:hunter@db:3306", "shop:hunter@db/shop", "oracle://x or bob:Zq7hunter@10.0.0.5", "bob:Zq$7!hunter@db.example.com",
		`{\"key\":\"DB_PASSWORD\",\"val\":\"Zq7hunter\"}`, `{"key": "DB_PASSWORD", "value": "Zq7hunter"}`, "- name: DB_PASSWORD\n  value: my Zq7hunter pass", "option_name: mailserver_pass\noption_value: Zq7hunter", "['key' => 'api_token', 'val' => 'Zq7hunter']",
		`<input type="password" name="x" value="Zq7hunter">`, "<input name=x type=password\n value=Zq7hunter>", `<input value="Zq7>hunter" type='password'>`, `<input type="hidden" name="_token" value="Zq7hunter">`,
		"DB_PASSWORD=\"line one\nZq7hunter\nthree\"\nX=1", "$password = 'one\nZq7hunter';", "define('AUTH_KEY', 'one\nZq7hunter');", "  'password' => '\nZq7hunter\n',", "password: \"one \\\" two\n  Zq7hunter\"",
		"export DB_PASSWORD=$(cat <<EOF\nZq7hunter\nhunter\nEOF\n)", "$password = <<<'EOT'\n  Zq7hunter\n  EOT;", "API_TOKEN: <<-END\n\tZq7hunter\n\tEND",
	} {
		got := Text(in)
		if strings.Contains(got, "hunter") {
			t.Errorf("%q\n  gave %q", in, got)
		} else if again := Text(got); again != got {
			t.Errorf("%q: twice gives %q\n  then %q", in, got, again)
		}
	}
	for _, in := range []string{
		`{"env":[{"key":"DB_PASSWORD","val":"Zq7hunter"}]}`, `{"option_name":"mailserver_pass","option_value":"Zq7hunter"}`, `{"meta_key":"api_token","meta_value":["Zq7hunter"]}`,
		`["sendmail","-ap","Zq7hunter"]`, `["openssl","enc","-k","Zq7hunter"]`,
	} {
		if got, err := new(Masker).JSON([]byte(in)); err != nil || strings.Contains(string(got), "hunter") {
			t.Errorf("%s became %s, %v", in, got, err)
		}
	}
	if got, _ := new(Masker).JSON([]byte(`{"option_name":"blogname","option_value":"My shop"}`)); !strings.Contains(string(got), "My shop") {
		t.Errorf("a harmless option: %s", got)
	}
}

func TestOrdinaryTextIsNoCredential(t *testing.T) {
	for _, s := range []string{
		"This machine needs a login before the password reset", "the machine needs login before password reset", "default password policy applied", "virtual machine web1 started", "Login failed\nPassword incorrect",
		"src/main.c:12:5:error:expected ;", "app.log:1234:ERROR:db:timeout", "127.0.0.1:5432:5432", "10:15:32:123 worker started", "tcp LISTEN 0 *:5432 *:*", "db:5432: connection refused",
		"cp -ap /usr/sbin/sendmail /tmp/x", "ps -ap 1234", "sendmail[123]: stat=Sent", "sendmail -t -i && cp -ap a b", "openssl x509 -in a.pem -noout", "curl -k https://localhost/",
		"nginx:1.27@sha256:0123", "npm:react@next", "app:v1.2@latest", "session opened for sshd:root@pts/0", "note:see@home",
		"name: MODE\nvalue: fast", "option_name: blogname\noption_value: My shop",
		`<input type="password" name="pw" placeholder="Enter your password">`, `<input type="password" value="">`, `<input type="text" name="city" value="Berlin">`, `<input type="submit" name="login_password" value="Sign in">`,
		"cat <<EOF\nhello\nEOF", "Password: 'abc\nnext line of the log", "$sql = <<<SQL\nSELECT 1\nSQL;",
	} {
		if s == "Password: 'abc\nnext line of the log" { // no quote closes it, so only the first line goes
			if got := Text(s); !strings.HasSuffix(got, "\nnext line of the log") {
				t.Errorf("%q became %q", s, got)
			}
			continue
		}
		if got := Text(s); got != s {
			t.Errorf("%q became %q", s, got)
		}
	}
	// What a visitor sends stands in the middle of a line and hides no other one.
	for _, sent := range []string{`password="`, "password=<<EOF", "token='x"} {
		log := "1.2.3.4 GET /?" + sent + "\nstarted job backup\nEOF\n\"\n'\nlast"
		if got := Text(log); !strings.Contains(got, "\nstarted job backup\n") || !strings.HasSuffix(got, "\nlast") {
			t.Errorf("%q hid lines: %q", sent, got)
		}
	}
}

func TestKnownValuesInOtherEncodings(t *testing.T) {
	var m Masker
	m.Know("Kq7/ä b&c+d")
	for _, form := range []string{"Kq7%2F%C3%A4%20b%26c%2Bd", "Kq7%252F%25C3%25A4%2Bb%2526c%252Bd", "Kq7%252F%25C3%25A4%2520b%2526c%252Bd", `Kq7\/\u00e4 b&c+d`} {
		if got := m.Text("got " + form + " here"); got != "got [secret] here" {
			t.Errorf("%q became %q", form, got)
		}
	}
}

func TestPasswordsMayHoldTheirDelimiters(t *testing.T) {
	for in, want := range map[string]string{
		"root:P@ssw0rd1!@10.0.0.5":                   "root:[secret]@[ip-1]",
		"admin:Tr0ub:4dor@db.internal:5432":          "admin:[secret]@db.internal:5432",
		"shop:Pa55@word@db.internal":                 "shop:[secret]@db.internal",
		"connect shop:Pa55wo/rd@db.internal":         "connect shop:[secret]@db.internal",
		"shop:P@ssw0rd1!@db.internal:3306":           "shop:[secret]@db.internal:3306",
		"DSN shop:Summer/2026!@db.internal/shop":     "DSN shop:[secret]@db.internal/shop",
		"root:Zq7hunter@db,img:1@sha256:0123":        "root:[secret]@db,img:1@sha256:0123",
		"admin:12:45@db":                             "admin:[secret]@db",
		"root:Zq7@@db":                               "root:[secret]@db",
		"shop:" + strings.Repeat("Zq7@", 40) + "@db": "shop:[secret]@db",
	} {
		if got := Text(in); got != want || Text(got) != want {
			t.Errorf("%q\n  gave %q, then %q", in, got, Text(got))
		}
	}
	for _, s := range []string{
		"//cdn.example.com:8443/npm/@Vue/x", "GET https://cdn.example.com:8443/npm/@vue/X", "registry:5000/app/Img@sha256:0123", "nginx:1.27@sha256:0123,redis:7@sha256:4567", "10:15:32,123:Bob@web1/x", "main.go:12:Expected@line/x",
		"url:https://github.com/org/@scope/pkg", "path:/srv/App/@types/node", "deps:@types/node@20.1", "see:foo/bar@baz/x", "T10:15:32/Foo@bar/x", "npm:@Scope/pkg@next",
	} {
		if got := Text(s); got != s {
			t.Errorf("%q became %q", s, got)
		}
	}
	if got := Text("recipients:Bob@x.com,Alice@y.com"); got != "recipients:[email-1],[email-2]" {
		t.Errorf("a list of people: %q", got)
	}
}

// The value is read in pieces. No end of a piece may leave the tail of a secret behind.
func TestLongValuesHaveNoTail(t *testing.T) {
	for _, form := range []string{`pw=%,TAIL x`, `pw=%;TAIL x`, `pw="%\" TAIL" x`, `pw="%\\\" TAIL" x`, `pw='%\' TAIL' x`, `pw=\"%\\\\n TAIL\" x`, `pw="%&a=TAIL" x`, `pw="%é TAIL" x`} {
		for _, size := range []int{shortValue, 4 * shortValue} {
			for n := size - 12; n < size+3; n++ {
				in := strings.Replace(form, "%", strings.Repeat("a", n), 1)
				if got := Text(in); strings.Contains(got, "TAIL") || !strings.HasSuffix(got, " x") {
					t.Fatalf("%s with %d signs: %q", form, n, got[max(0, len(got)-60):])
				}
			}
		}
	}
}

func masked(t *testing.T, m *Masker, lines []string) []string {
	t.Helper()
	got := m.Lines(lines)
	if len(got) != len(lines) {
		t.Fatalf("%q became %d texts: %q", lines, len(got), got)
	}
	return got
}

// A visitor who opens something in one line of a log must not hide the lines of others.
func TestListsKeepTheirLines(t *testing.T) {
	real := []string{"started job backup", "POST /wp-login.php attacker", "(note) deleted, 5 files"}
	for _, sent := range [][2]string{
		{`password="x`, `"`}, {"password='x", "';"}, {`password="`, `"`}, {"api_key=<<E", "E"}, {"$password = <<<'E'", "E;"}, {"export TOKEN=$(cat <<E", "E"},
		{"insert into a(b, password) values ('x', 'y", "')"}, {"insert into a(password) values (", ")"}, {`["password"]=> string(82) "`, `"`}, {`<input type="password" value="x`, `">`}, {"-----BEGIN PRIVATE KEY-----", "-----END PRIVATE KEY-----"},
		{"password=[", "]"}, {"password={", "}"}, {`machine a.b login "x`, `"`}, {"password=\n\"x", "\""},
	} {
		for _, before := range []string{"", "10:00 app | "} {
			lines := append(append([]string{before + sent[0]}, real...), sent[1], "last")
			got := masked(t, new(Masker), lines)
			for i, line := range real {
				if got[i+1] != line {
					t.Errorf("%q changed %q to %q", sent[0], line, got[i+1])
				}
			}
			if got[len(got)-1] != "last" {
				t.Errorf("%q changed the end: %q", sent[0], got)
			}
		}
	}
	// What follows an opening quote is still looked at.
	got := masked(t, new(Masker), []string{`password="x y`, "token=Zq7hunter", "insert into a(password) values ('x", "insert into a(password) values ('Zq7hunter')", `"`})
	if all := strings.Join(got, "\n"); strings.Contains(all, "hunter") || strings.Contains(all, "x y") {
		t.Errorf("%q", got)
	}
}

func TestSecretsSpanTheTextsOfAList(t *testing.T) {
	var m Masker
	m.Know("first Zq7\nhunter line\nthird")
	for _, c := range []struct{ in, want []string }{
		{[]string{"a", "-----BEGIN RSA PRIVATE KEY-----", "Proc-Type: 4,ENCRYPTED", "", "MIIEow", "-----END RSA PRIVATE KEY-----", "b"}, []string{"a", hidden, hidden, "", hidden, hidden, "b"}},
		{[]string{"key: -----BEGIN PRIVATE KEY-----", "MIIEhunter"}, []string{"key: " + hidden, hidden}},
		{[]string{"x\n-----BEGIN PRIVATE KEY-----", "hunter", "MIIE\n-----END PRIVATE KEY-----\ny"}, []string{"x\n" + hidden, hidden, hidden + "\n" + hidden + "\ny"}},
		{[]string{"run it", "--password", "hunter"}, []string{"run it", "--password", hidden}},
		{[]string{"password: |", "  hunter one", "  hunter two", "next: 1"}, []string{"password: |", "  " + hidden, hidden, "next: 1"}},
		{[]string{"got first Zq7", "hunter line", "third x"}, []string{"got " + hidden, hidden, hidden + " x"}},
		{[]string{"a b", "password=\"one\nhunter\"\nz", "c"}, []string{"a b", "password=" + hidden + "\nz", "c"}},
	} {
		if got := masked(t, &m, c.in); !slices.Equal(got, c.want) {
			t.Errorf("%q\n gave %q\n want %q", c.in, got, c.want)
		} else if again := masked(t, &m, got); !slices.Equal(again, got) {
			t.Errorf("twice: %q", again)
		}
	}
}
