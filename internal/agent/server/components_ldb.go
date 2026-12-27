package server

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"os/user"
	"slices"
	"strconv"
	"strings"
	"text/template"
	"time"

	"bulwarkcp/internal/agent/exec"
	"bulwarkcp/internal/agent/fsx"
	"bulwarkcp/internal/lazyre"
	"bulwarkcp/internal/phpver"
)

const (
	ldbConfig = "/etc/bulwarkcp/ldb/config.php"
	ldbSecret = "/etc/bulwarkcp/ldb/sso_secret" //nolint:gosec // a path
)

// installLDB makes sure there is a PHP to run LDB with, then takes the same steps as "setup --ldb".
func (a *Agent) installLDB(ctx context.Context) error {
	if !exists(ldbCode + "/public/index.php") {
		return errors.New("LDB is not part of this installation: its files are missing in " + ldbCode)
	}
	if err := a.installApt(ctx, "php"+phpForLDB(phpVersions(), time.Now())); err != nil {
		return err
	}
	// In a unit of its own, as after a package installation: the agent's sandbox is too narrow for a part of the setup.
	unlock, err := a.locks.lock(ctx, nginxLock) // setup itself takes the lock file
	if err != nil {
		return err
	}
	defer unlock()
	if _, err := exec.HostToEnd(ctx, exec.SetupUnit, exec.Cmd{Bin: exec.Self, Args: []string{"setup", "--ldb"}, Log: logLines(ctx)}); err != nil {
		return err
	}
	return configureLDB()
}

// phpForLDB picks the newest installed version that gets security fixes, else the newest there is.
func phpForLDB(installed []string, now time.Time) string {
	supported := phpver.Supported(now)
	for _, v := range supported {
		if slices.Contains(installed, v) {
			return v
		}
	}
	if len(supported) == 0 { // a very old BulwarkCP
		return phpver.All[0].Name
	}
	return supported[0]
}

// configureLDB keeps an existing secret, because the API uses the same one. Both files are written together or not at all.
func configureLDB() (err error) {
	secret, err := os.ReadFile(ldbSecret)
	if errors.Is(err, fs.ErrNotExist) {
		random := make([]byte, 32)
		_, _ = rand.Read(random) // never fails
		secret, err = []byte(hex.EncodeToString(random)+"\n"), nil
	}
	if err != nil {
		return err
	}
	config, err := renderLDBConfig(strings.TrimSpace(string(secret)))
	if err != nil {
		return err
	}
	ldbGroup, err := groupID(ldbUser)
	if err != nil {
		return err
	}
	panelGroup, err := groupID(panelUser)
	if err != nil {
		return err
	}
	var tx fsx.Txn
	defer func() { err = errors.Join(err, tx.Rollback()) }()
	if _, err := tx.Write(ldbSecret, secret, 0o640, panelGroup); err != nil {
		return err
	}
	if _, err := tx.Write(ldbConfig, []byte(config), 0o640, ldbGroup); err != nil {
		return err
	}
	tx.Commit()
	return nil
}

func groupID(name string) (int, error) {
	g, err := user.LookupGroup(name)
	if err != nil {
		return 0, err
	}
	return strconv.Atoi(g.Gid)
}

var secretPattern = lazyre.New(`\A[0-9a-f]{64}\z`)

// Used tokens are remembered on disk, because PHP stops when nobody uses LDB and its temporary folder goes with it.
var ldbConfigFile = template.Must(template.New("ldb").Parse(`<?php
// Managed by BulwarkCP; changes are overwritten.
return [
    'servers' => [
        ['id' => 'mariadb', 'label' => 'MariaDB', 'driver' => 'mysql', 'host' => '127.0.0.1', 'port' => 3306],
        ['id' => 'postgresql', 'label' => 'PostgreSQL', 'driver' => 'pgsql', 'host' => '127.0.0.1', 'port' => 5432],
    ],
    'only_presets' => true,
    'sso_secret' => '{{.}}',
    'sso_ttl' => 60,
    'sso_nonce_dir' => '/var/lib/bulwarkcp-ldb/nonces',
    'rate_limit_dir' => '/var/lib/bulwarkcp-ldb/limits',
    'run_registry_dir' => '/var/lib/bulwarkcp-ldb/queries',
    'upload_max' => 256 * 1024 * 1024,
];
`))

func renderLDBConfig(secret string) (string, error) {
	if !secretPattern.MatchString(secret) {
		return "", fmt.Errorf("%s does not hold 64 hexadecimal digits; delete it to get a new secret", ldbSecret)
	}
	var out bytes.Buffer
	err := ldbConfigFile.Execute(&out, secret)
	return out.String(), err
}
