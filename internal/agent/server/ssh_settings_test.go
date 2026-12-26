package server

import (
	"crypto/ed25519"
	"crypto/rand"
	"crypto/rsa"
	"encoding/base64"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"golang.org/x/crypto/ssh"

	"bulwarkcp/internal/agent/ops"
)

const usualSSHD = "port 22\nlistenaddress 0.0.0.0:22\npermitrootlogin without-password\npasswordauthentication yes\nkbdinteractiveauthentication no\nusepam yes\npubkeyauthentication yes\nauthenticationmethods any\nforcecommand none\n"

func TestSSHDValues(t *testing.T) {
	for name, c := range map[string]struct {
		change        string // replaces the line with the same key
		root          string
		password, key bool
	}{
		"usual":                    {"", "keys", true, true},
		"no password":              {"passwordauthentication no", "keys", false, true},
		"PAM asks":                 {"passwordauthentication no\nkbdinteractiveauthentication yes", "keys", true, true},
		"PAM is off":               {"passwordauthentication no\nkbdinteractiveauthentication yes\nusepam no", "keys", false, true},
		"no keys":                  {"pubkeyauthentication no", "keys", true, false},
		"key and code":             {"kbdinteractiveauthentication yes\nauthenticationmethods publickey,keyboard-interactive:pam", "keys", false, false},
		"key and code, or a key":   {"authenticationmethods publickey,password publickey", "keys", false, true},
		"password with a second":   {"kbdinteractiveauthentication yes\nauthenticationmethods password,keyboard-interactive", "keys", true, false},
		"a method that is off":     {"passwordauthentication no\nauthenticationmethods password", "keys", false, false},
		"root may do everything":   {"permitrootlogin yes", "yes", true, true},
		"root may run one command": {"permitrootlogin forced-commands-only", "keys", true, true},
		"root stays outside":       {"permitrootlogin no", "no", true, true},
	} {
		v := parseSSHD(usualSSHD)
		for key, values := range parseSSHD(c.change) {
			v[key] = values
		}
		if v.rootLogin() != c.root || v.password() != c.password || v.key() != c.key {
			t.Errorf("%s: %s %v %v", name, v.rootLogin(), v.password(), v.key())
		}
	}
	if parseSSHD("permitrootlogin forced-commands-only").keysForRoot() || !parseSSHD(usualSSHD).keysForRoot() {
		t.Error("keys of root")
	}
}

func TestSSHAdmits(t *testing.T) {
	for config, want := range map[string]bool{
		"": true, "allowusers bob\nallowusers ann": true, "allowusers bob": false, "allowusers a*": true, "allowusers ann@10.0.0.1": true,
		"denyusers ann": false, "allowusers ann\ndenyusers *": false, "allowgroups sudo": true, "allowgroups wheel": false, "denygroups su?o": false,
		"allowusers [a]nn": false, "allowusers ann\nallowgroups wheel": false,
	} {
		if got := parseSSHD(config).admits("ann", []string{"ann", "sudo"}); got != want {
			t.Errorf("%q: %v", config, got)
		}
	}
}

func TestSudoRules(t *testing.T) {
	text := `
Defaults env_reset
#%wheel ALL=(ALL) ALL
root	ALL=(ALL:ALL) ALL
%admin ALL=(ALL) ALL
%google-sudoers ALL=(ALL:ALL) NOPASSWD:ALL
ubuntu , eve ALL = NOPASSWD: SETENV: ALL
long ALL=(ALL) \
  ALL
backup ALL=(root) NOPASSWD: /usr/bin/rsync
web ALL=(www-data) NOPASSWD: ALL
own ALL=(:adm) ALL
elsewhere otherhost=(ALL) ALL
FULL ALL=(ALL) ALL, !/bin/su
%a=x,user=x ALL=(ALL) ALL
User_Alias ADMINS = zoe
`
	var got []string
	for _, r := range sudoRules(text) {
		name := r.who
		if r.free {
			name += "!"
		}
		got = append(got, name)
	}
	if want := []string{"root", "%admin", "%google-sudoers!", "ubuntu!", "eve!", "long", "FULL"}; !slices.Equal(got, want) {
		t.Errorf("%q", got)
	}
}

