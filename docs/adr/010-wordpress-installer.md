# 10. The agent installs WordPress and other apps before the site serves them
The release is fetched by a unit with network but without access to any site, unpacked by the site user without network into a hidden folder of
the document root, and set up by WordPress' own `wp_install`. Only then the files move into place, so nobody can reach the setup page. The
table `wp_bulwarkcp_setup` marks an unfinished installation: only with it a retry removes tables. `wp-config.php` reads the database access
from the environment and belongs to the site, which updates WordPress itself. Alternatives: WP-CLI (another download to trust and to keep
current), a site that is closed until a person finishes the setup (it can be claimed as soon as it opens). Limits: wordpress.org publishes
only MD5 and SHA-1 next to the release, so trust rests on HTTPS; locking the code stops WordPress from updating itself.

## TYPO3, Drupal, Symfony and Astro
These are Composer and npm projects, so one operation, `site.app_install`, serves all of them; `internal/apps` holds what differs. WordPress
stays separate, because it is an archive.
- **Two units, one folder.** The project is built in `/srv/sites/<x>/install`, which both units see as the app folder, so absolute paths are
  final and foreign code sees nothing else of the site. The first unit has the internet but no local network and no secrets; the second runs the
  official setup and reaches only the database. Both have fixed limits for time, memory and tasks, and stop when less than 1 GB is free.
- **No help from the site.** Installers, also that of WordPress, get only the `DB_` variables, a fixed `PATH` and an empty home folder.
  Otherwise `PHP_INI_SCAN_DIR`, `COMPOSER_HOME` or `NODE_OPTIONS` would run code of the site with internet. Suspended sites are refused.
- **Setup before visitors.** The files move into the app folder after the setup, the front controller last. `.bcp-setup` names the database of an
  unfinished setup; only with it a retry removes tables. A site in use refuses, and gets its previous settings back.
- **Settings.** The panel turns on the code lock with the writable folders of the app, and lets PHP run only from the front controller.
  `SITE_DOMAINS` carries the domains into every PHP site, so the trusted hosts of TYPO3 and Drupal follow a change.
- **Versions** (2026-12): TYPO3 14 LTS, Drupal 12 with PHP 8.5 and 11 with 8.3, Symfony 8 with PHP 8.4 and 7.4 LTS with 8.2, the current
  Astro. A newer major version needs a test of the setup and a change in `internal/apps`.
- **Astro** is a static build. A scheduled command that is switched off rebuilds it with "Run now"; npm runs no install scripts.

Alternatives: Drush (one more package; core has the same function), the setup page behind a password (it can be forgotten open), a Node server
for Astro (memory for a site that never changes between builds).

Limits: code that runs as the site, such as a program of another developer of that site, can read the administrator's password during the setup:
TYPO3 takes it from the environment of its process, which the same user can read. Composer packages run code (plugins) in the first unit.
AI agents and the assistant can't install apps, because they would know the password; the fields are marked `x-person-only` in the API spec.
