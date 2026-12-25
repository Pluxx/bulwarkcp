# 011: FrankenPHP as an optional runtime

Status: accepted and built 2026-12-24 (amd64; arm64 is untested). PHP-FPM stays the default. Section 0 lists what the VM tests changed.

## 0. What the VM showed (Ubuntu 24.04, FrankenPHP 1.14.2, PHP 8.5.14)
| Assumption | Result |
|---|---|
| One key for all PHP versions | Wrong: the 8.4 repository has another key (`84C5 5642 FCEB E5C8 1B8E CAF9 84A7 9E39 70A7 B254`). Only 8.5 is offered |
| The package adds a CA | Confirmed: certificate in the trust store, private key in `/var/lib/frankenphp`. If its folder `pki/authorities/local` exists before, the package skips this step, also on updates. The agent creates it and fails if a CA appears anyway |
| The unit needs `CAP_NET_BIND_SERVICE` | No: with `NoNewPrivileges` systemd's mounts are nosuid, so the file capability is ignored. The sandbox stays the same as for PHP-FPM |
| `bind fd/3` with `Type=notify` | Works |
| `trusted_proxies_unix` gives the visitor's address | No: the option exists, but FrankenPHP takes `REMOTE_ADDR` and `HTTPS` from the connection. `env NAME {placeholder}` in the `php` block is applied last and sets them from headers that nginx always sends itself |
| Caddy rewrites to a header with the script | **Unsafe**: Caddy decodes the value a second time. `/index.php/%252e%252e/uploads/evil.php` ran a script that an nginx rule denies. nginx now sends the script it resolved as the request path, which is encoded exactly once |
| Connections in `/proc/1/net/unix` show open requests | Works, also after the visitor has left. Work after `fastcgi_finish_request()` isn't seen |
| systemd notices a worker that can't start | No: Caddy reports ready and exits seconds later. The agent asks over the socket until it gets an answer; paths that don't end in `.php` never reach PHP |

One more change: each runtime has a socket of its own (`php.sock`, `frankenphp.sock`). They speak different protocols, so with one socket
visitors would get errors until nginx has the new config. The old runtime stops after nginx has moved on.

## Recommendation

Build it, but as an optional apt component with one FrankenPHP process per site, socket-activated behind nginx, and treat it as a worker-mode feature. Nothing blocks it. Three facts shape it, though:
- **Classic mode gains nothing over FPM behind nginx** and has weaker fault isolation, so the feature is really for Symfony/Laravel workers.
- **One PHP version per server**: the apt repos for 8.2 to 8.6 use identical package names.
- **The deb has root-side effects** that must be neutralised (below).

Checked today: FrankenPHP v1.14.2 (2026-12-17, MIT), a security release fixing 13 of its own advisories, three in worker mode. I read the project code and the downloaded deb.

## 1. Install, integrity, updates
- **Source**: the apt repo from the official README, `https://pkg.henderkes.com/api/packages/85/debian`, suite `php-zts`, component `main`, amd64 and arm64. InRelease is signed.
- **Key**: rsa2048, no expiry, fingerprint `7153 1E15 82BE 72B3 E047 9B8B C290 E47D 98B7 D254`. Pin it in `keys/` like the others.
- **Not the static binary**: it ships PHP 8.6 only, is rebuilt daily under the same name with no stable checksum, verifies only through `gh attestation verify`, and would need its own updater.
- **Updates**: add the repo to `managedRepos` so its updates count as security updates. After an upgrade, the agent restarts the sites that still run the old binary, like those with PHP-FPM.
- **Component** `frankenphp8.5` only. The 8.6 repo exists but the README lists 82-85 and its redis extension is an RC.
- **Packages**: `frankenphp`, `php-zts-cli`, and `php-zts-` `mysqli`, `mysqlnd`, `pdo-mysql`, `pdo-pgsql`, `pgsql`, `sqlite3`, `pdo-sqlite`, `curl`, `zip`, `gd`, `intl`, `bcmath`, `apcu`, `redis`, `imagick`, `soap`, `fileinfo`. All exist at 8.5.14; mbstring, opcache, dom and exif are built into the cli package.
- **Pin**: the origin at -1, then `frankenphp php-zts*` at 500. Never install `pie-zts`, `xdebug`, `pcov`, `parallel` or `ffi`.
- **Sury co-existence**: no conflict. Binaries are `/usr/bin/frankenphp` and `/usr/bin/php-zts`, ini in `/etc/php-zts`.
- **Deb traps** (read from postinst):
  - It enables and starts `frankenphp.service` on `http://`. Mask it first; the existing `mask` field does this.
  - The first install runs `frankenphp install-package-ca`, which per the release notes installs a local CA. The agent prevents it, see section 0.
  - It runs `setcap cap_net_bind_service=+ep` on every upgrade. It has no effect in the sandbox, see section 0.
