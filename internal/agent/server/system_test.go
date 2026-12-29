package server

import (
	"crypto/sha1"
	"crypto/sha256"
	"encoding/binary"
	"fmt"
	"maps"
	"slices"
	"strings"
	"testing"
	"time"

	"bulwarkcp/internal/agent/fsx"
	"bulwarkcp/internal/agent/ops"
	"bulwarkcp/internal/distro"
)

// fingerprints of the primary keys, as published by the projects (sources in components.go).
var fingerprints = map[string][]string{
	"docker.gpg":      {"9DC858229FC7DD38854AE2D88D81803C0EBFCD88"},
	"crowdsec.gpg":    {"6A89E3C2303A901A889971D3376ED5326E93CD0C"},
	"sury-php.gpg":    {"15058500A0235D97F5D10063B188E2B695BD4743"},
	"frankenphp.gpg":  {"71531E1582BE72B3E0479B8BC290E47D98B7D254"},
	"rclone.gpg":      {"FBF737ECE9F8AB18604BD2AC93935E02FF3B54FA"},
	"claude-code.gpg": {"31DDDE24DDFAB679F42D7BD2BAA929FF1A7ECACE"},
	"wp-cli.gpg":      {"63AF7AA15067C05616FDDD88A3A2E8F226F0BC06"},
	"node.gpg": {
		"5BE8A3F6C8A5C01D106C0AD820B1A390B168D356", "DD792F5973C6DE52C432CBDAC77ABFA00DDBF2B7", "F97B429D4DB00B9643F6A4C645D265CD0412B8B5",
		"890C08DB8579162FEE0DF9DB8BEAB4DFCF555EF4", "C82FA3AE1CBEDC6BE46B9360C43CEC45C17AB93C", "108F52B48DB57BB0CC439B2997B01419BD92F80A",
		"655F3B5C1FB3FA8D1A0CA6BDE4A7D232B936D2FD", "A363A499291CBBC940DD62E41F10027AF002F8B0",
		"CC68F5A3106FF448322E48ED27F5E38D5B0A215F", // retired, signed the last Node.js 20
	},
}

func TestPinnedKeys(t *testing.T) {
	for file, want := range fingerprints {
		if got := primaryKeys(t, pinnedKey(file)); !slices.Equal(got, want) {
			t.Errorf("%s holds %v, want %v", file, got, want)
		}
	}
	pem := strings.Join(strings.Fields(strings.NewReplacer("BEGIN PUBLIC KEY", "BEGINPUBLICKEY", "END PUBLIC KEY", "ENDPUBLICKEY").Replace(string(pinnedKey("composer.pem")))), "")
	if got := fmt.Sprintf("%X", sha256.Sum256([]byte(pem))); got != "57815BA27E54DC317ECC7CC5573090D087719BA68F3BB7234E5D42D084A14642" {
		t.Errorf("composer.pem has the fingerprint %s", got)
	}
}

// primaryKeys walks the OpenPGP packets (RFC 9580, section 4.2) and returns the v4 fingerprints of the primary keys.
func primaryKeys(t *testing.T, data []byte) (found []string) {
	t.Helper()
	for len(data) > 0 {
		tag, head, size := int(data[0]&0x3f), 0, 0
		switch old := data[0]&0x40 == 0; {
		case old && data[0]&3 == 0:
			tag, head, size = tag>>2, 2, int(data[1])
		case old && data[0]&3 == 1:
			tag, head, size = tag>>2, 3, int(binary.BigEndian.Uint16(data[1:]))
		case !old && data[1] < 192:
			head, size = 2, int(data[1])
		case !old && data[1] < 224:
			head, size = 3, (int(data[1])-192)<<8+int(data[2])+192
		default:
			t.Fatal("unsupported packet length")
		}
		if tag == 6 {
			body := data[head : head+size]
			sum := sha1.Sum(append([]byte{0x99, byte(size >> 8), byte(size)}, body...))
			found = append(found, fmt.Sprintf("%X", sum))
		}
		data = data[head+size:]
	}
	return found
}

func TestComposerSignatureIsRequired(t *testing.T) {
	for _, signature := range []string{`{}`, `{"sha384":""}`, `{"sha384":"AAAA"}`, `x`} {
		if verifyComposer([]byte("phar"), []byte(signature)) == nil {
			t.Errorf("%s was accepted", signature)
		}
	}
}

func TestNodeArchive(t *testing.T) {
	sum := strings.Repeat("a", 64)
	list := []byte(sum + "  node-v22.1.2-linux-arm64.tar.gz\n" + sum + "  node-v22.1.2-linux-x64.tar.gz\n" + sum + "  node-v22.1.2-linux-x64.tar.xz\n")
	version, file, got, err := nodeArchive(list, "22", "x64")
	if err != nil || version != "v22.1.2" || file != "node-v22.1.2-linux-x64.tar.gz" || got != sum {
		t.Error(version, file, got, err)
	}
	if _, _, _, err := nodeArchive(list, "24", "x64"); err == nil {
		t.Error("the list of another release was accepted")
	}
}

func TestParseSimulation(t *testing.T) {
	got := parseSimulation(`Reading package lists...
Inst curl [8.5.0-2] (8.5.0-3 Ubuntu:24.04/noble-updates, Ubuntu:24.04/noble-security [amd64]) []
Inst linux-image-6.8 (6.8.0-1 Ubuntu:24.04/noble-updates [amd64])
Conf curl (8.5.0-3 Ubuntu:24.04/noble-updates [amd64])
`)
	want := []ops.Package{{Name: "curl", Current: "8.5.0-2", Candidate: "8.5.0-3", Security: true}, {Name: "linux-image-6.8", Candidate: "6.8.0-1"}}
	if !slices.Equal(got, want) {
		t.Errorf("%+v", got)
	}
}

