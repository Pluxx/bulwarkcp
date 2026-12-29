# 43. Updates, savegames and settings files of catalog apps

**A recipe names exact images**, so a stack never changes by itself. New versions come with an update of the panel. The panel compares the images in the stored Compose file with those of today's recipe and offers the newer one.

**An update renders the stack again** with the stored answers, passwords, ports, limits and variables. A port that is new stays closed until somebody opens it. Then it goes the way of every other change: backup, start, wait until the app is healthy,
otherwise back to the version before, with the data of the backup. Without a backup plan only a person can start it, and only the version goes back.

**Automatic updates are off by default.** They need a working backup plan and take small steps only: the same major version, for versions below 1 and for MariaDB and ClickHouse also the same second number. A big step, a missing backup or a failure becomes an alert.
A version that failed isn't tried again by itself.

**Savegames.** The recipe says where the world lies; the name of the uploaded file is never used. The upload waits in a folder of root. A helper checks and unpacks it as root of the stack's own user namespace, next to the volume, while the game runs. The game only stops
for renames. The world from before waits until the game is healthy with the new one. Refused are links, special files, paths out of the ZIP, duplicates, and more data than the disk has room for. No path may lead through a link, because containers can create them.

**Settings files.** Only the files that the recipe names, up to 1 MB of text. Reading asks for the password again, because they can contain secrets. Saving needs the version that was read, so nobody overwrites a newer one.
