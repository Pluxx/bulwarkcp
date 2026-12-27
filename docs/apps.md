# Go applications

An app runs in containers next to your sites, with a domain, HTTPS and, if you like, its own PostgreSQL. Go itself is never installed on the server.
Apps are part of the feature Docker: switch it on under Settings, or in the form for a new site.

## Create one
Sites, New site, Go application. Only administrators can do this.

| Source | What you enter |
|---|---|
| **Prebuilt image** | Image with a tag or a digest, such as `ghcr.io/me/app:1.4`. A private registry needs a user and a password or token |
| **Git repository** | Address and branch. With a `Dockerfile` in the repository the panel uses it; without one, or if you name a program to build, it uses a file of its own for Go |

For a private repository, tick "add the deploy key before the first build". The page of the app then shows a key: add it to the repository with read access, then choose "Build and start".

**What the app must do**
- Listen on the port that you enter (8080), on all addresses of its container, not only on `localhost`.
- Answer the health path (`/health`) with 200 to 399 once it is ready. Only then do visitors get to it.
- Run without root (user 65532) and write only to `/tmp` and its volumes. In an image of your own, files must be readable for that user.
- Read its settings from environment variables. Values are stored encrypted and never shown again.

**PostgreSQL:** tick it, and the address is in `DATABASE_URL`. Nobody else reaches this database.
**Volumes** keep files between updates, such as `/data`. Everything else in the container is gone with the next release.
**Commands** are arguments for the image. The panel's own Dockerfile starts the program itself, so for `app migrate` you enter `migrate`. An image without an entry point needs the program, too: `/usr/bin/app migrate`.

## Update and go back
"Update" gets the image again or builds the newest commit. A push does the same once the webhook is set up.

| The app has | During an update |
|---|---|
| neither a volume nor a migration command | the new version starts beside the old one; visitors notice nothing |
| a volume or a migration command | a maintenance page, usually for some seconds. The database is saved first |

If the build, the migration or the health check fails, the old version runs on, with the database from before. Files in volumes are not taken back: for these, set up a backup plan for the app's stack.

Five earlier releases stay on the server. "Go back" starts one with the current database. An administrator can also load the database from before the update; **what was saved since then is lost.**
If you change the repository or the branch in the settings, the app is built again. While its site is suspended or in the trash, the app doesn't run, not even after a restore; it starts again with the site.
After a secret was exposed, change it and delete the older releases, because they still have the old value. "Build from scratch" leaves out what earlier builds have stored.

## Who may do what

| | See | Update, go back, start and stop | Create, settings, secrets, load a database, delete |
|---|---|---|---|
| Administrators | ✓ | ✓ | ✓ |
| Developers and customers with access to the site | ✓ | ✓ | |
| Viewers with access to the site | ✓ | | |

## What it needs
- About 110 MB of memory for the app's own Docker, plus the app itself: a small Go program takes 5 to 15 MB. An idle PostgreSQL takes about 15 MB, more with data and visitors.
- A build may use 1 GB of memory (adjustable) and needs about 5.5 GB of free disk; 1 to 2 GB of that stay as a cache. The first build takes about 40 seconds, later ones 5 to 10.
  A server with 1 GB of memory is too small for building: build the image elsewhere and use it from a registry.

## Speed
The panel does this by itself:
- It tells Go the limits of the app (`GOMEMLIMIT`, `GOMAXPROCS`), which Go can't see on its own. A variable of the same name in the settings replaces them.
- nginx keeps connections to the app open. In our measurement a small app then answered about three times as many requests.
- PostgreSQL gets buffers and a number of connections (25 to 80) that fit its share of the memory. A pooler such as PgBouncer isn't needed: Go has its own. Limit it with `db.SetMaxOpenConns(20)`, because during an update two releases use the database.
- Text and JSON are compressed.

What you can add:
- **Page cache:** in the settings of the site under Speed, for pages that are the same for every visitor. It doesn't work together with "Pass answers on at once".
- **A profile of your program:** a file `default.pgo` next to `main.go` makes Go build a program that fits its real load ([how to](https://go.dev/doc/pgo)).

## How it is locked in
- Each app has a Docker of its own without root, and containers without special rights. No folder of the server and no Docker socket is mounted.
- Builds run as another user on a disk of their own, with limits for time, memory and size, and never see variables or secrets. They reach the internet, but not this server or the local network.
- Ports of apps and databases can't be reached from outside, whatever the firewall is set to.
- Every action is in the audit log, with the result of each release.

Limits: [known limits](limits.md#apps). Why it is built this way: [ADR 041](adr/041-applications.md).
