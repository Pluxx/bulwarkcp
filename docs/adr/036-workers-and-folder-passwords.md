# 36. Workers, passwords for single folders, own error pages

**Workers** are commands that run all the time, such as the consumer of a queue. Each is a systemd template of the site, `bulwarkcp-site-<site>-worker-<name>@N`.
- Same user, sandbox, slice and capability as scheduled commands (ADR 030), so a website that was taken over can't look into them. The unit is readable by root alone.
- Together they may not take more memory than the site has. Each process has its own limit on top of that of the site.
- systemd starts them again after every end, with pauses from 1 second to 2 minutes, and never gives up. It counts normal ends, too, so `bulwarkcp-idle.timer`, which
  runs anyway, resets the count of workers that have been up for 30 seconds. Both supported systems have a systemd with these pauses (254 or newer).
- A change of the site doesn't wait for them and doesn't fail because their program ends. It fails when the program isn't installed or systemd refuses the unit.
- They restart after a deploy, a rollback, a push, and a change of variables, PHP version or command. While the site is suspended, in maintenance or in the trash there are no units.
- A copy of a site starts without them, because they would take work from the queue of the original.

**Passwords for single folders** (`protected_paths`). Without paths the login holds for the whole site, as before. nginx decides by variables:
- What counts is the path that the visitor sent, and every path that a rewrite or an error page makes of it. Case, `/index.php/admin`, `/admin;x` and `/admin.json` make no
  difference. `/adminer` and `/admin-x` are other folders.
- Once a request has come to such a folder, it asks to the end. Without that, `error_page 401 = /index.php` in a snippet ran PHP without a password after a rewrite. A named
  capture in a `map` remembers it, because nginx has no other variable that survives an internal redirect and can still change.
- An app gets the address as it was sent and may read it as another path than nginx. Addresses that browsers never send (`/../`, `//` at the start, backslashes, codes
  inside codes) and the headers `X-Original-URL` and `X-Rewrite-URL` therefore always ask.
- The folders are matched in `$request_uri`, too, with every character plain or as a code. For a broken request (two `Host` headers) nginx runs `error_page 400` of a snippet before
  it has looked at the path, so `$uri` never holds the folder, but the app still gets the address. `$status` is no help: `error_page 400 = /index.php` empties it.
- nginx reads at most 4096 characters at once, so a path may have 15 folders and 120 characters.
- The page cache stays on for the other pages. Requests for these folders neither fill it nor get anything from it.
- **Not covered:** other addresses that an app gives to the same content, such as `/?page_id=5`, a second route, a link in the file system or other spellings that a CMS accepts
  (`/ädmin` for `/admin`). A password for the whole site has no such gaps.

**Error pages** are HTML files of the site for 403, 404, 500, 502, 503 and 504. nginx looks for the file at the moment of the error, runs no PHP, keeps the code, and falls back to its own page.
- They are public, also on a site with a password or an IP list. That is why only `.html` files outside hidden folders are accepted.
- 500 and above also replace what PHP sends with that code, because a crash leaves an empty page. This is off while PHP shows errors. A 403 or 404 of the app always stays.
