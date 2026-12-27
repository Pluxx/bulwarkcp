# 38. Errors, search in logs and slow parts of a site
Nothing runs for these but an hourly job, and that only with the feature `errors` on. All reading has limits of bytes and time; at a limit the answer says `cut`.

- **Search in logs** goes from the newest line backwards, also through the rotated files, and stops at 256 MB or 8 seconds. Without filters the log page
  reads as before. nginx logs full addresses, so an address is searched as nginx writes it; only the spelling of IPv6 is made equal.
- **Slow pages** come from the time that nginx logs for each request, counted by path without query. WebSockets, large downloads and requests that last
  like an event stream are left out. The log doesn't mark event streams, so that is a guess by name and time.
- **Errors** are read from nginx's error log and the journal of the app, its workers and its cron jobs, by a process of its own without network. Mistakes
  of visitors (404, refused files) and PHP notices don't count. The same error in another release is the same error, because names of releases and
  temporary files are folded.
- **Masking** happens before anything leaves the agent: values in quotes, addresses, emails, numbers, IDs, tokens and passwords. A name of a person or
  another plain word without quotes can't be told from the words of the program and stays. So the overview can hold personal data: who sees it is who
  may read the logs of the site, and it is deleted after 30 days.
- **Limits:** 24 hours back at the first look, 30 days kept, 500 different errors per site: for a new one the oldest that is done goes, then ignored, then
  open. Visitors can get their words into messages, so one line of code has ten different open messages at most (20 for errors without a place), also
  over all looks; the rest counts as "(many different messages)". Marking them as done or ignored makes room for new ones. What is fatal or has a place comes before the rest when one look finds too much.
- **Alerts** come for errors that were never seen before (not for warnings), one per site, not for the first look, and close when none is open. "(many different
  messages)" counts as new when it was done and opens again, because a new error can be among them. While one is
  open and unread, more errors send nothing, or a visitor could cause a message each hour. They name the count, not the message, because visitors can
  have words in it. Switching off deletes the errors and the alerts.

**Slow queries** are recorded for up to four hours, for administrators only.
- The state is a file, and a small unit ends the recording: at its time, or when the database server has collected 32 MB, because neither has a limit of
  its own. It lives only as long as the recording. The agent starts it again after a restart of the server, and removing the package ends it.
  Less than 1 GB free: no recording.
- **MariaDB** gets a log of its own, deleted at the end, and its settings from before. A connection that is open already keeps its old settings, so the
  processes of a site that keep their connection are seen only after they reconnect. Only slow queries count.
- **PostgreSQL** counts with `pg_stat_statements`. Its log was the first try and is no good: it has the values, can't be cleaned while logrotate copies it,
  and speaks the language of the server.
  - PostgreSQL loads it only when it starts. The first recording does that after a question, never the installation. Libraries that were loaded before stay.
    If PostgreSQL doesn't start with it, the file goes away and it starts as before.
  - The setting that loads it is in `conf.d` only during that restart. Otherwise the panel would decide for good what PostgreSQL loads: a library added
    later would be missing, and one uninstalled later would stop the next start. So the library stays, counting nothing, until PostgreSQL restarts, and
    the next recording asks again. The agent cleans up at its start when a crash left the setting there.
  - The panel refuses before the restart when a config file has a mistake, when `ALTER SYSTEM` or a later file sets `shared_preload_libraries`, or when
    somebody uses `pg_stat_statements` already, because a recording deletes what was counted.
  - The view is in the database `postgres`, which is closed to other users, in a schema of its own. It is emptied before and after a recording. Queries
    that still run at the end are missing.
  - It has room for 1000 queries and forgets the rare ones first, so many different ones could hide a slow one. The unit therefore copies the slow ones
    every ten seconds, 500 at most, those with the least time go first. One that comes and is forgotten between two copies is missing, and the report
    doesn't say so: the spec has no field for it.
  - A restart of PostgreSQL ends the recording. The report has what was copied until then.
  - A query is shown when its slowest run was slow enough; count and total are those of all its runs that weren't forgotten.
  - When another setting keeps the statistics on, stopping fails and the report says that it still records; the unit tries again.
- Every value becomes `?` before the report leaves the agent, also in texts of `pg_stat_statements`, which keeps values in rare cases. Queries of the
  administrator and of dumps are skipped.
- A user of a database can write text into its queries that looks like another entry of MariaDB's log. The report is a hint, not evidence.
