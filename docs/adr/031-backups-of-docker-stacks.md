# 31. Backups of Docker stacks

**Decision.** A stack can have a backup plan with one of the existing targets. Each backup is an encrypted restic snapshot with the tag `stack:<name>`.
It holds the volumes and the files of the project (`compose.yaml`, `.env`, bind mounts), but no images: Docker downloads those again.

**tar in the user namespace, restic outside.** Files in volumes belong to the sub-IDs of the stack. `rootlesskit` starts `tar` as the stack's user, inside
its user namespace, and the stream goes into `restic backup --stdin`. So restic never sees the stack's files, the stack never sees the repository or its
password, and the owners in the archive are those inside the containers, which fit on another server with other sub-IDs, too. Price: every backup reads
all files, while restic stores only what changed. `rootlesskit` stays at its path because of AppArmor (see `stacks_host.go`).

**Stopped by default.** A copy of a running database or game world can be damaged. So the plan stops the containers during the copy and starts them again, also
when the backup failed or was canceled. People can switch this off for apps that cope with it.

**Restoring** replaces: what is in the volumes and project files now goes away, because leftovers of a newer version break an older one. The panel first makes a
safety snapshot, then unpacks next to the live data, and swaps only once everything is there. That needs free space for a second copy; 1 GB stays free. Only volumes that the
stack has are put back; the others are named in the log. With "settings, too" the stack also gets the Compose file, variables, limits and ports of that day.
The panel keeps them sealed next to the note about the snapshot, so this works for stacks of this server that weren't deleted. The new version is applied first, so that Docker creates
the volumes itself.

**Left out for now:** a second target, ZIP files, single files, a stack from a snapshot of a lost server (create it from the `compose.yaml` and `.env` in the
snapshot, then restore the data).
