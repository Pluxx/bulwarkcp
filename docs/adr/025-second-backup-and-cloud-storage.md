# 025: A second backup, and Google Drive and OneDrive as targets

**Decision.** A backup plan can name a second target. The panel then saves the same site twice, one after the other, with the same database dumps.
Google Drive and OneDrive become kinds of targets behind the optional feature `cloud`, off by default.

**Two backups, no copy of the first.** `restic copy` would read the first repository, so a damaged or unreachable one would spoil both, and it can't use
two sets of S3 credentials at once. Two runs don't depend on each other: if the first fails, the second still runs. Each has an alert and a result of its own.
Only changed files are read again. Both count towards the storage of a customer.

**Restoring** works from either target. The list says where a snapshot is.

**Cloud storage goes through rclone**, which restic starts itself. Everything is encrypted before it leaves the server, so Google and Microsoft see
only encrypted data. The distributions ship a version that is too old for OneDrive, so the panel installs the official package and checks its signature
against a key it brings along. Without the feature rclone isn't installed. It runs only inside the sealed unit of a backup. ZIP files on S3 and Backblaze B2 go through rclone, too, so they need the feature; snapshots there don't, because restic speaks both.

**Signing in.** People register an app of their own with Google or Microsoft: rclone's shared one for Google is being retired. The panel builds the
address for the sign-in with PKCE and a state value. The browser ends on an address of their own computer that doesn't load, and people paste it into the panel: `http://127.0.0.1:53682/` for a "Desktop app" at Google, `http://localhost:53682/` for the platform "Web" at Microsoft, whose form refuses 127.0.0.1. This needs no
public address of the panel, no open port and no program on their computer.

**Rights.** Google: `drive.file`, only files the panel created. Microsoft has nothing as narrow that works with rclone for all accounts, so it is
`Files.ReadWrite`; an account only for backups is recommended.

**What a site can reach.** restic walks by path, and a site can swap a folder for a link at any moment. So whatever lies in the unit that reads a site counts as
readable by that site: no secret and nothing of other sites may be there. The one exception is the repository itself, which is encrypted.

**Tokens** are sealed like all credentials. A backup runs in two units. The first has no site: it opens the repository, with the settings of rclone in a file in its
private memory, where rclone also leaves a new token. The second reads the site and has the same settings only in its environment, which nobody can read
without `/proc`. Microsoft hands out a new token now and then, so the agent returns a changed one from the first unit or a list, and the panel stores it, unless somebody signed
in again meanwhile. A new token from the second unit or a restore is lost; the old one stays valid. If the sign-in is refused, an alert asks admins to connect the target again.
That needs the same account, and at Google an app of the same project, because `drive.file` shows only files of that project.

**Limits.** Google allows about two files a second, so the first backup is slow; Google apps in the state "Testing" lose their access after a week and have to
be published. Microsoft ends access after 90 days without use.

## A ZIP of the site

**Decision.** A plan stores either the usual snapshots (default) or one ZIP per backup with the files and the database dumps. The ZIP stays on the server or goes
to the first target. Sending it to a second place, such as Google Drive or OneDrive, is a switch of its own; the same file is sent, not packed again.

**The password is optional.** With one, the ZIP is encrypted with AES-256; 7-Zip, WinZip, Keka and others open it without the panel, the ZIP viewer built into Windows
doesn't. People choose it, with at least 12 characters because the format makes guessing cheap, or let the panel make one. Older files keep the password they were made with; the panel remembers which. Without one anybody who gets the file can
read the site and its database; the panel says so, above all before it is sent somewhere.

**Written by the panel** as a stream in the format WinZip published (AE-2), with Go's own cryptography, so nothing else has to be installed. This version leaves out the CRC
of each file, which would tell what is in a short one. With a password set, a restore refuses files and links that aren't encrypted.

**Costs.** Every ZIP is a full backup: more storage, more transfer, no shared data between days. Names and sizes of the files inside can be read without the password.
So snapshots stay the default. The same rules for how many to keep apply, in each place.


**How it moves.** One sealed unit without a network packs into a folder that only root can enter, another one without sight of the site sends the file. It is packed on
this server first, also for a target far away, so it needs that much free space for a moment; the panel stops while 1 GB is still free. In a target far away the files lie in
`zip/<site>/`, apart from the repository of restic. On this server they are in `/var/lib/bulwarkcp-backups/.zip/<target>/<site>/`, outside of every repository, because
restic has a whole repository in reach while it reads a site. If a target has a disk of its own, that folder needs one, too. Files the panel didn't make are neither listed nor deleted. REST targets take no ZIP, because they speak only the language of restic.

**Restoring.** The panel compares the whole file with the checksum of the backup before it touches the site, then unpacks it as the user of the site, like a snapshot.

## Limits and questions

**A restore can't fill the disk.** A snapshot or ZIP can hold far more than it seems to. What it unpacks to must fit into the free space, of which 1 GB stays free, and into what is left
of the storage of a customer. Over the live files, their size comes on top, because most of them are replaced. A copy that is only needed for its database dumps may be as large
as the site, too, because it is deleted again. A download from a target ends at the size the backup had.

**Asking again.** A second target that is new, and a plan that sends ZIP files without a password off this server, need a confirmation like the changes that lose backups. So does the download
of a ZIP.

**The name of a deleted site.** Snapshots belong to a name. Customers can't take a used one. For an administrator who does, the panel hides snapshots that are older than the new
site. On a new server no name is used yet, so the backups of a lost server show up there.

**Updates meanwhile.** A restore and an update of packages wait for each other. Such an update can make systemd replace itself, and that would end the restore halfway.

## What stays open

- Names and sizes of the files in an encrypted ZIP can be read without the password. The format has no way around it.
- During a snapshot to a target on this server a site can copy parts of the encrypted repository into its own backup. They are useless without the password of the target.
- A site with very large or sparse files can hold up the nightly backups of the others, for at most 4 hours. Memory and disk stay within their limits.
- ZIP files of a site that is deleted for good stay at the target, like its snapshots.