- **Removal**: no component-remove op exists today. When added, refuse while any site uses the runtime and name those sites, then purge the packages, repo, key and pin.

## 2. Process model
- **Socket**: `bulwarkcp-site-<name>-frankenphp.socket`; Caddy takes it with `bind fd/3`. No port, so ADR 008 is untouched.
- **Sandbox and limits**: same slice and sandbox template as FPM.
- **Single resolver**: nginx keeps static files, `try_files`, dotfile rules, auth, rate limits and maintenance. It sends the script it chose as the path and the original request in `X-Bcp-*` headers, so only nginx resolves paths. Names with control characters or `?` get a 404. The 1.14.2 path-confusion advisories are the reason.
- **Idle**: stopped by the idle timer like FPM, so 0 MB after 3 to 5 quiet minutes. FrankenPHP is always one process, so the timer also counts the connections on its socket in `/proc/1/net/unix`.
- **Memory while running**, a Symfony 8.2 skeleton (`APP_ENV=prod`) on 2 cores, 1500 requests, 3 at a time. Memory is `MemoryCurrent` of the unit; larger apps need more, worker mode once per copy:

| | started | after one request | loaded | median answer | requests/s |
|---|---|---|---|---|---|
| PHP-FPM 8.4 | 13 MB | 19 MB | 21 MB | 12 ms | 77 |
| FrankenPHP classic | 36 MB | 41 MB | 46 MB | 13 ms | 67 |
| FrankenPHP, 2 workers | 40 MB | 44 MB | 49 MB | 1.3 ms | 215 |

  All three use nothing 3 to 5 minutes after the last request: the timer runs every 2 minutes. The requests per second include starting one curl for each.

## 3. Modes
- **Fields**: `php.worker_script` (a `.php` file below the public folder, no `..`, no hidden files, empty means classic) and `php.workers` (1 to `max_children`).
- **Validation**: refuse apply, deploy and restart if the script is missing, checked as the site user. Without any code, FrankenPHP waits for the first request.
- **nginx** sends requests without a file to the worker script, whatever `front_controller` says.
- **`max_requests`**: fixed at 1000, matching FPM. The docs call it experimental.
- **No `watch`, no admin API**: the agent restarts the unit after every deploy, rollback or restore, in both modes. FrankenPHP resolves the `current` symlink once at start. Requests wait in the socket meanwhile.
- **SFTP edits in worker mode** need the Restart button; say so in the UI.
- **Symfony**: `index.php`. Symfony 8 supports the worker mode itself; `runtime/frankenphp-symfony` can't be installed next to 8.2.
- **Laravel**: `frankenphp-worker.php`. `octane:start` is not supported because it wants its own Caddyfile and admin API.

## 4. Settings mapping
| Setting | In FrankenPHP mode |
|---|---|
| memory, upload, max_execution, display_errors, open_basedir, tmp and session paths, opcache sizes | `php_ini` in the Caddyfile |
| `max_children` | `max_threads` |
| env | unchanged; reserve `PHPRC`, `PHP_INI_SCAN_DIR`, `CADDY_ADMIN`, `XDG_CONFIG_HOME`, `XDG_DATA_HOME`, `GODEBUG` |
| lock_code, maintenance, front_controller, basic auth, IP rules, rate limit, redirects, snippet | unchanged (unit and nginx) |
| cron, composer, wp-cli, build steps | `/usr/bin/php-zts` through `siteops.PHPBinary`; a change of the PHP applies the site's cron units again |

Differences from FPM:
- `$_SERVER['HTTPS']` is always set, and empty for plain HTTP; FPM leaves it out.
- `php_ini` values are not admin values, so `ini_set('memory_limit')` works. The slice is the only hard limit.
- `.user.ini` is ignored, so `auto_prepend_file` in it (Wordfence) has no effect.
- No per-request kill: a stuck thread stays until restart.
- An OOM, a segfault or exceeding PHP's hard memory limit takes down every in-flight request of the site (documented known issue).

## 5. Attack surface
- Caddy, Go and cgo now run in the site's process, but as the site user, in the same sandbox, reachable only by nginx. A compromise is still the site user.
- New trust: a single-maintainer apt repo whose scripts run as root. That is comparable to Sury.
- The working directory must be root-owned, because PHP loads `php.ini` from it.
- Never use `--environ`; it prints secrets to the journal.
- Thread safety: imap is unsupported and not packaged. imagick is fine in the apt build (OpenMP off). `setlocale` and `umask` are process-wide, but only within one site.
- Refuse: custom Caddyfile, `watch`, Mercure, metrics, per-site extensions.

