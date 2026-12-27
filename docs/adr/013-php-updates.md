# 013: PHP updates with a way back

Status: accepted and built 2026-12-24.

With automatic security updates on, the panel looks for updates every 30 minutes (0.1.4; before that every 6 hours) and installs those for security. PHP moves only within its version
(8.4.11 to 8.4.12, never 8.4 to 8.5). Then every site whose program was replaced restarts, also when another tool did the update.

- **Check**: 2, 10, 30 and 60 minutes later the agent compares the errors in the journal with those of the 7 days before. An error counts when its kind
  is new and appears at least 3 times: fatal errors, workers that crash, sites that don't start. Warnings, memory and time limits don't count, nor
  sites that somebody changed since the update.
- **Way back**: the packages of the installed and the previous version stay in `/var/lib/bulwarkcp-php` (about 8 MB per version). The bad version is
  pinned, so exactly that one is skipped and the next one is installed again.
- **Message**: an alert for every update, for a way back and for one that failed. "Set PHP back if its update causes errors" can be switched off; the
  owner then gets only the message.

## Consequences
- Going back reopens the holes that the update closed. That is why the alert is critical and why there is a switch.
- A site can write errors into its own log and so set PHP back for all sites with that version. Accepted: it gains nothing directly, and the alert names the site.
- FrankenPHP is updated and restarted, but not set back. Node.js and other components aren't covered.
- The first update after installing the panel has no way back if the repository no longer offers the old packages.
