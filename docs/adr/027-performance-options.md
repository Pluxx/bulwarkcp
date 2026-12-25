# 27. Performance options

**Status:** accepted. The server side is built.

**Rule.** Every option is off by default. While it is off there is no process, no package, no reserved memory and no line in the site's config.
Options belong to a site or to the database server, and the panel says next to each what it costs.

**Profile of a site** (`performance`), only for PHP:
| | Save memory (default) | Fast |
|---|---|---|
| PHP processes | start when needed, end after 20 s | start when needed, end after 5 minutes |
| Quiet site | PHP stops after 3 minutes and loses its compiled code | PHP keeps running with its compiled code, also after a restart of the server |

Fast doesn't use `pm = dynamic` with a spare process. The spare one saved 3 ms on a tiny page, but dynamic starts further processes only once a second:
ten visitors at once waited 500 ms instead of 105 ms. FrankenPHP is always one process, so there only the second row changes.

The limits for memory, CPU and processes stay separate settings. The panel suggests values for the size of the server but never changes them
by itself, and a customer stays within the limits of their account.

**Page cache** (`page_cache`), in nginx, because it runs already. Varnish and Vinyl Cache would be one more server with memory of its own; their advantage,
clearing by topic, matters to few sites on one server.
- One cache for each site in a folder that only nginx can read. Its zone exists only while the option is on: 1 MB of memory for about 8,000 pages,
  and a limit on disk. The limits of all caches of a customer count as used storage, however full the caches are. nginx also drops pages when less than 256 MB
  of the disk is free.
- Kept: GET and HEAD answers with status 200, 301 or 404, for a short time that can be set. The app's `Cache-Control`, `Expires` and `Set-Cookie` win.
- Never kept, nor answered from the cache: requests with `Authorization`, sites with a password or an IP list, any request with a cookie that isn't on
  the list of harmless ones, and paths that the site excludes. A list of the *harmless* cookies fails safe: an unknown app is slower, never wrong.
- The same goes for known headers with API keys or sign-ins, known headers that change an answer (`X-Forwarded-Host`, `X-Requested-With`, htmx and the like), a
  port in the host name, an `Accept` that isn't empty or `*/*` and doesn't start with `text/html`, and the sign-in, basket and API addresses of common
  applications. nginx can only
  look for headers by name, so this list is one of the *harmful* ones: a site that signs people in with a header of its own has to answer with
  `Cache-Control: private`.
- While the site makes a page for everybody, it doesn't see the harmless cookies either, nor the visitor's address in `X-Forwarded-For`, `X-Real-IP`,
  `True-Client-IP` or `CF-Connecting-IP`, and gets the same `Accept` and a clean host name for everyone. Behind Cloudflare the cache would be useless if these
  headers switched it off. The country that Cloudflare reports is part of the key.
- An answer is kept only as HTML, CSS, JavaScript, XML, plain text, image or font. `private`, `no-store`, `no-cache` and `Set-Cookie` also win over
  `X-Accel-Expires`. JSON is never kept, because an API may sign people in with a header of its own. Nor is an answer with a length of 5 MB or more, or the answer
  to a GET with a body.
- The cache pauses, and nothing of it is in the config, while the site is offline, has a password or an IP list, or its nginx snippet uses `allow`, `deny`,
  `satisfy` or a variable that isn't part of the address. The API says which (`page_cache_state`).
- The key has scheme, method, host and full address, and the scheme that a proxy in front reports. Unknown host names never reach a site, so they can't fill
  the cache.
- While a page is renewed, one request goes to PHP and the others get the old page. There is no `cache_lock`: visitors of a page that sets a cookie would wait for
  each other, which cost two thirds of the requests per second. After clearing, several visitors can therefore ask for the same page at once.
- A page that became private isn't replaced, so busy visitors would get the old one for ever. The timer that stops quiet PHP therefore deletes pages that are over
  for 2 minutes: an old page is gone 2 to 5 minutes after its time.
