package server

import (
	"archive/tar"
	"bytes"
	"context"
	"fmt"
	"net"
	"net/netip"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"syscall"
	"testing"

	"bulwarkcp/internal/agent/ops"
	"bulwarkcp/internal/agent/validate"
	"bulwarkcp/internal/packs/protocol"
)

type part = tar.Header

const packPath = "./usr/lib/bulwarkcp/packs/llm/"

func dir(name string) part { return part{Typeflag: tar.TypeDir, Name: name, Mode: 0o755} }
func file(name string, mode int64) part {
	return part{Typeflag: tar.TypeReg, Name: name, Mode: mode}
}

// testPack is a good pack until a test changes it.
type testPack struct {
	control  string
	manifest string
	extra    []part // in the package
	meta     []part // next to its control file
}

func goodPack() testPack {
	return testPack{
		control: "Package: bulwarkcp-pack-llm\nVersion: 1.2.3\nArchitecture: " + runtime.GOARCH + "\nMaintainer: x <x@example.com>\nDepends: bulwarkcp, ca-certificates\n" +
			"Bulwarkcp-Protocol: 1\nDescription: x\n Conflicts: with nothing\n",
		manifest: `{"name":"llm","version":"1.2.3","protocol":1,"program":"bulwarkcp-pack-llm","later":true}`,
	}
}

func (p testPack) write(t *testing.T) string {
	t.Helper()
	folders := []part{dir("./usr/"), dir("./usr/lib/"), dir("./usr/lib/bulwarkcp/"), dir("./usr/lib/bulwarkcp/packs/"), dir(packPath)}
	files := append(folders, file(packPath+"bulwarkcp-pack-llm", 0o755), file(packPath+"manifest.json", 0o644))
	content := map[string]string{packPath + "manifest.json": p.manifest, "./control": p.control}
	if p.manifest == "" {
		files = files[:len(files)-1]
	}
	path := filepath.Join(t.TempDir(), "pack.deb")
	var deb bytes.Buffer
	deb.WriteString("!<arch>\n")
	for _, m := range []struct {
		name string
		data []byte
	}{
		{"debian-binary", []byte("2.0\n")},
		{"control.tar", tarOf(t, append([]part{file("./control", 0o644), file("./md5sums", 0o644)}, p.meta...), content)},
		{"data.tar", tarOf(t, append(files, p.extra...), content)},
	} {
		fmt.Fprintf(&deb, "%-16s%-12d%-6d%-6d%-8s%-10d`\n", m.name, 0, 0, 0, "100644", len(m.data))
		deb.Write(m.data)
		if len(m.data)%2 == 1 {
			deb.WriteByte('\n')
		}
	}
	if err := os.WriteFile(path, deb.Bytes(), 0o600); err != nil {
		t.Fatal(err)
	}
	return path
}

func tarOf(t *testing.T, parts []part, content map[string]string) []byte {
	t.Helper()
	var out bytes.Buffer
	w := tar.NewWriter(&out)
	for _, h := range parts {
		text := content[h.Name]
		if h.Typeflag == tar.TypeReg {
			h.Size = int64(len(text))
		}
		if err := w.WriteHeader(&h); err != nil {
			t.Fatal(err)
		}
		if _, err := w.Write([]byte(text)[:h.Size]); err != nil {
			t.Fatal(err)
		}
	}
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
	return out.Bytes()
}

func needDpkg(t *testing.T) {
	if _, err := exec.LookPath("/usr/bin/dpkg-deb"); err != nil {
		t.Skip("dpkg-deb is missing")
	}
}

func TestCheckPack(t *testing.T) {
	needDpkg(t)
	m, err := checkPack(context.Background(), goodPack().write(t), "llm")
	if err != nil || m.Version != "1.2.3" || m.Protocol != 1 {
		t.Fatalf("%+v %v", m, err)
	}
	docs := goodPack()
	docs.extra = []part{dir("./usr/share/"), dir("./usr/share/doc/"), dir("./usr/share/doc/bulwarkcp-pack-llm/"), file("./usr/share/doc/bulwarkcp-pack-llm/NOTICE", 0o644)}
	if _, err := checkPack(context.Background(), docs.write(t), "llm"); err != nil {
		t.Error(err)
	}
}

