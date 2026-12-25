# 19. Huge memory pages only on request
Debian's kernel gives every program memory in blocks of 2 MB whenever it can (`transparent_hugepage=always`); Ubuntu does so only for programs
that ask (`madvise`). On a server with 2 GB, MariaDB held 145 MB with Debian's default and 113 MB with Ubuntu's; the whole server about 40 MB less.

- `bulwarkcp-agent setup` writes `/etc/tmpfiles.d/bulwarkcp-memory.conf` where the kernel says `always` and its command line doesn't name the
  setting. systemd applies it at every start. Elsewhere there is no file and no switch in the panel.
- The file is the setting; the database has no copy. Whoever deletes its first line takes it over, and the panel leaves it alone.
- Databases aren't restarted for it: they save memory after their next restart. Large, busy databases may be slightly slower, hence the switch.
- Removing the package with `purge` brings Debian's default back.
