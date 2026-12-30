# 022: SSH for sites

**Decision.** An optional shell over SSH, off by default (feature `ssh`), for one site at a time. `ssh webspace@server`: all sites share one
account, and the key decides which site opens, as with `git@github.com`. It is the terminal of ADR 016 with another way in: same sandbox, same
limits, same end. SFTP stays as it was, with one user for each site.

**Why a shared account.** The users of the sites keep having no login shell. sshd would start one outside the sandbox, where it sees the names of
other sites and all of the server's programs. `webspace` has no password, no group and a home folder that belongs to root. In place of a shell it has
`bulwarkcp-ssh-login`, which is also the forced command, so nothing there ever reads a command.

**How it works.** sshd checks the key against a list that the agent writes, and tells the login which one was used. The login passes that key to a
socket of the panel. The panel looks it up, opens the terminal through the agent and sends the bytes back and forth. The login is a program of its own of
about 3 MB, because one runs for each shell; the command line tool takes 23 MB and could open the panel's database.

**Safety.**
- An access list and a check of the user at the other end keep everybody but `webspace` from the socket. That matters: who can write to it may
  name any key.
- A key opens a shell only while the feature is on, the site is neither suspended nor in the trash, the key is there once, and *no customer who has the
  site is disabled or without SSH in their limits*. The last rule counts for all keys of the site, also those of an administrator: a key doesn't know
  who brought it. The panel asks again every 25 seconds. The list in sshd is only the outer door; a stale one opens nothing.
- Adding such a key needs a browser session with a confirmed identity, like a terminal. A key that opens a shell in another site is refused,
  without a word about which one.
- No forwarding. Commands only with a key that has the right to them, see below. A connection that opens no shell ends after 30 seconds.
- Three shells for each site and 24 in all, apart from those in the browser. One ends after 30 minutes without input or output, and after 8 hours.
- The audit log has each opening with key, fingerprint and address, but never the input. Refused ones are there, too, when the key belongs to a site; a stranger's key or too many logins aren't, so that nobody can fill the log.

**Costs.** Nothing runs while nobody is signed in; the panel only holds the socket open. An open shell takes
about 6 MB (login 2, sshd 3, bash 1), and the first one 4 MB more for systemd's session of the account. Measured on Ubuntu 24.04.

**Commands and rsync** are a right of their own, which a key gets only when it is added, and never from a customer. `PermitTTY` and the forced command stay: the login sends `SSH_ORIGINAL_COMMAND` to the panel as data. A command needs an input
that ends, and errors apart from the output, which a pseudo-terminal can't give. So the panel listens on a socket with a random name, the agent connects three times and hands these connections to the unit as its standard streams. Panel and
agent each check who is at the other end; without that, a link in place of the socket could give a site a connection made by root. The shell of the site reads the command from its input, never from an argument, because the arguments of
units are public. Limits: 6 for each site, 24 in all, 60 starts a minute for each key, one hour. The audit log gets the program only if it is a plain name: the rest can hold passwords. A key can't be limited to one folder or to rsync, because the
files of the site decide what runs. VS Code would need forwarding, which sshd does as the shared account, outside the sandbox; so it stays out.

**Rejected.** A user with a login shell for each site (outside the sandbox). `ForceCommand` with `systemd-run` or sudo (rights for an account that
strangers use). A second SSH server inside the panel (another port, another implementation to trust). Handing the terminal of sshd to
the site (its owner could then write to a terminal that the site holds).

**Keys of others.** Public keys are no secret, so somebody could enter yours for their site, and your SSH program would open that site if it offers this key first. The panel
refuses a key that a site already has to which the person has no access. It can't know keys that it has never seen: sign in with `-i` and `IdentitiesOnly=yes`.

**Left open.** One key can hold many connections without a shell, about 3 MB each, as with SFTP. systemd still tells over D-Bus that somebody is signed in. `/etc/passwd` shows a shell the users of all sites, and so their names, as it does to every website. A key belongs to the site,
not to a person: whoever loses access to the site must have their keys removed, as with SFTP. VS Code Remote does not work.
