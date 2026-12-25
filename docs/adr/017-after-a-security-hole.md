# 17. Protection for the days between a security hole and its update
- **Kernel modules.** Local root holes mostly sit in modules that websites can load but don't need (Copy Fail, Dirty Frag, Dirty Wrap in 2026).
  `bulwarkcp-agent setup` writes `/etc/modprobe.d/bulwarkcp.conf` with `install <module> /bin/false`, because a blacklist entry does not stop
  loading on demand. A module in use stays allowed: some network cards need `tls`, IPsec needs `esp4` and `esp6`. Unused ones are unloaded.
  Whoever deletes the first line of the file takes it over, and the panel leaves it alone. Not covered: code built into the kernel, a module that
  a new network card needs after the installation (delete its line then), and holes elsewhere.
- **Restart at night.** Off by default, because all sites go offline. With an hour chosen, the server restarts only when an update needs it, once
  per new kernel, and through the same check as a planned restart (ADR 012), so backups and restores are waited for.
- **HTTP/2 and HTTP/3** can be switched off for all sites under Settings. The agent keeps the switch as files next to nginx's config, so updates
  of the panel and of nginx respect it. nginx restarts instead of reloading: old workers would serve open connections on.
  If nginx refuses, the previous state comes back.
