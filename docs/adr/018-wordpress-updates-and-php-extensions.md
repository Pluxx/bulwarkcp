# 18. WordPress updates and PHP extensions
**WordPress.** The panel looks once a day at each WordPress it installed, or found through "Look for WordPress", and shows waiting updates of WordPress, plugins and themes. WordPress' own
updater does the work, as the site user, in the sandbox of a scheduled command, so it also works with locked code and with paid plugins that bring
their own updater. Its answer comes from code of the site: it is limited in length and shown as text, never trusted. Automatic updates are off by default,
per site, and stay within the branch of WordPress, such as 7.0; a new branch waits for a person. If the site has an active backup schedule, a backup comes first, and
nothing is updated when it fails. Afterwards the panel opens the home page: an error that was not there before raises an alert. It doesn't go
back on its own, because orders or comments written since would be lost. Alternative: WP-CLI, one more download to trust.

**PHP extensions** are the packages `php8.4-*` of the sources that already supply PHP, for a whole version, not for one site: PHP reads its
extensions per version. Installing never removes a package, and removing refuses to take others along. Running sites restart; if one doesn't start
with a new extension, the extension is removed again. A few can't be removed, because PHP, WordPress or the database tool need them.
Limit: an extension added right after an update of PHP can keep that update from being set back.
