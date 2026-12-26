# Contracts between the parts

## Names and paths
| What | Value |
|---|---|
| Panel user, group | `bulwarkcp` |
| Agent socket | `/run/bulwarkcp/agent.sock` (0600, `bulwarkcp`), folder 0750 root:`bulwarkcp`, which stays while the agent restarts |
| Packs | `/usr/lib/bulwarkcp/packs/<name>/`, socket `/run/bulwarkcp/pack-<name>.sock` (0600, `bulwarkcp`), units `bulwarkcp-pack-<name>.socket` and `@.service`, `/etc/bulwarkcp/packs/<name>.json` (address of an own server, 0600), `/var/lib/bulwarkcp-packs/<name>/installed.deb` (the way back, folder 0700) |
| Panel state | `/var/lib/bulwarkcp/` (`panel.db`, `acme-challenge/`, 0750 `bulwarkcp`; nginx gets read access to `acme-challenge/` by ACL) |
| Root-owned state | `/etc/bulwarkcp/` (0755 root): `nginx/sites/<site>.conf`, `nginx/panel.conf`, `certs/<name>/{fullchain.pem,key.pem}` (0600), `php/<site>.conf`, `env/<site>.env` (0600), `firewall/rules.nft`, `sites/<site>.json` (last applied input, 0600), `ssh/keys/s_<site>`, `ssh/deploy/<site>` (deploy key, 0600), `ssh/hosts/<site>` (host keys its deploys met first, 0600) |
| Git fetch | A transient unit with its own throwaway user, which alone can read the deploy key. It hands the files as a stream to a helper that runs as the site user, so site code never runs near the key |
| Audit log of the agent | `/var/log/bulwarkcp/audit.log` |
| Binaries | `/usr/lib/bulwarkcp/bulwarkcp-{api,worker,agent}`, CLI `/usr/bin/bulwarkcp` |
| LDB | `/usr/share/bulwarkcp/ldb`, config `/etc/bulwarkcp/ldb/config.php` (0640 root:`bulwarkcp-ldb`), user `bulwarkcp-ldb`, unit `bulwarkcp-ldb.service`, shared SSO secret `/etc/bulwarkcp/ldb/sso_secret` (0640 root:`bulwarkcp`) |
| Panel update | `/var/lib/bulwarkcp-update/` (0755 root): `plan.json` while one runs, `result.json` of the last one, `bulwarkcp` (the updater), `bulwarkcp_<version>.deb` (the way back). Plan and result are 0640 root:`bulwarkcp` |
| Runtimes | `/opt/bulwarkcp/runtimes/node/<major>/bin/node` |