func TestAdmins(t *testing.T) {
	passwd := strings.Join([]string{
		"root:x:0:0::/root:/bin/bash", "ann:x:1000:1000::/home/ann:/bin/bash", "bob:x:1001:27::/home/bob:/bin/zsh", "nokey:x:1002:1002::/home/nokey:/bin/bash",
		"cloud:x:1003:1003::/home/cloud:/bin/bash", "daemon:x:1:1::/:/usr/sbin/nologin", "s_shop:x:20000:20000::/srv/sites/shop:/usr/sbin/nologin",
		"x,user=root:x:1004:27::/:/bin/bash", "toor:x:0:0::/root:/bin/sh", "old:x:1005:27::/home/old:/bin/bash",
	}, "\n")
	group := "root:x:0:\nsudo:x:27:ann,nokey,daemon,s_shop\ncloud:x:1003:\n"
	shadow := "root:*:1::::::\nann:$y$abc:1::::::\nbob:$y$abc:1::::::\nnokey:!:1::::::\ncloud:!:1::::::\ns_shop:!:1::::::\nold:$y$x:1:0:9:7::19000:\n"
	accounts := parseAccounts(passwd, group, shadow, time.Unix(1_766_700_000, 0))
	var names []string
	for _, a := range adminsOf(accounts, sudoRules("%sudo ALL=(ALL:ALL) ALL\ncloud ALL=(ALL) NOPASSWD:ALL\n")) {
		names = append(names, a.name)
		if a.expired != (a.name == "old") || a.password != slices.Contains([]string{"ann", "bob", "old"}, a.name) {
			t.Errorf("%+v", a)
		}
	}
	// nokey can't use sudo: it asks for a password that isn't there.
	if want := []string{"root", "ann", "bob", "cloud", "toor", "old"}; !slices.Equal(names, want) {
		t.Errorf("%q", names)
	}
}

func publicKey(t *testing.T, key any) string {
	t.Helper()
	public, err := ssh.NewPublicKey(key)
	if err != nil {
		t.Fatal(err)
	}
	return public.Type() + " " + base64.StdEncoding.EncodeToString(public.Marshal())
}

func TestCountKeys(t *testing.T) {
	new25519 := func() string {
		public, _, err := ed25519.GenerateKey(rand.Reader)
		if err != nil {
			t.Fatal(err)
		}
		return publicKey(t, public)
	}
	private, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatal(err)
	}
	home := t.TempDir()
	file := filepath.Join(home, "keys")
	first := new25519()
	text := strings.Join([]string{
		"# " + new25519(), "", first + " ann@home", first, `from="10.0.0.1",no-pty ` + new25519(), publicKey(t, &private.PublicKey),
		`no-pty,command="echo 'Please log in as \"ubuntu\", not root';exit 142" ` + new25519(), "cert-authority " + new25519(),
		`expiry-time="20200101" ` + new25519(), `expiry-time="21000101Z" ` + new25519(), `expiry-time="soon" ` + new25519(), "invented " + new25519(), `environment=X ` + new25519(), `no-pty="yes" ` + new25519(), `expiry-time=21000101 ` + new25519(), "ssh-ed25519 AAAA", "garbage",
	}, "\n")
	if err := os.WriteFile(file, []byte(text), 0o600); err != nil {
		t.Fatal(err)
	}
	a := keyAccount{UID: os.Getuid(), GID: os.Getgid(), Home: home, Files: []string{file, file, home + "/missing", home}, Types: []string{"ssh-ed25519", "rsa-sha2-512"}, Strict: true}
	if got := a.count(time.Now()); got != 3 {
		t.Errorf("%d keys", got)
	}
	a.Types = []string{"rsa-sha2-256"}
	if got := a.count(time.Now()); got != 1 {
		t.Errorf("%d RSA keys", got)
	}
	if err := os.Chmod(home, 0o777); err != nil { //nolint:gosec // on purpose
		t.Fatal(err)
	}
	if got := a.count(time.Now()); got != 0 {
		t.Error("others can change the folder, and sshd takes no key from it")
	}
	a.Strict = false
	if got := a.count(time.Now()); got != 1 {
		t.Errorf("without StrictModes: %d", got)
	}
	if os.Getuid() == 0 {
		return // passes every folder
	}
	if err := os.Chmod(home, 0o600); err != nil {
		t.Fatal(err)
	}
	if a.checkWay(file) == nil {
		t.Error("the account can't pass its own folder")
	}
	if err := os.Chmod(home, 0o700); err != nil { //nolint:gosec // a folder, for the cleanup
		t.Fatal(err)
	}
}

func TestConditionalSSH(t *testing.T) {
	dir := t.TempDir()
	write := func(name, text string) string {
		file := filepath.Join(dir, name)
		if err := os.WriteFile(file, []byte(text), 0o600); err != nil {
			t.Fatal(err)
		}
		return file
	}
	plain := write("plain", "PasswordAuthentication yes\n")
	loop := filepath.Join(dir, "loop")
	write("loop", "Include "+loop+"\nMatch Address 10.0.0.0/8\nPermitRootLogin=yes\n")
	for text, want := range map[string]conditional{
		"PasswordAuthentication yes\nPermitRootLogin yes\n":           {},
		"Match all\nPasswordAuthentication yes\n":                     {},
		"Match User bob\n  passwordauthentication \"yes\" # really\n": {found: true, password: true},
		"Match User bob\nPasswordAuthentication no\n":                 {found: true},
		"Match User bob\nX11Forwarding no\n":                          {},
		"Match User bob\nInclude " + plain + "\n":                     {found: true, password: true},
		"Include " + plain + "\nMatch User bob\nMatch All\n":          {},
		"Include " + loop + "\n":                                      {found: true, root: true},
	} {
		var got conditional
		if got.read(write("main", text), false, 0); got != want {
			t.Errorf("%q: %+v", text, got)
		}
	}
}

