# 7. One rootless Docker per stack
Each Compose stack has its own Linux user, its own rootless Docker daemon and its own limits. There is no shared root daemon, so a container
escape ends in an unprivileged account that owns nothing but its stack. The agent renders or checks every Compose file against an allowlist.
Networking uses pasta, which keeps the visitor's address; game servers need it for bans. Cost: about 100 MB of memory per running stack, which
is why Docker is off by default. Rootless Docker does not support AppArmor: containers have seccomp, no-new-privileges and the user namespace, but
no AppArmor profile. Alternatives: one rootful daemon (escape is root), Podman (Compose support not close enough at the time).
