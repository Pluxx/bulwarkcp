# 37. Repair
People change files of the panel by hand, stop services or restore half a server. Until now they found out when a site broke, and the way back was to save the settings of each
site again.

**Decision.** `system.check` and `site.check` compare the server with what the panel would write now. System, Repair and `bulwarkcp repair [--fix]` show the result and put it right.

- **One source.** A site is compared with the files that `site.apply` renders and the units it starts, the server with the files of `setup`. Nothing keeps a second list of contents, so a new feature is covered at once.
  Only the rights of folders are listed again.
- **The look changes nothing** and is stored before a repair starts, because a repair overwrites changes made by hand. The panel refuses a repair whose last
  look is older than 10 minutes or was a repair itself, and asks to confirm the identity again.
- **The repair is the normal way:** the steps of `setup` and `site.apply`. Afterwards everything is compared again; "fixed" is only what is really gone from the list.
- **Not repaired, only shown:** the firewall, SSH, a missing system user, a missing folder of a site and a missing database. An empty folder or database would hide that data is lost, and a new user has
  another number than the files.
- **PHP that doesn't run is fine,** as it starts with the next visitor. So is an app without code, and an optional part that is switched off.
- **Each site gets a job of its own under its lock,** so a repair can't bring back a site that is just moving to the trash. One that fails doesn't stop the rest. The report changes with each of them.
- The command line puts right the server itself, since the worker may be what is broken. The sites are for the worker, which runs again then.
- **A folder of root that a site could write to** loses the links in it before it gets its rights back: nginx and logrotate would follow them as root.
- No schedule: a look costs reading, but nobody wants an alert about a file they changed on purpose.
