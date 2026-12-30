# 42. Checks of backups

**A backup counts only if it can be read back.** Each target can be checked every week or month, or by hand. Off by default, because a storage provider may charge for the download.

**What a check does**
1. `restic check` with `--read-data-subset`: the structure of the whole repository, and one part of its data. A part that failed is read again next time. All parts were read after about three months.
   An empty place where the repository should be is a fault, so the check never creates one.
2. A trial for each site: its newest snapshot goes the way of a restore, `restic dump` as a tar stream, but ends in a reader that keeps nothing. restic compares the checksum of all data on the way.
   Each database dump that the panel noted must be there, unpack without a fault and end with the last line of `mariadb-dump` or `pg_dump`.

**Why not a real restore.** It would need as much room as the site, write it to the disk each time, and start code of the site a second time.

**Loading the dumps** is a choice of each target, off by default, because it writes to the disk. After the trial of a site, each of its dumps goes from restic straight into `bulwarkcp_backup_trial`, a database with a user of its own, through the same
client and sandbox as an import. Both are dropped afterwards. The name is fixed, so the next check removes what a crash left. If the server lacks the room (one and a half times the size of the live database) or the database server, the dump is
skipped: no fault, but not passed either.

**Who does it.** The sealed unit of all restic work (one capability: reading files). It reads content that sites control, so it only counts bytes: nothing is written, run or shown.

**Faults don't stop the check**, so the job names all of them. The alert says that the backups are damaged or could not be read, because restic doesn't tell the two apart reliably. It only names the target, because alerts leave the server and the reason can name the repository. The end of the panel in the
middle of a check is no fault: it is due again in the next night.

**Restores come first.** `restic check` would lock everybody out for hours, so it runs with `--no-lock`. The panel removes no old snapshots meanwhile. Another server with the same repository can, and that
looks like damage, so `restic check` runs a second time after a fault, and only that result counts.

**Backups and checks run one after the other**, because two at once are too much for a server with 1 GB. A check starts at four in the morning. The repository and all sites together get three hours each, and the next check starts
with those whose last attempt is the oldest. The attempt is noted before it begins: a site could make its own trial endless, with a dump that unpacks to terabytes, and must not hide the others that way.

**What counts as stored** is what the panel noted about each snapshot and its target, not the time of the last backup: a site can have a new target since. A target where nothing was stored yet isn't checked.

**Passed means all of it.** A check that could not read every site to its end is no fault, but doesn't count as passed either, and an open alert stays open.