func TestCheckPackRefuses(t *testing.T) {
	needDpkg(t)
	control := func(old, new string) func(*testPack) {
		return func(p *testPack) { p.control = strings.Replace(p.control, old, new, 1) }
	}
	meta := func(name string) func(*testPack) {
		return func(p *testPack) { p.meta = []part{file("./"+name, 0o755)} }
	}
	extra := func(h ...part) func(*testPack) { return func(p *testPack) { p.extra = h } }
	inFolder := func(h part) func(*testPack) {
		h.Name = packPath + "x"
		return extra(h)
	}
	for name, change := range map[string]func(*testPack){
		"postinst": meta("postinst"), "preinst": meta("preinst"), "prerm": meta("prerm"), "postrm": meta("postrm"), "config": meta("config"),
		"triggers": meta("triggers"), "conffiles": meta("conffiles"), "shlibs": meta("shlibs"), "templates": meta("templates"),
		"script in a folder": func(p *testPack) { p.meta = []part{dir("./x/"), file("./x/postinst", 0o755)} },
		"link as control": func(p *testPack) {
			p.meta = []part{{Typeflag: tar.TypeSymlink, Name: "./md5sum", Linkname: "/etc/shadow"}}
		},

		"other name":         control("Package: bulwarkcp-pack-llm", "Package: bulwarkcp-pack-other"),
		"a line end of dpkg": control("Maintainer: x", "Maintainer: x\x1aEssential: yes"),
		"a carriage return":  control("Maintainer: x", "Maintainer: x\rEssential: yes"),
		"the panel":          control("Package: bulwarkcp-pack-llm", "Package: bulwarkcp"),
		"other architecture": control("Architecture: "+runtime.GOARCH, "Architecture: s390x"),
		"all architectures":  control("Architecture: "+runtime.GOARCH, "Architecture: all"),
		"epoch":              control("Version: 1.2.3", "Version: 1:1.2.3"),
		"other version":      control("Version: 1.2.3", "Version: 1.2.4"),
		"other protocol":     control("Bulwarkcp-Protocol: 1", "Bulwarkcp-Protocol: 2"),
		"no protocol":        control("Bulwarkcp-Protocol: 1\n", ""),
		"Pre-Depends":        control("Depends:", "Pre-Depends:"),
		"dependency":         control("bulwarkcp, ", "bulwarkcp, netcat, "),
		"version of panel":   control("bulwarkcp, ", "bulwarkcp (= 0.1), "),
		"alternative":        control("bulwarkcp, ", "bulwarkcp | netcat, "),
		"Replaces":           control("Depends:", "Replaces: bulwarkcp\nDepends:"),
		"Conflicts":          control("Depends:", "Conflicts: sudo\nDepends:"),
		"Breaks":             control("Depends:", "Breaks: sudo\nDepends:"),
		"Provides":           control("Depends:", "Provides: sudo\nDepends:"),
		"lower case":         control("Depends:", "provides: sudo\nDepends:"),
		"Essential":          control("Depends:", "Essential: yes\nDepends:"),
		"continued field":    control("ca-certificates\n", "ca-certificates\n , netcat\n"),

		"no manifest":         func(p *testPack) { p.manifest = "" },
		"broken manifest":     func(p *testPack) { p.manifest = "{" },
		"manifest of another": func(p *testPack) { p.manifest = strings.Replace(p.manifest, `"llm"`, `"xyz"`, 1) },
		"other program": func(p *testPack) {
			p.manifest = strings.Replace(p.manifest, "bulwarkcp-pack-llm", "../../bulwarkcp-agent", 1)
		},
		"huge manifest": func(p *testPack) { p.manifest = "{" + strings.Repeat(" ", maxPackText+1) + "}" },

		"setuid":           inFolder(file("", 0o4755)),
		"setgid":           inFolder(file("", 0o2755)),
		"sticky":           inFolder(file("", 0o1644)),
		"world-writable":   inFolder(file("", 0o666)),
		"second program":   inFolder(file("", 0o755)),
		"open folder":      extra(part{Typeflag: tar.TypeDir, Name: "./usr/share/", Mode: 0o777}),
		"symlink":          inFolder(part{Typeflag: tar.TypeSymlink, Linkname: "/etc/shadow", Mode: 0o777}),
		"hard link":        inFolder(part{Typeflag: tar.TypeLink, Linkname: packPath + "manifest.json", Mode: 0o644}),
		"device":           inFolder(part{Typeflag: tar.TypeBlock, Devmajor: 8, Mode: 0o644}),
		"terminal":         inFolder(part{Typeflag: tar.TypeChar, Devmajor: 5, Mode: 0o644}),
		"pipe":             inFolder(part{Typeflag: tar.TypeFifo, Mode: 0o644}),
		"owner":            inFolder(part{Typeflag: tar.TypeReg, Uid: 1000, Mode: 0o644}),
		"name of owner":    inFolder(part{Typeflag: tar.TypeReg, Uname: "tran", Mode: 0o644}),
		"group":            inFolder(part{Typeflag: tar.TypeReg, Gid: 4, Mode: 0o644}),
		"path outside":     extra(dir("./etc/"), dir("./etc/cron.d/"), file("./etc/cron.d/x", 0o644)),
		"unit":             extra(file("./usr/lib/systemd/system/x.service", 0o644)),
		"the panel's file": extra(file("./usr/lib/bulwarkcp/bulwarkcp-agent", 0o755)),
		"another pack":     extra(file("./usr/lib/bulwarkcp/packs/xyz/x", 0o644)),
		"dots":             extra(file(packPath+"../../bulwarkcp-agent", 0o644)),
		"absolute":         extra(file("/usr/lib/bulwarkcp/packs/llm/x", 0o644)),
		"no dot":           extra(file("usr/lib/bulwarkcp/packs/llm/x", 0o644)),
		"double slash":     extra(file(packPath+"/x", 0o644)),
		"line break":       extra(file(packPath+"x\ny", 0o644)),
		"folder below":     extra(dir(packPath+"x/"), file(packPath+"x/y", 0o644)),
		"file twice":       extra(file(packPath+"manifest.json", 0o644)),
		"long name":        extra(file(packPath+strings.Repeat("x", 300)+"é", 0o644)),
		"many files": func(p *testPack) {
			for i := range maxPackEntries {
				p.extra = append(p.extra, file(fmt.Sprint(packPath, i), 0o644))
			}
		},
	} {
		p := goodPack()
		change(&p)
		if m, err := checkPack(context.Background(), p.write(t), "llm"); err == nil {
			t.Errorf("%s was accepted: %+v", name, m)
		} else if ops.ErrorCode(err) != "invalid" {
			t.Errorf("%s: %v", name, err)
		}
	}
	if _, err := checkPack(context.Background(), goodPack().write(t), "other"); err == nil {
		t.Error("the package of another pack was accepted")
	}
	garbage := filepath.Join(t.TempDir(), "x.deb")
	if err := os.WriteFile(garbage, []byte("!<arch>\nnonsense"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := checkPack(context.Background(), garbage, "llm"); err == nil {
		t.Error("garbage was accepted")
	}
}

func TestReadPackFile(t *testing.T) {
	folder := t.TempDir()
	pipe, big := filepath.Join(folder, "pipe"), filepath.Join(folder, "big")
	if err := syscall.Mkfifo(pipe, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(big, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Truncate(big, maxPackFile+1); err != nil {
		t.Fatal(err)
	}
	for _, path := range []string{pipe, big, folder, filepath.Join(folder, "missing"), "/dev/zero"} {
		if _, err := readPackFile(path); err == nil {
			t.Errorf("%s was read", path)
		}
	}
}

func TestChoosePack(t *testing.T) {
	record := func(version, speaks string) string {
		return "Package: bulwarkcp-pack-llm\nVersion: " + version + "\nFilename: pool/x.deb\nSHA256: ab\nBulwarkcp-Protocol: " + speaks + "\n"
	}
	next := fmt.Sprint(protocol.Version + 1)
	fits := fmt.Sprint(protocol.Version)
	releases := parsePackReleases(strings.Join([]string{
		record("3.0.0", next), record("2.1.0~beta1", fits), record("2.0.0", fits), record("1.9.0", "x"), record("1.8.0;x", fits), record("1.0.0", fits),
		strings.Replace(record("9.0.0", fits), "Package: bulwarkcp-pack-llm", "Package: bulwarkcp", 1),
		"Package: bulwarkcp-pack-llm\nStatus: install ok installed\nVersion: 8.0.0\nBulwarkcp-Protocol: " + fits + "\n",
	}, "\n"), "llm")
	for _, c := range []struct{ version, suite, want string }{
		{"", "stable", "2.0.0"}, {"", "beta", "2.1.0~beta1"}, {"1.0.0", "stable", "1.0.0"}, {"3.0.0", "stable", ""}, {"2.1.0~beta1", "stable", ""},
		{"1.9.0", "stable", ""}, {"8.0.0", "stable", ""}, {"9.0.0", "stable", ""},
	} {
		got := ""
		if r := choosePack(releases, c.version, c.suite); r != nil {
			got = r.version
		}
		if got != c.want {
			t.Errorf("%q in %s: %q instead of %q", c.version, c.suite, got, c.want)
		}
	}
}

func TestPackServer(t *testing.T) {
	own := []netip.Addr{netip.MustParseAddr("203.0.113.7")}
	for _, c := range []struct {
		port int
		ip   []string
		ok   bool
	}{
		{0, nil, true}, {11434, []string{"127.0.0.1"}, true}, {8443, []string{"192.168.1.9"}, true},
		{11434, nil, false}, {0, []string{"127.0.0.1"}, false},
		{8443, []string{"127.0.0.1"}, false}, {844, []string{"::1"}, false}, {8443, []string{"192.168.1.9", "203.0.113.7"}, false}, {17422, []string{"127.0.0.2"}, false},
	} {
		if err := checkPackServer(ops.PackServer{HostIP: c.ip, Port: c.port}, own); (err == nil) != c.ok {
			t.Errorf("%v port %d: %v", c.ip, c.port, err)
		}
	}
	for _, ip := range []string{"169.254.169.254", "fe80::1", "fe80::1%eth0", "0.0.0.0", "::", "224.0.0.1", "ff02::1", "255.255.255.255", "::ffff:127.0.0.1", "100.100.100.200",
		"168.63.129.16", "fd00:ec2::254", "fd00:42::42", "fd00:a9fe:a9fe::1", "64:ff9b::a9fe:a9fe", "64:ff9b:1::a9fe:a9fe", "::a9fe:a9fe", "2002:a9fe:a9fe::", "127.0.0.1/8", "localhost", "127.1", "", "1.2.3.4\nIPAddressAllow=any", "%i"} {
		if validate.OwnServerIP(ip) == nil {
			t.Errorf("%q was accepted", ip)
		}
	}
	for _, ip := range []string{"127.0.0.1", "::1", "10.0.0.5", "192.168.1.9", "100.64.0.1", "fd00::5", "198.51.100.4", "2001:db8::1"} {
		if err := validate.OwnServerIP(ip); err != nil {
			t.Errorf("%s: %v", ip, err)
		}
	}
}

func TestReachableAddresses(t *testing.T) {
	var found []net.Addr
	for _, s := range []string{"203.0.113.7/24", "127.0.0.1/8", "::1/128", "fe80::1/64", "2001:db8::1/64", "10.0.0.5/8", "203.0.113.7/32", "169.254.1.1/16"} {
		ip, n, err := net.ParseCIDR(s)
		if err != nil {
			t.Fatal(err)
		}
		found = append(found, &net.IPNet{IP: ip, Mask: n.Mask})
	}
	found = append(found, &net.UnixAddr{Name: "x"})
	want := []netip.Addr{netip.MustParseAddr("10.0.0.5"), netip.MustParseAddr("203.0.113.7"), netip.MustParseAddr("2001:db8::1")}
	if got := reachableAddresses(found); !slices.Equal(got, want) {
		t.Errorf("%v", got)
	}
}

func TestTrustOfOwnAddresses(t *testing.T) {
	own := []netip.Addr{netip.MustParseAddr("203.0.113.7"), netip.MustParseAddr("2001:db8::1")}
	if got := fail2banTrust(own); !strings.HasSuffix(got, "[DEFAULT]\nignoreip = 127.0.0.0/8 ::1 203.0.113.7 2001:db8::1\n") {
		t.Errorf("%q", got)
	}
	if got := crowdsecTrust(own); !strings.HasSuffix(got, "    - \"::1\"\n    - \"203.0.113.7\"\n    - \"2001:db8::1\"\n") {
		t.Errorf("%q", got)
	}
}

func TestOwnAddressesArePlain(t *testing.T) {
	if got, err := parseOwnAddresses([]byte(`["203.0.113.7","2001:db8::1"]`)); err != nil || len(got) != 2 {
		t.Error(got, err)
	}
	for _, bad := range []string{`["fe80::1%eth0"]`, `["203.0.113.7","2001:db8::1%\nIPAddressAllow=any"]`, `[""]`, `["203.0.113.0/24"]`, `{}`, ``} {
		if got, err := parseOwnAddresses([]byte(bad)); err == nil {
			t.Errorf("%s was accepted: %v", bad, got)
		}
	}
}
