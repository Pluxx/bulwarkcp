# 35. A secret address for the panel
On a server open to everybody, scanners found the panel within minutes, because certificates are listed in public. One visitor read the code of the sign-in page and
then tried its addresses for 40 minutes. Another name for `/login` would not have helped: the code names it.

**Decision.** Settings, Access, the installer (`--secret-address`) and `bulwarkcp entrance` offer an address with 100 random bits. Opening it leaves a cookie and leads to
the panel. Everybody else gets the 404 page of an empty nginx, for every address. New servers have it from the start (since 0.1.33;
before, it was off); an update changes nothing on servers that exist.

- **It is no protection of its own.** The address can leak through a shared link, a history or a screenshot. Passwords, second factor and limits stay as they are.
- **Nobody can lock themselves out.** The SSH tunnel and the updater don't pass through nginx and aren't asked.
- **Still answered without the cookie:** webhooks (`POST /api/hooks/`), which prove themselves, requests with a valid API token, and while AI agents are switched on their
  endpoint and the pages that describe how to connect. These show somebody who asks for exactly them that a panel is here.
- **nginx writes the 404 itself** (`X-Accel-Redirect`), so length, compression and headers are those of a real one.
- **Not covered:** port 844 of LDB, the 502 of nginx while an update restarts the panel, and the plain 400 for a header with control characters. The last two show that some program answers, not which.
- The secret is stored encrypted, and the cookie holds only its hash. It stands in the address, so nginx writes it to its own log, which only root and the group `adm` can read. A new
  address ends the old one in all browsers. Links for invitations and new owners contain it.
