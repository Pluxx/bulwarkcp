package server

import (
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/md5" //nolint:gosec // the format of dpkg, not a security check
	"crypto/rand"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/hex"
	"encoding/pem"
	"errors"
	"flag"
	"fmt"
	"io/fs"
	"math/big"
	"os"
	"os/user"
	"slices"
	"strings"
	"time"

	"bulwarkcp/internal/agent/exec"
	"bulwarkcp/internal/agent/fsx"
	"bulwarkcp/internal/agent/ops"
	"bulwarkcp/internal/render"
	"bulwarkcp/internal/sshlogin"
)

const (
	panelUser = "bulwarkcp"
	panelHome = "/var/lib/bulwarkcp"
	webGroup  = "bulwarkcp-web" // may use the panel's socket: nginx and the API
	ldbUser   = "bulwarkcp-ldb"
	ldbCode   = "/usr/share/bulwarkcp/ldb"
)

func init() {
	Helpers["setup"] = func(args []string) error {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Minute)
		defer cancel()
		return setup(ctx, args)
	}
	Helpers["setup-acme"] = setupACME
}

// setup prepares the server. The package runs it after each installation and upgrade, so it must be repeatable.
func setup(ctx context.Context, args []string) error {
	flags := flag.NewFlagSet("setup", flag.ContinueOnError)
	addLDB := flags.Bool("ldb", false, "set up LDB, the database tool")
	dropLDB := flags.Bool("no-ldb", false, "remove LDB from nginx and systemd")
	if err := flags.Parse(args); err != nil {
		return err
	}
	if *addLDB && *dropLDB || flags.NArg() > 0 {
		return errors.New("usage: setup [--ldb | --no-ldb]")
	}
	if os.Geteuid() != 0 {
		return errors.New("setup needs root")
	}
	if err := setupFirewallBoot(ctx); err != nil { // before anything that depends on other programs
		return fmt.Errorf("firewall: %w", err)
	}
	server, err := nginxServer(ctx)
	if err != nil {
		return fmt.Errorf("nginx: %w", err)
	}
	ldb := (*addLDB || exists(render.LDBVhost)) && !*dropLDB
	for _, step := range []struct {
		name string
		run  func() error
	}{
		{"folders", setupFolders},
		{"groups", func() error { return setupGroups(ctx, server) }},
		{"account for SSH", func() error { return setupShellAccount(ctx) }},
		{"ACME folder", func() error { return prepareACME(ctx, server) }},
		{"placeholder certificate", placeholderCertificate},
		{"nginx", func() error { return setupNginx(ctx, server, ldb, *addLDB) }},
		{"ssh folders of workspaces", closeKeyLinks},
		{"rules for local ports", func() error { return setupLocalPorts(ctx) }},
		{"CrowdSec", func() error { return setupCrowdSec(ctx) }},
		{"fail2ban", func() error { return setupFail2ban(ctx) }},
		{"packs", func() error { setupPacks(ctx); return nil }},
		{"SFTP", func() error { return setupSSH(ctx) }},
		{"way back for SSH", func() error { return setupSSHRevert(ctx) }},
		{"kernel defaults", setupKernelDefaults},
		{"room for connections", func() error { return setupConnections(ctx) }},
		{"kernel modules", func() error { return setupKernelModules(ctx) }},
		{"huge memory pages", func() error { return setupHugePages(ctx) }},
	} {
		if err := step.run(); err != nil {
			return fmt.Errorf("%s: %w", step.name, err)
		}
	}
	return nil
}

func setupFolders() error {
	for _, dir := range []struct {
		path string
		mode fs.FileMode
	}{
		{configDir, 0o755}, {configDir + "/nginx", 0o755}, {configDir + "/nginx/sites", 0o700}, {configDir + "/nginx/auth", 0o755},
		{configDir + "/nginx/pages", 0o755}, {configDir + "/nginx/placeholder", 0o700}, {configDir + "/certs", 0o700},
		{configDir + "/env", 0o700}, {configDir + "/firewall", 0o755}, {configDir + "/sites", 0o700},
		{sshDir, 0o755}, {sshDir + "/keys", 0o755}, {configDir + "/ldb", 0o755}, {render.NftablesDropInDir, 0o755},
		{configDir + "/php", 0o711}, {render.FrankenDir, 0o711}, // sites can look into them, but not list the others
		{"/srv/sites", 0o755}, {strings.TrimSuffix(trashDir, "/"), 0o700},
	} {
		if err := os.MkdirAll(dir.path, dir.mode); err != nil {
			return err
		}
		if err := setOwner(dir.path, dir.mode, 0, 0); err != nil {
			return err
		}
	}
	return nil
}

func setupGroups(ctx context.Context, server render.Server) error {
	for _, group := range []string{sftpGroup, webGroup} {
		if _, err := exec.Run(ctx, exec.Cmd{Bin: exec.Groupadd, Args: []string{"--system", "--force", group}}); err != nil {
			return err
		}
	}
	member, err := inGroup(server.User, webGroup)
	if err != nil || member {
		return err
	}
	// New workers pick the group up with the next reload.
	_, err = exec.Run(ctx, exec.Cmd{Bin: exec.Usermod, Args: []string{"--append", "--groups", webGroup, server.User}})
	return err
}

