# Contracts between the parts

## Names and paths
| What | Value |
|---|---|
| Panel user, group | `bulwarkcp` |
| Agent socket | `/run/bulwarkcp/agent.sock` (0600, `bulwarkcp`), folder 0750 root:`bulwarkcp`, which stays while the agent restarts |
| Packs | `/usr/lib/bulwarkcp/packs/<name>/`, socket `/run/bulwarkcp/pack-<name>.sock` (0600, `bulwarkcp`), units `bulwarkcp-pack-<name>.socket` and `@.service`, `/etc/bulwarkcp/packs/<name>.json` (address of an own server, 0600), `/var/lib/bulwarkcp-packs/<name>/installed.deb` (the way back, folder 0700) |
| Panel state | `/var/lib/bulwarkcp/` (`panel.db`, `acme-challenge/`, 0750 `bulwarkcp`; nginx gets read access to `acme-challenge/` by ACL) |
| Root-owned state | `/etc/bulwarkcp/` (0755 root): `nginx/sites/<site>.conf`, `nginx/panel.conf`, `nginx/default-tls.conf` (certificate for visitors who name no host), `certs/<name>/{fullchain.pem,key.pem}` (0600), `php/<site>.conf`, `env/<site>.env` (0600), `firewall/rules.nft`, `sites/<site>.json` (last applied input, 0600), `ssh/keys/s_<site>`, `ssh/deploy/<site>` (deploy key, 0600), `ssh/hosts/<site>` (host keys its deploys met first, 0600) |
| Git fetch | A transient unit with its own throwaway user, which alone can read the deploy key. It hands the files as a stream to a helper that runs as the site user, so site code never runs near the key |
| SSH sign-in | `/etc/ssh/sshd_config.d/00-bulwarkcp.conf`; while a change waits: `/etc/bulwarkcp/ssh/login-pending.json` (the way back, 0600), and the last confirmed one as `login-confirmed.json`; timer `bulwarkcp-ssh-revert-<id>`, after a restart `bulwarkcp-ssh-revert.service` |
| SSH ports | `/etc/bulwarkcp/firewall/ssh-ports` (0644, one per line, with those of a waiting change); above 1023 also `/sys/fs/bpf/bulwarkcp-ssh-4` and `-6`, loaded by `bulwarkcp-agent ssh-guard` |
| Audit log of the agent | `/var/log/bulwarkcp/audit.log` |
| Binaries | `/usr/lib/bulwarkcp/bulwarkcp-{api,worker,agent}`, CLI `/usr/bin/bulwarkcp` |
| LDB | `/usr/share/bulwarkcp/ldb`, config `/etc/bulwarkcp/ldb/config.php` (0640 root:`bulwarkcp-ldb`), user `bulwarkcp-ldb`, unit `bulwarkcp-ldb.service`, shared SSO secret `/etc/bulwarkcp/ldb/sso_secret` (0640 root:`bulwarkcp`) |
| Panel update | `/var/lib/bulwarkcp-update/` (0755 root): `plan.json` while one runs, `result.json` of the last one, `bulwarkcp` (the updater), `bulwarkcp_<version>.deb` (the way back). Plan and result are 0640 root:`bulwarkcp` |
| Mail of sites | `/etc/bulwarkcp/mail/` (0700 root): `relay.json` (provider with password, 0600), `sites/<site>.json` (user number and domains). Counts for 24 hours in `/var/lib/private/bulwarkcp-mail/<site>/`. Command for sites: `/usr/lib/bulwarkcp/mail/sendmail` |
| Storage limits | `/etc/bulwarkcp/quota.json` with `bulwarkcp-quota.service`; on ext4 without quotas of its own also `aquota.bulwarkcp` at the top of the file system |
| Swap file | `/bulwarkcp.swap` (0600 root) with the unit `bulwarkcp.swap.swap`, never a line in `/etc/fstab` |
| Panel backup | `/var/lib/bulwarkcp-panel-backup/` holds a copy of the database, the key and `/etc/bulwarkcp` only while a backup runs. restic tag `panel`, in a repository of its own: folder `panel` below the address of the target (`validate.PanelRepository`) |
| Panel restore | `/var/lib/bulwarkcp-restore/` (0710 root:`bulwarkcp`): `plan.json` while database and key are exchanged, `result.json`, `new/`, `old/` and `db/` (the way back until the next restore) |
| Runtimes | `/opt/bulwarkcp/runtimes/node/<major>/bin/node` |

