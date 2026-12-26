# 33. Looking after the server

A comparison with Webmin showed what a hosting panel should also do for the server under the sites. Nothing here adds a process that keeps running: work happens on a click, in a job the worker
already has a clock for, or in a process that systemd starts for one call.

| Always there (nothing runs, nothing is installed) | Switched on when wanted |
|---|---|
| backup of the panel, SSH sign-in, certificate for an IP address, message about a new browser, files from a URL, swap file, clock, more PHP settings, commands that run once or catch up, history of settings, system log, ending a process, held packages | `diskhealth` (smartmontools, no daemon), `mail` (sending for sites), `quota` (limits in the file system), more kinds of checks in `uptime`, players and worlds in the Minecraft module |

**Backup of the panel.** The agent copies the database with SQLite's own backup, adds `/etc/bulwarkcp` and what it stores itself, and hands both to restic (tag `panel`). The key that opens all secrets is inside, and
every admin may know the password of a target. So the panel's backup is a repository of its own in the folder `panel` of the target, with a password that only owners set or see, once. Whoever has the access data of the target can still delete it, but neither read it nor add one.
Behind a REST server, which allows two folders at most, a target that is two deep gets `<name>-panel` beside it instead. A new password doesn't lock out somebody who has the old one and an old copy of the repository: the data stays encrypted with the same key. In that case, choose another target and change the secrets.

Coming back is a command for root, `bulwarkcp restore-panel`, on a server where the panel was just installed. The panel then
knows sites that don't exist there; `panel.rebuild` sets them up one after another from their own backups. The firewall, SSH and the panel's own address are never changed by that.

The panel that made the backup may still run. So a returned one signs its backups with a name of its own and never deletes those of the other. The price: somebody has to delete the old ones at the targets some day. A lock in a repository that carries this server's name but isn't ours is respected for half an hour, because two servers can have the same name.

**SSH.** One file in `sshd_config.d` that sorts first, tested with `sshd -t`. As with the firewall, a change goes back by itself unless somebody confirms it, also when the agent dies. The password can only be switched off while an account that can become root has a key. Running connections stay.

**Certificate for an IP address.** Let's Encrypt gives them for about 6 days (profile `shortlived`), only by HTTP. They are renewed after half of their time. A name stays the better choice.

**Swap file.** One file with a systemd unit of its own. `/etc/fstab` belongs to the administrator, and a mistake in it keeps the server from starting. Its room is reserved, not written, which ext4 and XFS allow; other file systems and containers are refused.
2 GB or a tenth of the disk stay free, whichever is more. A failure brings back the size of before, and an agent that was stopped or killed in between brings the file back when it starts again, or removes it. Other swap is never touched.

**Clock.** A new time zone counts at once: systemd calculates its timers anew, and the panel reads the zone each time instead of once (`internal/clock`). Programs of sites and databases follow at their next restart.

**Held packages** use apt's own mark, so the panel and unattended-upgrades leave them alone. Their waiting security updates stay in the security report as a warning.

**Disk health.** Once a day a job asks the real disks, once a week it starts their short self-test. smartd is masked. A disk that is asleep isn't woken up and keeps its last report. One that stops answering or disappears keeps it, too, and raises an alert; only a healthy USB disk may leave without one.

**Mail of sites.** Sites hand a message to a socket; systemd starts one confined process for it, which knows the password of the mail provider and which site is calling (from the socket, not from the message). So no site can read the password.
The panel counts messages of each site, limits its recipients per hour, and never stores a recipient or a text.

A sender keeps its own domain in From; for any other the owner's address stands there and the wanted one gets the answers. The process gives up every TCP port but the provider's and DNS through Landlock (Linux 6.7), because
systemd filters addresses only, and sends nothing if the kernel can't do that. There is no queue: a site hears at once that a message failed. Switched off, the server forgets the password, while the panel keeps the settings,
sealed. An empty user name deletes the password.
Customers, and developers who are restricted to sites, can add any name that no other site has. So the names of their sites only count as own domains while the certificate is valid for them and comes from a public
authority; until then the owner's address stands in From. All other sites send as all of their names. The panel looks for certificates that ran out and for sites that changed hands every 10 minutes. A site that can't be told is tried again a day later.

**Limits in the file system** belong to a system user, a customer's storage to all of their sites together. Each site gets what it uses plus what the customer has left; the hourly count sets it anew. Where the kernel or file system can't do it, the panel says why and stays with the count.
On ext4 the panel makes a quota file of its own, sets the option on the mounted file system and has a unit do that again at each boot, so neither `/etc/fstab` nor the package `quota` is involved, and a failure
there means a start without limits. XFS and quotas that somebody set up before are used as they are. A database and a backup don't belong to the user of the site: they only make smaller what is left at the next count.
A customer's sites can therefore together go past the storage until then, but only once: a limit follows from what the kernel charged when the site was measured, never from what it uses now, and once the storage is
full it only goes down. What the kernel charges a site outside of its folder, as in `/tmp`, counts for the customer. While a database is dumped, the limit rises by about its size, and during a restore to at most
three times what it was, or a full site would have no more backups and could be left with half of its files. A site that uses this room for something else can write again only after it has deleted that. Each limit also bounds the
number of files, so that empty files can't use up the inodes of the server: the share of them that the limit has of the storage, at least 50,000 (a quarter of all on a tiny disk) and at most a tenth of all.
A site whose files can't be counted in time gets its limit from the kernel's number. Files that a site has outside of its folder, the trash and the shared folders for temporary files when the limits are switched on are
not in that number, so deleting them later gives the site as much room.

**History.** Each change of a site, a scheduled command, the firewall, a stack or the panel's settings keeps the settings before and after, without secrets, for 180 days. Going back is an ordinary change with the old values, so it is checked like one.

**Files from a URL** are loaded by the worker, which can reach only public addresses, and written as the user of the site.

**Modules** (ADR 32) can ask the console of an app and propose commands for it. Both only as far as patterns in the recipe allow. A module with `background: yes` in its header, which the owner agrees to, is asked once a minute for the stacks that need it, and may then only send commands of a third, narrower list.