## 6. API, spec, DB
- **Shape**: three optional fields in `PhpSettings` (API and ops): `runtime: fpm|frankenphp` (default fpm), `worker_script`, `workers`. `kind` stays `php`. No migration, since the config is JSON.
- **Guard**: the agent refuses `frankenphp` unless the binary exists and `php_version` equals the installed stream. System info reports that stream.
- **Clone, staging, backup**: copy the fields. A restore onto a server without the component fails with a message naming it.
- **WordPress install**: works in classic mode; refuse it with a worker.
- **Switching runtime either way**: the new runtime starts, nginx moves over, then the old one stops and its files go.
- **Panel rollback**: an older panel would render FPM for such a site on the next apply.

## 7. UI
In SiteSettings > PHP only, not in the wizard, and only with the component; otherwise administrators see one line with a link to it:
- **"PHP-FPM (recommended)"**: works with everything, uses no memory when nobody visits.
- **"FrankenPHP"**: "For Symfony or Laravel apps built for worker mode: the app stays loaded and answers faster. Uses more memory while running, one PHP version (8.5) for the whole server, `.user.ini` is ignored, a crash interrupts all visitors at once, code changes need a restart. Not for WordPress."
- Worker script and count appear only after choosing it.

## Files
- `spec/api/openapi.yaml`, `spec/agent/ops.yaml`
- `internal/siteconf/siteconf.go`
- `internal/render/render.go`: `FrankenPath`, `SiteFiles`, `ReservedEnv`
- `internal/render/templates/`: new `frankenphp.tmpl`, plus `service.tmpl` and `vhost.tmpl`
- `internal/agent/server/`: `components.go`, `keys/`, `packages.go`, `system.go`, `sites_plan.go:83`, `sites_units.go`, `sites_idle.go`, `site_deploy.go`, `site_content.go`
- `internal/agent/siteops/unit.go`
- `internal/api/system.go`, `internal/api/wordpress.go`
- `web/src/lib/features/sites/settings/SiteSettings.svelte`

## Config files
The templates are `internal/render/templates/frankenphp.tmpl`, `service.tmpl` and `vhost.tmpl`; the golden files `frankenphp.golden` and
`frankenphp-worker.golden` show the result.

## Risks
1. The repo's signing key and host belong to one person.
2. A later package could look for its CA in another folder. The agent then fails the installation, or warns in the log of the update.
3. arm64 is untested.

## VM tests
Run on 2026-12-24 on amd64: all passed except arm64, which had no machine. The step `frankenphp` of `test/vm/scenario.py` (`ALL=1`) repeats 1, 4 to 6,
9, the clone, and most of 7, 8 and 10; the others were done by hand: idle and the 5-minute request, switching between releases (not a real Git deploy), 2600 requests on 2 workers,
Symfony and WordPress, stale sites (with `apt-get install --reinstall`), backup and restore. "Without the component" was tested by taking the
program away, not on a second server. Composer ran with `php-zts` by hand; wp-cli and build steps only share the code that picks the program.

1. Install on amd64 and arm64: no listener on :80, service masked, no new CA in the trust store.
2. Unit starts under the sandbox, with and without the `CapabilityBoundingSet` line.
3. The first request wakes the unit; the idle timer stops it; a 5-minute request survives.
4. `REMOTE_ADDR`, `HTTPS`, `REQUEST_URI`, `PATH_INFO`, query string; WordPress and Symfony front controllers.
5. A client-sent `X-Bcp-Script`, plus `%2f..`, dotfile and `.php/` paths, cannot pick another script.
6. A `php.ini` or `.user.ini` in the app has no effect; reserved env names are refused.
7. Worker: state survives, restart after git deploy and rollback serves the new release, a missing script is refused, thread restart at 1000 requests.
8. A memory blow-up is contained by the slice and the unit restarts; measure idle and loaded RSS.
9. Switch FPM to FrankenPHP and back under load with no 502.
10. Cron, composer and wp-cli use `php-zts`.
11. A security upgrade lists the stale sites.
12. Clone and backup/restore, including onto a server without the component.

Sources:
- [FrankenPHP README](https://raw.githubusercontent.com/php/frankenphp/main/README.md)
- [FrankenPHP releases](https://github.com/php/frankenphp/releases)
- [FrankenPHP docs](https://frankenphp.dev/docs)
- Repo docs under `https://raw.githubusercontent.com/php/frankenphp/main/docs/`: `config.md`, `worker.md`, `production.md`, `known-issues.md`, `security.md`
- Package index and deb: `https://pkg.henderkes.com/api/packages/85/debian`
