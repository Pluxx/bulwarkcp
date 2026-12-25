# 024: Requests by domain

**Decision.** The run that already reads new lines of each access log once a minute also counts them by domain. There is no second reader, no
process, no change to nginx and no script in the page.

**Stored** are requests, status classes, bytes and time in steps of 5 minutes for two days and of an hour for 90. A step without requests takes no
row. The graph gets at most about 600 points, summed by the database.

**Domains** are those of the site's settings. A wildcard counts as one, everything else as "other names", because visitors can send any name
and would fill the table.

**Limits.** Requests that nginx answers without a site's log don't show up. While the feature is off, nothing is read or stored. When it is switched on, the lines
that are still in the current access log are counted under their own time. Counting takes about 2 µs
for each request.