func TestManagedVersions(t *testing.T) {
	got := managedVersions(` docker-ce | 5:29.10.2-1~noble | https://download.docker.com/linux/ubuntu noble/stable amd64 Packages
php8.4-cli | 8.4.29-1 | https://packages.sury.org/php noble/main amd64 Packages
  crowdsec |      1.8.3 | https://packagecloud.io/crowdsec/crowdsec/any any/main amd64 Packages
      curl | 8.5.0-2 | http://archive.ubuntu.com/ubuntu noble-updates/main amd64 Packages
frankenphp | 1.14.3 | https://pkg.henderkes.com/api/packages/85/debian php-zts/main amd64 Packages
      evil | 1 | https://download.docker.com.example/linux/ubuntu noble/stable amd64 Packages
      evil | 2 | https://packages.sury.org/phpx noble/main amd64 Packages
`)
	want := map[string]bool{"docker-ce 5:29.10.2-1~noble": true, "php8.4-cli 8.4.29-1": true, "crowdsec 1.8.3": true, "frankenphp 1.14.3": true}
	if !maps.Equal(got, want) {
		t.Errorf("%v", got)
	}
}

func TestParseUnits(t *testing.T) {
	got := parseUnits("Id=nginx.service\nLoadState=loaded\nActiveState=active\nSubState=running\nMemoryCurrent=42\n\n" +
		"Id=docker.service\nLoadState=not-found\nActiveState=inactive\nSubState=dead\nMemoryCurrent=[not set]\n")
	want := []ops.ServiceState{{Name: "nginx", Active: "active", Sub: "running", Installed: true, Memory: 42}, {Name: "docker", Active: "inactive", Sub: "dead"}}
	if !slices.Equal(got, want) {
		t.Errorf("%+v", got)
	}
	if len(parseUnits("")) != 0 {
		t.Error("units out of nothing")
	}
}

func TestPHPComponent(t *testing.T) {
	noble := distro.Release{ID: "ubuntu", Version: "24.04", Codename: "noble"}
	if c := phpComponent("8.3", noble); c.repo != nil || !slices.Contains(c.packages, "php8.3-opcache") {
		t.Errorf("%+v", c)
	}
	resolute := distro.Release{ID: "ubuntu", Version: "26.04", Codename: "resolute"}
	if own, extra := phpComponent("8.5", resolute), phpComponent("8.4", resolute); own.repo != nil || extra.repo == nil || extra.repo.Suite != "resolute" {
		t.Errorf("%+v, %+v", own, extra)
	}
	if c := phpComponent("8.5", noble); c.repo == nil || c.repo.Preferences == "" || slices.Contains(c.packages, "php8.5-opcache") {
		t.Errorf("%+v", c)
	}
}

// A repository of somebody else must not be able to replace packages of the system.
func TestForeignRepositoriesAreLimited(t *testing.T) {
	noble := map[string]string{"ID": "ubuntu", "VERSION_ID": "24.04", "VERSION_CODENAME": "noble"}
	for _, name := range []string{"docker", "crowdsec", "php8.4", "frankenphp" + frankenVersion} {
		c, err := aptComponentFor(name, noble)
		if err != nil {
			t.Fatal(err)
		}
		if c.repo == nil || !strings.Contains(c.repo.Preferences, "Package: *\nPin: ") || !strings.HasSuffix(c.repo.Preferences, "Pin-Priority: -1\n") {
			t.Errorf("%s may bring any package", name)
		}
	}
}

func TestSSHCannotBeStopped(t *testing.T) {
	if _, err := (&Agent{}).ServiceControl(t.Context(), ops.ServiceControlIn{Service: "ssh", Action: "stop"}); err == nil {
		t.Error("ssh was stopped")
	}
}

func TestExpiredKeyIsExplained(t *testing.T) {
	line := "W: GPG error: https://packages.sury.org/php noble InRelease: The following signatures were invalid: EXPKEYSIG B188E2B695BD4743 DEB.SURY.ORG"
	if m := expiredSource.FindStringSubmatch(line); m == nil || m[1] != "https://packages.sury.org/php" {
		t.Error(m)
	}
	repo := aptRepo{Name: "sury-php", KeyExpires: time.Now().Add(-time.Hour)}
	if err := writeRepo(&fsx.Txn{}, repo); err == nil || !strings.Contains(err.Error(), "expired") {
		t.Error(err)
	}
}

func TestLDBConfig(t *testing.T) {
	secret := strings.Repeat("ab", 32)
	config, err := renderLDBConfig(secret)
	if err != nil || !strings.Contains(config, "'sso_secret' => '"+secret+"'") || !strings.Contains(config, "'only_presets' => true") {
		t.Error(config, err)
	}
	for _, bad := range []string{"", "short", secret + "'", strings.Repeat("zz", 32), secret + "\n"} {
		if _, err := renderLDBConfig(bad); err == nil {
			t.Errorf("%q was accepted", bad)
		}
	}
}

func TestPHPForLDB(t *testing.T) {
	now := time.Date(2026, time.December, 24, 0, 0, 0, 0, time.UTC)
	for want, installed := range map[string][]string{"8.6": {"7.4", "8.1"}, "8.4": {"8.3", "8.4"}, "8.3": {"8.3", "7.4"}} {
		if got := phpForLDB(installed, now); got != want {
			t.Errorf("%v: %s, want %s", installed, got, want)
		}
	}
}