## Site `<site>`
- User and group `s_<site>`, home `/srv/sites/<site>` (root:root 0755), shell `/usr/sbin/nologin`.
- `/srv/sites/<site>/app` (`s_<site>` 0750), `logs` (root:`s_<site>` 0750), `tmp` (`s_<site>` 0700), `home` (`s_<site>` 0700, for scheduled commands and builds; the website can't write to it), `backups` (`s_<site>` 0700),
  `.bulwarkcp` (root 0755). Document root: `app/<docroot>`. Git-deployed sites: `app/releases/<id>`, `app/shared`, `app/current` → release,
  docroot `current/public`.
- Units: `bulwarkcp-site-<site>.service` (own PHP-FPM master or app process), `bulwarkcp-site-<site>-memcached.service`,
  `bulwarkcp-site-<site>-redis.service`, `bulwarkcp-cron-<site>-<id>.{service,timer}`, all in `bulwarkcp-site-<site>.slice`-style
  slice `bulwarkcpsite-<site>.slice`, which carries the limits. Runtime folder `/run/bulwarkcp-site/<site>/` (sockets `php.sock`, `memcached.sock`, `redis.sock`).
- PHP runs as one FPM master per site, started as the site user, not as pools of a shared root master: own OPcache, own cgroup, no root process.
- nginx reads static files through an ACL for its user on the document root, with `disable_symlinks if_not_owner`.
- Trash: `/srv/sites/.trash/<trash_id>-<site>/`.

## Stack `<stack>`
User `c_<stack>` with subuid/subgid range and lingering, home `/srv/stacks/<stack>` (0750), `compose.yaml` and `.env` inside, rootless Docker
socket `/run/user/<uid>/docker.sock`.
- User numbers come from a counter (`/etc/bulwarkcp/stack-uid`, 70000 to 99999) and are never used twice; the sub-ID range follows from the number.
- Containers can write to the home folder through mounts, so nothing on the server may run or trust what lies there: Docker's CLI and the user's
  service manager get their configuration from folders that only root can write. Paths of a project must not lie inside one another.

## Agent code
- Methods sit on `*Agent` in `internal/agent/server`, one file per area. Shared helpers: `progress`, `logLines`, `a.locks.lock("site:"+name)`.
- Processes: `exec.Run` (sandboxed, no network), `exec.Run` with `User` (as a site), `exec.Host` (outside the sandbox: network, nft, nginx -t;
  a cancellation stops the whole unit), `exec.HostToEnd` (apt, dpkg: never stopped, outlives the agent). Every local user can read the arguments
  and environment of a unit, so secrets go through stdin.
  New binaries are added to the list in `internal/agent/exec`.
- Root-owned files: `fsx.Txn`. Errors with a code: `proto.Errorf("not_found" | "conflict" | "invalid" | "failed" | "denied", …)`.
- Local sockets work in the sandbox (systemd, MariaDB, PostgreSQL), IP does not.

## Units of the panel
`bulwarkcp-agent.service` (root, `PrivateNetwork=yes`, `RestrictAddressFamilies=AF_UNIX`), `bulwarkcp-api.service` (127.0.0.1:8443, held by
`bulwarkcp-api.socket`, which never starts the service, see ADR 8),
`bulwarkcp-worker.service`, `bulwarkcp-ldb.service` (PHP-FPM socket), nginx on 127.0.0.1:844 for LDB.

## Package and setup
- `packaging/nfpm.yaml` builds the `.deb`; `packaging/scripts/postinstall` creates the user and `/etc/bulwarkcp/panel.key` (32 random bytes in base64, 0600 root,
  reaches the API and the worker as systemd credential `panel-key`), then runs `bulwarkcp-agent setup`. The package depends only on systemd 255 or newer, nginx, nftables, the OpenSSH server, ACL, CA certificates, Git, logrotate, curl and gpgv.
- `bulwarkcp setup` asks what else to install and calls `component.install` for it. Nothing optional is installed without that answer, except
  fail2ban on a new server (ADR 014).
- LDB's SSO presets are named after the engines: `mariadb` and `postgresql`. Tokens need `database`, because site users can't open `postgres`.
- LDB's files come from `bin/fetch-ldb` (committed state of `../vc_ldb`, read only) and are inert until component `ldb` is installed.
- API and worker wake each other through `/run/bulwarkcp-{api,worker}/wake.sock`; nginx reaches the API through `/run/bulwarkcp-api/api.sock`, and
  the SSH login of the sites through `/run/bulwarkcp-api/ssh.sock` (ADR 022).

## Panel update
- `packaging/repo/build` makes the signed apt repository (`stable`, `beta`). `Bulwarkcp-Rollout` (percent) and `Bulwarkcp-Security` (`yes`) are
  fields in its package index, so a stage changes without a new package. The index ends after 14 days: sign it again every week, also
  without a new version. The agent refuses one that is past its end or belongs to another suite, and previews (`~`) in `stable`.
- `install.sh` pins the repository: only the package `bulwarkcp`, below the installed version, so `apt upgrade` leaves the panel alone, and no
  other source may supply it. The update reads only this repository, compares the package with the checksum in the signed index and
  installs that file.
- `panel.update` writes the plan and starts `bulwarkcp-update.service`, which runs a copy of the old `bulwarkcp`. Steps: `prepare`,
  `install`, `rollback`, `report`. After an interruption the unit goes on with the step in the plan, also at the next start of the server.