func inGroup(username, group string) (bool, error) {
	u, err := user.Lookup(username)
	if err != nil {
		return false, err
	}
	g, err := user.LookupGroup(group)
	if err != nil {
		return false, err
	}
	ids, err := u.GroupIds()
	return slices.Contains(ids, g.Gid), err
}

// prepareACME works as the panel's user, who owns the folder and could place links in it.
func prepareACME(ctx context.Context, server render.Server) error {
	id, err := panelIdentity()
	if err != nil {
		return err
	}
	if err := ensureFolder(panelHome, 0o750, id.uid, id.gid); err != nil {
		return err
	}
	_, err = exec.Run(ctx, exec.Cmd{Bin: exec.Self, Args: []string{"setup-acme", server.User}, User: panelUser})
	return err
}

func setupACME(args []string) error {
	if len(args) != 1 || os.Geteuid() == 0 {
		return errors.New("setup-acme runs as the panel's user with the name of nginx's user")
	}
	web, err := user.Lookup(args[0])
	if err != nil {
		return err
	}
	dir := panelHome + "/acme-challenge"
	if err := os.Mkdir(dir, 0o750); err != nil && !errors.Is(err, fs.ErrExist) {
		return err
	}
	who := "u:" + web.Uid + ":"
	_, err1 := setfacl(context.Background(), "--modify", who+"x", panelHome)
	_, err2 := setfacl(context.Background(), "--modify", who+"rx,d:"+who+"r", dir)
	return errors.Join(err1, err2)
}

// placeholderCertificate is what unknown hosts see before nginx hangs up.
func placeholderCertificate() error {
	dir := configDir + "/nginx/placeholder"
	if exists(dir+"/fullchain.pem") && exists(dir+"/key.pem") {
		return nil
	}
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		return err
	}
	template := &x509.Certificate{
		SerialNumber: big.NewInt(time.Now().UnixNano()), Subject: pkix.Name{CommonName: "invalid"}, DNSNames: []string{"invalid"},
		NotBefore: time.Now().Add(-time.Hour), NotAfter: time.Now().AddDate(30, 0, 0),
	}
	cert, err := x509.CreateCertificate(rand.Reader, template, template, &key.PublicKey, key)
	if err != nil {
		return err
	}
	der, err := x509.MarshalPKCS8PrivateKey(key)
	if err != nil {
		return err
	}
	return errors.Join(
		fsx.WriteFile(dir+"/key.pem", pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: der}), 0o600, 0),
		fsx.WriteFile(dir+"/fullchain.pem", pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: cert}), 0o600, 0),
	)
}

// setupNginx leaves LDB off after an update if the panel switched it off, unless openLDB asks for it.
func setupNginx(ctx context.Context, server render.Server, ldb, openLDB bool) (err error) {
	unlock, err := lockNginxFile(ctx)
	if err != nil {
		return err
	}
	defer unlock()
	units, err := unitStates(ctx, render.LDBSocket)
	if err != nil {
		return err
	}
	if socket := units[render.LDBSocket]; !socket.loaded || socket.enabled {
		openLDB = true
	}
	files, err := render.SetupFiles(server)
	if err != nil {
		return err
	}
	if ldb {
		more, err := ldbFiles(ctx, server)
		if err != nil {
			return fmt.Errorf("LDB: %w", err)
		}
		files = append(files, more...)
	}
	panel, err := panelState()
	if err != nil {
		return err
	}
	unnamed, err := render.DefaultTLS(panel)
	if err != nil {
		return err
	}
	files = append(files, unnamed)
	if panel.Hostname != "" {
		file, err := render.Panel(ops.PanelExposeIn{Hostname: panel.Hostname, Certificate: panel.Certificate, AllowIPs: panel.AllowIPs}, server, ldb)
		if err != nil {
			return err
		}
		files = append(files, file)
	}
	var tx fsx.Txn
	vhosts := &fsx.Txn{}
	listened := ldbListen()
	restoreDefault := func() error { return nil }
	defer func() {
		if err != nil {
			err = errors.Join(err, vhosts.Rollback(), tx.Rollback(), restoreDefault(), systemctl(ctx, "daemon-reload"))
		}
	}()
	if !ldb {
		if err := removeLDB(ctx, &tx); err != nil {
			return err
		}
	}
	if err := writeRendered(&tx, files...); err != nil {
		return err
	}
	if restoreDefault, err = removeDefaultSite(ctx, &tx); err != nil {
		return err
	}
	if err := systemctl(ctx, "daemon-reload"); err != nil {
		return err
	}
	if ldb && openLDB {
		if err := startLDB(ctx); err != nil {
			return err
		}
	}
	if vhosts, err = refreshVhosts(ctx, server); err != nil {
		return err
	}
	if err := activateNginx(ctx, listened != ldbListen() && panel.Hostname != ""); err != nil {
		return err
	}
	if err := nginxListens(ctx); err != nil {
		return err
	}
	tx.Commit()
	vhosts.Commit()
	return nil
}