- nginx counts an answer without a length only when it is complete. The same timer restarts the site's program when its cache is 1 GB over twice the limit. Until
  then, and with a proxy's target that isn't a program of the site, such an answer can fill the disk. A site can do that with files of its own, too.
- Every site has some 20 variables in nginx. nginx then warns that it "could not build optimal variables_hash", also with one site; it only uses larger buckets.
- Cleared after a deploy, a restore, a database import, a restart, an update of WordPress, a change of settings or of files in the panel, and with a button.
  The whole cache of the site goes: free nginx can't clear by topic. It is cleared again 3 s later, because a page that began before may arrive after.
  A page that takes longer than that can stay until its time is over.
- The site itself asks by connecting to the socket in `PAGE_CACHE_SOCKET`: `fclose(stream_socket_client('unix://' . getenv('PAGE_CACHE_SOCKET')));`. systemd
  listens, so no process waits. It starts a helper that runs as nginx's user in the limits of the site, reads nothing from the site, and ends after 3 s.
  A watched file was no choice: the site could put a link in its place.
- The header `X-Cache` tells hit, miss or bypass.
- Not covered, so the site has to send `Vary`, or exclude the path: pages that differ by language, device or address of the visitor without saying so. Changes by
  SFTP or in the database show after the time is over. A page with a long `max-age` of its own is kept that long.

**Named groups in a snippet**, such as `(?<name>…)`, are refused since the review of this cache, with or without it. nginx makes a variable of the name, and that
one replaces its own in the configs of all sites: one called `http_authorization` hid the sign-in of the visitors of every other site. `$1` to `$9` do the same
work. A site that has such a snippet already runs on, but the next change to it fails with that message and nothing changes; other sites aren't affected. It
can still be suspended, because nginx gets no snippet then. Its old config stays loaded until the snippet is corrected or the site suspended.

**Database memory** (`/database-memory`): small (default, 128 MB, no config file), medium (an eighth of the server's memory, up to 4 GB) or large (a quarter, up
to 16 GB), for each database server on its own. The API names the numbers before. A profile that brings nothing on a small server isn't offered. The database
server restarts for it, so the panel asks first. The agent then asks the server for the size it really uses, and goes back if it doesn't start or another config
file wins. Only `innodb_buffer_pool_size` or `shared_buffers` changes.
`pg_upgradecluster` of Debian doesn't copy the panel's file to a new major version of PostgreSQL, so that one starts small. The panel doesn't run this upgrade,
and refuses to choose between two clusters: remove the old one, then set the profile again.
When the agent starts and the size is more than half of the server's memory, because the server became smaller, it goes back to small, so that the database
can start.

**Copies** of a site, staging included, start without these options.

**Built, measured and removed:** `opcache_static`, PHP that never looks whether its files changed. A page took 53 to 72 ms of processor time without it and 55 to
82 ms with it (513 files), and an edit by SFTP would have stayed invisible.

**Not built:** Brotli (an extra module for a small gain) and Vinyl Cache (above). Both can follow when somebody needs them.

**Proof.** The scenario checks that nothing personal comes from the cache. Requests per second, time to first byte and memory were measured with each option
off and
on, in turns, on the front page of a new WordPress in a VM with 2 processors and 3 GB, which shared its host with other work:
| Option | Off | On | Cost |
|---|---|---|---|
| Page cache | 12 to 23 requests/s, first byte after 67 to 150 ms | 8,800 to 10,400 requests/s, 0.4 ms | 2 MB in nginx, the pages on disk |
| Fast, first page after a quiet time | 506 to 560 ms | 68 to 94 ms | 34 MB for each site at rest instead of 0 |
| Fast, under load | 29 requests/s | 25 to 30 requests/s | no gain |
| MariaDB large, reads over 460 MB of rows | 18,100 to 20,800 reads/s | 30,600 to 36,800 reads/s | 536 MB instead of 210 to 290 MB |
| MariaDB large, WordPress page | 60 to 108 ms | 57 to 70 ms | no gain, its data is small |

An option that shows no gain is removed again.
