# 41. Applications in containers (Go first)

**An app is a stack and a proxy site that belong together.** The stack (ADR 7) runs it, the site has the domain, HTTPS and the people who may see it. The app adds where the code comes from and a history of releases.
Nothing is installed on the server for Go. Apps are part of the feature `docker`, which is off by default, and cost nothing until there is one.

**Who.** Admins create, configure and delete. Whoever may see the site sees the app; whoever may change the site may also update it and go back. Secrets, commands and sources stay with admins, because they decide what runs.

**One app per site,** found by the site (`/sites/{id}/container-app`), so the access checks of sites apply. Repository, branch, webhook and deploy key are those of the site (`git_deploys`); a push queues an update of the app instead of a deploy. For such a site only admins may change them, and the site can't be deleted or copied without its app.

**Sources**
- An image with a tag or a digest. A private registry gets a name and a password, sealed, for one pull.
- A Git repository, fetched by the service that also fetches for sites, with the deploy key of the site. It is built with its Dockerfile, or with one of ours: Go pinned by digest, and `scratch` with nothing but the program,
  certificates and time zones. Private Go modules only work when they are in the repository (`vendor`).

**Builds run somebody else's commands.** Each has a user of its own (`b_<stack>`), a rootless Docker that lives only as long as the build, and a disk of fixed size that only this unit sees. It has no variables, no secrets and nothing of the app.
systemd ends everything with the unit: after an error, a cancel, the time limit, the end of the agent, a crash. One build at a time on the server.
- Network: only the internet. Docker's own downloads (`ADD`) come from the network of the server, so without a rule they reach every service on it. The table of ADR 8 has a chain for these users: no private networks, no metadata, no address of this server.
- Not only BuildKit: it isn't in the packages that are installed anyway, and would be 95 MB more to keep up to date.
- The result goes through a filter of ours into the app's Docker: one image with the expected name, checksums, limits for size and files. Without it, 20 KB could unpack to 800 MB there, or replace the image of the database.
- The disk keeps the cache for the next build and gives back what that doesn't need. It is thrown away when the source changes, when somebody asks for a build from scratch, and after a failed build, because a full cache breaks all that follow, and with the app.

**Containers.** No root, no capabilities, no new privileges, a read-only file system with a small `/tmp`, only named volumes, `pull_policy: never`, never `build`. PostgreSQL runs in the same stack without root and on a network of its own that leads nowhere;
the app is the only one that reaches it. The app's port is published on 127.0.0.1 only. pasta listens on every address even then, so ADR 8's table also refuses connections from outside to ports meant for this server alone.
Rootless Docker has no AppArmor (ADR 7).

**Releases.** Each has a number, the digest of its image, the commit and the settings it ran with. The last five stay on the disk.
New settings make a release, too, which runs the image it had. A volume that is taken out of the settings keeps its data until the app is deleted.
An update: get or build the image, save, migrate, start, wait for the health check, switch nginx, stop the old one.
- **Without a volume and without a migration command** the new release starts beside the old one on a second port. Visitors notice nothing, also with a database: both use it for that moment. Both need memory.
- **With one of them** the site shows its maintenance page from the copy until the end. Otherwise going back would lose what visitors save in between, or two programs would write to the same files.
- The copy before a migration is a dump of the database next to the stack; with a backup plan there is a snapshot as well. If a step fails, the old release comes back, with the dump if the migration had begun.
- Going back later by hand starts an older release. The database stays as it is, unless somebody chooses the dump of that release: that loses what came after, and the question says so.

**The health check** comes from the panel through 127.0.0.1, because an image from `scratch` has no program that could check itself.

**Speed.** nginx keeps up to 8 connections to each app, Node.js or proxy site for a second. Through pasta and Docker's proxy a new one for each request cost most of the time: 1,500 instead of 4,300 requests a second with one visitor,
2,500 instead of 8,600 with 16, at a quarter of the CPU time (VM with 2 cores). Go gets `GOMEMLIMIT` (90 % of its container) and `GOMAXPROCS`, because the limit for the CPU lies on the stack, outside the container. PostgreSQL's buffers and connections follow its memory.

**Commands** for migration, backup and restore are lists of arguments for the image, never a shell line of the panel. They run in a container of their own with the variables of the app.

**Left out:** other languages with a Dockerfile of ours (your own Dockerfile works), several containers of one app, builds for other processors, a disk limit for the app itself (a fixed file cost PostgreSQL 14 to 22 % of its speed; unused images are deleted instead and the free space is checked).