func TestCheckSSHLogin(t *testing.T) {
	root := adminLogin{account: account{name: "root"}, byKey: true}
	bob := adminLogin{account: account{name: "bob", uid: 1000}, byKey: true}
	look := func(root string, password bool, admins ...adminLogin) sshLook {
		return sshLook{config: parseSSHD(usualSSHD), root: root, password: password, admins: admins}
	}
	without := func(l adminLogin, password bool) adminLogin { l.byKey, l.byPassword = false, password; return l }
	for name, c := range map[string]struct {
		in    ops.SSHApplyIn
		after sshLook
		want  string
	}{
		"keys only":                 {ops.SSHApplyIn{Port: 22, RootLogin: "keys"}, look("keys", false, root), ""},
		"nobody has a key":          {ops.SSHApplyIn{Port: 22, RootLogin: "keys"}, look("keys", false, without(root, false), without(bob, true)), codeNoAdminKey},
		"root is alone":             {ops.SSHApplyIn{Port: 22, RootLogin: "no"}, look("no", false, without(root, false)), codeNoOtherAdmin},
		"the other one has no key":  {ops.SSHApplyIn{Port: 22, RootLogin: "no"}, look("no", false, without(root, false), without(bob, false)), codeNoAdminKey},
		"the other one has nothing": {ops.SSHApplyIn{Port: 22, RootLogin: "no", PasswordLogin: true}, look("no", true, without(root, false), without(bob, false)), codeNoAdminKey},
		"the other one is enough":   {ops.SSHApplyIn{Port: 22, RootLogin: "no"}, look("no", false, without(root, false), bob), ""},
		"root stays open elsewhere": {ops.SSHApplyIn{Port: 22, RootLogin: "no"}, look("yes", false, root, bob), codeForeign},
		"passwords stay on":         {ops.SSHApplyIn{Port: 22, RootLogin: "keys"}, look("keys", true, root), codeForeign},
		"another port wins":         {ops.SSHApplyIn{Port: 2222, RootLogin: "keys"}, look("keys", false, root), codeForeign},
	} {
		if err := checkSSHLogin(c.in, look("keys", true, root, bob), c.after); ops.ErrorCode(err) != c.want {
			t.Errorf("%s: %v", name, err)
		}
	}
	// Passwords are off already, for example with keys for certain addresses: another change must stay possible.
	if err := checkSSHLogin(ops.SSHApplyIn{Port: 22, RootLogin: "keys"}, look("keys", false, without(root, false)), look("keys", false, without(root, false))); err != nil {
		t.Error(err)
	}
}

func TestSSHPortsInRules(t *testing.T) {
	rules, err := renderFirewall([]ops.FirewallRule{{Port: 9000, Protocol: "tcp", Comment: "set ssh_ports"}}, []uint16{22}, nil)
	if err != nil {
		t.Fatal(err)
	}
	want, err := renderFirewall([]ops.FirewallRule{{Port: 9000, Protocol: "tcp", Comment: "set ssh_ports"}}, []uint16{2222, 2223}, nil)
	if got := withSSHPorts(rules, []uint16{2222, 2223}); err != nil || got != want || got == rules {
		t.Errorf("%v\n%s", err, got)
	}
	socket := parseSSHSocket("ActiveState=active\nUnitFileState=enabled\nListen=0.0.0.0:2222 (Stream)\nListen=[::]:2222 (Stream)\n")
	if !socket.active || !socket.enabled || !slices.Equal(socket.ports, []uint16{2222}) {
		t.Errorf("%+v", socket)
	}
	config := parseSSHD(usualSSHD)
	if got := listeningSSHPorts(config, socket); !slices.Equal(got, []uint16{2222}) {
		t.Error(got)
	}
	if got := listeningSSHPorts(config, parseSSHSocket("ActiveState=inactive\nUnitFileState=disabled\nListen=0.0.0.0:2222 (Stream)\n")); !slices.Equal(got, []uint16{22}) {
		t.Error(got)
	}
}

