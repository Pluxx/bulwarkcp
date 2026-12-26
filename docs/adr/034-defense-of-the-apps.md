# 34. Defense that works with WordPress, TYPO3 and Symfony
Each rule was tried on real installations first (WordPress 7, TYPO3 14.3, Symfony 8). What breaks an app or needs an exception for each site was left out.

- **PHP in WordPress folders.** TYPO3, Symfony and Drupal have a start file, so nginx runs nothing else. WordPress has no such rule: plugins have files that
  browsers ask for. Everything else below `wp-content` (uploads, caches, languages, files next to them) never runs by its address.
- **Sign-in forms.** nginx counts sent forms (every method but GET, HEAD and OPTIONS) to the paths in `login_paths`, each site for itself. Visits of the page don't count. Counting error codes instead
  would hit visitors: Symfony answers a form with mistakes with 422, and a missing picture is a 404. `/index.php/login` counts like `/login`, because frameworks treat them alike.
- **PHP requests at the same time.** Only requests that reach PHP count, 100 for each visitor and site, or twice `max_children`. A lower limit for all requests broke pages: a
  browser asks for 60 files at once over HTTP/2.
- **One visitor** is an IPv4 address or the first half of an IPv6 address, because a single visitor has all of the second half.
- **Table of connections.** The kernel gives a server with 1 GB room for 8192 connections, which a simple flood fills. `bulwarkcp-agent setup` raises this to 64 for each MB
  of memory, at most 2 % of the memory when the table is full. It never lowers it.
- **Known holes.** For Composer projects the panel reads `vendor/composer/installed.json` (or `composer.lock`) as the site user and asks packagist.org, where `composer audit`
  asks, too. It sends the names of packages that come from there, never those of private packages. Off by default. The list is untrusted: names are checked, links must be https.
- **Existing sites** keep their settings. The security report offers the rules for WordPress with one click. A limit that somebody has set, also 0, stays.

The list of packages belongs to the site, so only 1000 packages and 200 holes of a site are read, one entry after the other.

Not covered: sign-ins through other addresses of an app (the login block of Drupal, `login_status` at any backend address of TYPO3; both apps count failures themselves), attempts spread over thousands of addresses, WordPress plugins (their list of holes needs an account), TYPO3 without Composer, and what a site behind a proxy
such as Cloudflare sees: there many visitors share an address.