func ldbFiles(ctx context.Context, server render.Server) ([]render.File, error) {
	if !exists(ldbCode + "/public/index.php") {
		return nil, errors.New("its files are missing in " + ldbCode)
	}
	versions := phpVersions()
	if len(versions) == 0 {
		return nil, errors.New("PHP is not installed")
	}
	if _, err := user.Lookup(ldbUser); errors.As(err, new(user.UnknownUserError)) {
		_, err := exec.Run(ctx, exec.Cmd{Bin: exec.Useradd, Args: []string{
			"--system", "--user-group", "--no-create-home", "--home-dir", "/var/lib/bulwarkcp-ldb", "--shell", "/usr/sbin/nologin", ldbUser,
		}})
		if err != nil {
			return nil, err
		}
	}
	version := phpForLDB(versions, time.Now())
	if !slices.Contains(versions, version) {
		version = slices.Max(versions)
	}
	return render.LDBFiles(server, version)
}

// startLDB opens only the socket; PHP starts with the first visit.
func startLDB(ctx context.Context) error {
	if err := systemctl(ctx, "stop", render.LDBService); err != nil { // a new config counts from the next start
		return err
	}
	return errors.Join(systemctl(ctx, "enable", "--now", render.LDBSocket), systemctl(ctx, "enable", "--now", render.IdleTimer))
}

func removeLDB(ctx context.Context, tx *fsx.Txn) error {
	if exists(render.UnitDir + render.LDBSocket) {
		if err := systemctl(ctx, "disable", "--now", render.LDBSocket); err != nil {
			return err
		}
		if err := systemctl(ctx, "stop", render.LDBService); err != nil {
			return err
		}
	}
	for _, path := range render.LDBPaths {
		if _, err := tx.Remove(path); err != nil {
			return err
		}
	}
	return nil
}

// removeDefaultSite deletes the welcome page of the nginx package, which claims port 80, unless somebody changed it.
func removeDefaultSite(ctx context.Context, tx *fsx.Txn) (restore func() error, err error) {
	restore = func() error { return nil }
	const link, target, single = "/etc/nginx/sites-enabled/default", "/etc/nginx/sites-available/default", "/etc/nginx/conf.d/default.conf"
	if to, err := os.Readlink(link); err == nil && to == target {
		if ok, err := unmodified(ctx, target); err != nil || !ok {
			fmt.Println("Kept the changed default site of nginx:", target)
			return restore, err
		}
		if err := os.Remove(link); err != nil {
			return restore, err
		}
		return func() error { return os.Symlink(target, link) }, nil
	}
	if exists(single) {
		if ok, err := unmodified(ctx, single); err != nil || !ok {
			fmt.Println("Kept the changed default site of nginx:", single)
			return restore, err
		}
		_, err = tx.Remove(single)
	}
	return restore, err
}

// unmodified compares a config file with the checksum its package recorded.
func unmodified(ctx context.Context, path string) (bool, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return false, err
	}
	list, err := exec.Run(ctx, exec.Cmd{
		Bin: exec.DpkgQuery, Args: []string{"--show", "--showformat=${Conffiles}\n", "nginx", "nginx-common"}, OKExit: map[int]bool{1: true},
	})
	sum := md5.Sum(data) //nolint:gosec // see the import
	return strings.Contains(list, " "+path+" "+hex.EncodeToString(sum[:])), err
}

// writeRendered writes files that belong to root alone. The caller ends tx.
func writeRendered(tx *fsx.Txn, files ...render.File) error {
	for _, f := range files {
		if _, err := tx.Write(f.Path, []byte(f.Content), f.Mode, 0); err != nil {
			return err
		}
	}
	return nil
}

// nginxListens catches what "nginx -t" can't see: another program on port 80 or 443.
func nginxListens(ctx context.Context) error {
	for range 25 {
		_, http := listener(80)
		_, https := listener(443)
		if http && https {
			return nil
		}
		if err := sleep(ctx, startPoll); err != nil {
			return err
		}
	}
	return errors.New("nginx does not listen on port 80 and 443; is another web server running?")
}

func setupSSH(ctx context.Context) error {
	if !exists("/etc/ssh/sshd_config.d") {
		fmt.Println("OpenSSH is not installed; run setup again after installing it to get SFTP")
		return nil
	}
	_, accountErr := sshlogin.LookupAccount() // the rules must not hit an account of the same name that somebody else uses
	file, err := render.SSHD(accountErr == nil)
	if err != nil {
		return err
	}
	if err := ensureFolder("/run/sshd", 0o755, 0, 0); err != nil { // sshd -t needs it, also when sshd isn't running
		return err
	}
	var tx fsx.Txn
	changed, err := tx.Write(file.Path, []byte(file.Content), file.Mode, 0)
	if err != nil || !changed {
		return err
	}
	if _, err := exec.Run(ctx, exec.Cmd{Bin: exec.Sshd, Args: []string{"-t"}}); err != nil {
		return errors.Join(err, tx.Rollback())
	}
	tx.Commit()
	return systemctl(ctx, "try-reload-or-restart", "ssh.service")
}