func TestSSHForeign(t *testing.T) {
	l := sshLook{config: parseSSHD(usualSSHD), root: "keys", password: true}
	for own, want := range map[string]bool{
		"": true,
		"PermitRootLogin prohibit-password\nPasswordAuthentication yes\n":            false,
		"Port 22\nPermitRootLogin prohibit-password\nPasswordAuthentication yes\n":   false,
		"Port 2222\nPermitRootLogin prohibit-password\nPasswordAuthentication yes\n": true,
		"PermitRootLogin no\nPasswordAuthentication yes\n":                           true,
		"PermitRootLogin prohibit-password\nPasswordAuthentication no\n":             true,
	} {
		if got := l.foreign([]byte(own)); got != want {
			t.Errorf("%q: %v", own, got)
		}
	}
	if l.foreign(nil) {
		t.Error("without a file of the panel nothing wins over it")
	}
}

func TestShadowExpired(t *testing.T) {
	for line, want := range map[string]bool{
		"a:x:100:0:99999:7:::": false, "a:x:0:0:99999:7:::": true, "a:x:100:0:90:7:::": true, "a:x:150:0:90:7:::": false, "a:x:::::::": false,
		"a:x:100::::::": false, "a:x:100:0:99999:7::200:": true, "a:x:100:0:99999:7::201:": false, "a:x:100:0:-1:7::-1:": false,
	} {
		if got := shadowExpired(strings.Split(line, ":"), 200); got != want {
			t.Errorf("%s: %v", line, got)
		}
	}
	if shellRuns("/bin/missing") || shellRuns("/etc") || shellRuns("/etc/passwd") || !shellRuns("/bin/sh") || !shellRuns("") {
		t.Error("shells")
	}
}

func TestDueLogin(t *testing.T) {
	boot, err := bootID()
	if err != nil {
		t.Skip(err)
	}
	now := time.Now().Unix()
	for name, c := range map[string]struct {
		p    pendingLogin
		want bool
	}{
		"waits":            {pendingLogin{Until: now + 60, Boot: boot}, false},
		"over":             {pendingLogin{Until: now - 1, Boot: boot}, true},
		"from before boot": {pendingLogin{Until: now + 60, Boot: "x"}, true},
	} {
		if c.p.due() != c.want {
			t.Error(name)
		}
	}
}

// A port that every program can take is refused, but a server that has one keeps it.
func TestHighSSHPorts(t *testing.T) {
	for port, want := range map[int]string{1024: codePortHigh, 2222: codePortHigh, 65535: codePortHigh, 80: codePortTaken, 844: codePortTaken} {
		if err := checkNewSSHPort(port); ops.ErrorCode(err) != want {
			t.Errorf("%d: %v", port, err)
		}
	}
	before := sshLook{config: parseSSHD(strings.ReplaceAll(usualSSHD, "22\n", "2222\n"))}
	if !keepsSSHPort(2222, before, nil) || keepsSSHPort(2223, before, nil) || !keepsSSHPort(2223, before, &pendingLogin{Ports: []uint16{2223}}) {
		t.Error("the port of today, or the one before a waiting change")
	}
}

func TestSSHUnit(t *testing.T) {
	for _, c := range []struct {
		state   socketState
		answers bool // on the port that its files name
		want    string
	}{
		{socketState{active: true, service: true}, false, "ssh.socket"}, {socketState{service: true}, false, "ssh.service"},
		{socketState{enabled: true}, true, "ssh.service"}, {socketState{enabled: true}, false, ""},
	} {
		if got := c.state.unit(c.answers); got != c.want {
			t.Errorf("%+v: %q", c, got)
		}
	}
}

func TestReservedPorts(t *testing.T) {
	for in, want := range map[string]string{"": "2222,45000", "2222": "2222,45000", "100-3000,45001": "100-3000,45001,45000", "2222,40000-50000": "2222,40000-50000", "2022,2223": "2223,2222,45000"} {
		if got := withReserved(in, []int{2222, 45000}, []string{"2022"}); got != want {
			t.Errorf("%q: %q", in, got)
		}
	}
	if got := withReserved("2222", nil, []string{"2222"}); got != "" {
		t.Errorf("SSH has left its high port: %q", got)
	}
}

// Every jump of the program has to end inside of it, on the instruction that is meant.
func TestBindGuard(t *testing.T) {
	code := bindGuard([]int{2222, 45000}, 1<<40+7)
	allow, deny := len(code)-4, len(code)-2
	if code[allow].imm != 1 || code[deny].imm != 0 || code[len(code)-1].op != 0x95 {
		t.Fatalf("%+v", code)
	}
	for at, want := range map[int]int{2: allow, 7: allow, 9: allow, 11: deny, 12: deny} {
		if got := at + 1 + int(code[at].off); got != want {
			t.Errorf("jump at %d leads to %d, not %d", at, got, want)
		}
	}
}