## Site `<site>`
- User and group `s_<site>`, home `/srv/sites/<site>` (root:root 0755), shell `/usr/sbin/nologin`.
- `/srv/sites/<site>/app` (`s_<site>` 0750), `logs` (root:`s_<site>` 0750), `tmp` (`s_<site>` 0700), `home` (`s_<site>` 0700, for scheduled commands and builds; the website can't write to it), `backups` (`s_<site>` 0700),
  `.bulwarkcp` (root 0755). Document root: `app/<docroot>`. Git-deployed sites: `app/releases/<id>`, `app/shared`, `app/current` → release,
  docroot `current/public`.
- Units: `bulwarkcp-site-<site>.service` (own PHP-FPM master or app process), `bulwarkcp-site-<site>-memcached.service`,
  `bulwarkcp-site-<site>-redis.service`, `bulwarkcp-site-<site>-mail.socket` with `-mail@.service` for each message, `bulwarkcp-cron-<site>-<id>.{service,timer}`, all in `bulwarkcp-site-<site>.slice`-style
  slice `bulwarkcpsite-<site>.slice`, which carries the limits. Runtime folder `/run/bulwarkcp-site/<site>/` (sockets `php.sock`, `memcached.sock`, `redis.sock`, `mail.sock`).
- PHP runs as one FPM master per site, started as the site user, not as pools of a shared root master: own OPcache, own cgroup, no root process.
- nginx reads static files through an ACL for its user on the document root, with `disable_symlinks if_not_owner`.
- Trash: `/srv/sites/.trash/<trash_id>-<site>/`.

## Stack `<stack>`
User `c_<stack>` with subuid/subgid range and lingering, home `/srv/stacks/<stack>` (0750), `compose.yaml` and `.env` inside, rootless Docker
socket `/run/user/<uid>/docker.sock`.
- User numbers come from a counter (`/etc/bulwarkcp/stack-uid`, 70000 to 99999) and are never used twice; the sub-ID range follows from the number.
- Containers can write to the home folder through mounts, so nothing on the server may run or trust what lies there: Docker's CLI and the user's
  service manager get their configuration from folders that only root can write. Paths of a project must not lie inside one another.

## App of site `<site>`
A stack with the same name and services `app-a`, `app-b` (one of them, or both while an update runs) and `database`. Images are called `bulwarkcp/<site>:r<release>`.
- Builds: user `b_<site>` with a number of its own that is never used twice, disk `/var/lib/bulwarkcp-builds/<site>.img`, unit `bulwarkcp-build.service`. All of it goes with the stack.
- Dumps of the database lie in the folder of the stack, one for each release. Containers don't see them.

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
  fail2ban on a new server (ADR 014). A new server also gets the firewall switched on, unless `--firewall=false` or somebody could lose their connection.
- LDB's SSO presets are named after the engines: `mariadb` and `postgresql`. Tokens need `database`, because site users can't open `postgres`.
- LDB's files come from `bin/fetch-ldb` (committed state of `../vc_ldb`, read only) and are inert until component `ldb` is installed.
- API and worker wake each other through `/run/bulwarkcp-{api,worker}/wake.sock`; nginx reaches the API through `/run/bulwarkcp-api/api.sock`, and
  the SSH login of the sites through `/run/bulwarkcp-api/ssh.sock` (ADR 022).

## Panel backup and restore
- Every admin may know the password of a target, so the panel's repository has its own: `panel_backup_plan.password_enc`. The agent and
  `restore-panel` derive its place from the address of the target. No other target may lie there.
- restic's host is `bulwarkcp`. A panel that came back gets one of its own (setting `backup_host`): it deletes only what it made itself, lists
  show everything, and the rebuild prefers the backups that the other panel made.
- `panel.backup` lets the panel's user copy the database (`VACUUM INTO`), adds `/etc/bulwarkcp` and a manifest, and hands restic only this copy.
- `bulwarkcp restore-panel` runs as root without the agent, so that no panel can exchange its own key. It prepares the database first: older
  schema up, sessions and open jobs gone, address, firewall and certificate of the panel as they are on this server.
- `bulwarkcp-restore.service` then exchanges database and key. One that fails or is interrupted always goes back.
  At a boot it runs before the API and the worker. A restore and an update write their plan first and then look for that of the other.
- `rebuild_items` lists what this server lacks. Their backups and jobs rest until `panel.rebuild` is through with them.

## Panel update
- `packaging/repo/build` makes the signed apt repository (`stable`, `beta`). `Bulwarkcp-Rollout` (percent) and `Bulwarkcp-Security` (`yes`) are
  fields in its package index, so a stage changes without a new package. The index ends after 14 days: sign it again every week, also
  without a new version. The agent refuses one that is past its end or belongs to another suite, and previews (`~`) in `stable`.
- `install.sh` pins the repository: only the package `bulwarkcp`, below the installed version, so `apt upgrade` leaves the panel alone, and no
  other source may supply it. The update reads only this repository, compares the package with the checksum in the signed index and
  installs that file.
- `panel.update` writes the plan and starts `bulwarkcp-update.service`, which runs a copy of the old `bulwarkcp`. Steps: `prepare`,
  `install`, `rollback`, `report`. After an interruption the unit goes on with the step in the plan, also at the next start of the server.
