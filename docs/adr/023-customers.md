# 023: Customers

**Decision.** An owner can invite customers. They create and manage their own sites and databases within limits, and see nothing else of the
server. There is no billing, no packages and no customers of customers.

**Allowed is only what is marked.** Every operation of the API that a customer may use has `x-customer: true` in the spec. A customer has no rank
among the other roles, so each check for a role fails, and an operation added later is closed to them. They have no API tokens, no AI, no
metrics, no web terminal, and see no backup targets.

**Storage in the database.** A customer is a viewer with a row in `customers`. An older version of the panel therefore lets them read their own
sites and change nothing. `auth.Principal.Role` knows the difference; code must not read `users.role` to decide.

**Limits.** Number of sites and databases, storage, and memory and processor of each site. The first two are checked inside the transaction that
creates something. Sites in the trash count. Memory and processor are enforced by systemd. A new value reaches all sites of the customer, except those
for which an administrator chose something else.

**Storage** counts files, databases and backups. Backups count with the space they really take: the repository stores equal data of several
snapshots once. It is measured after each backup, sites daily and after large changes. A customer over the limit can delete and edit, but not
upload, deploy, import, back up by hand or create anything. Planned backups go on, because a customer without backups is the worse outcome; the plan, which
only an administrator sets, limits their number. By itself it is no quota of the file system: SFTP and the site can write past it, unless the feature `quota` is on (ADR 033). So sites
of customers with a limit are measured every hour, and an owner gets an alert when one is over.

**What a site of a customer can be.** A PHP or static website. Nginx snippets, proxies, programs of their own, FrankenPHP, Redis, wildcard domains and limits
are up to an administrator. What an administrator set up on such a site keeps working until the customer changes it themselves. Names below or above the domain of another site or of the panel
are refused, because such sites could set cookies for each other.

A customer can't add a public ending such as `co.uk`, nor a name under a registered domain that a site of somebody else uses. Nobody has to prove
that a domain is theirs: a free name goes to whoever adds it first, and an administrator can take it back.

**Names are used once.** Logs and backups are kept by the name of the site, so a customer can't take the name of a deleted site.

**A fair queue.** One job per customer runs at a time and two of all customers together, so one place is always free for others. At most 20 jobs of a
customer wait. Suspending a site cancels its waiting and running work first. There are limits for requests per minute and certificates per day; a new site that
asks for a certificate counts towards them.

**What customers don't learn.** Names of administrators, the version, the backup storage, and failures of the server while a page loads. They do see the output of jobs on their own sites, such as a failed build, because they have to fix it.

**Managing.** Disabling a customer ends their sessions and takes their sites offline. Enabling brings back the ones that went offline with the
account, not those an administrator suspended before. Deleting the account takes the sites offline and keeps them.
An owner can also give existing sites to a customer.
