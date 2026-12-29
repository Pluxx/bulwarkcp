# 47. Sign in to WordPress with one click (proposed, not built)

**Goal:** a button in the panel opens the administration of WordPress as an administrator, without a password. It is a second way past the sign-in of a website, so it comes only after a
run against a real WordPress in a test VM.

**What an attacker would try, and the answer**
- *Guess or reuse a link:* 32 random bytes, valid for 60 seconds, once. The site stores only the SHA-256, compares with `hash_equals`, and uses the link up with a single `DELETE`
  that has to hit one row before a session starts, so two requests at once can't both win.
- *Read it from a log, a cache or the referrer:* the panel sends it with a POST form in a new tab. The Content-Security-Policy of the panel therefore names exactly the main domain of that
  site as `form-action`. The answer is `no-store` with `Referrer-Policy: no-referrer` and leads to `/wp-admin/`.
- *Listen on the way:* only for sites with a certificate, only to `https://` and the main domain. Never to an address that WordPress or the site names.
- *Get more rights through the panel:* only people who may change the files of the site (`developer` and up, with access to it); they could make themselves an administrator anyway. Viewers,
  API tokens and AI access can't. The panel asks for the identity again and writes to the audit log for whom. The panel chooses an existing administrator and creates none.
- *A site that was taken over:* sees only a link to itself. It learns no address, session or name of the panel, and the answer of its WordPress is untrusted text for the panel.
- *Leave a door behind:* the small file that takes the link (`wp-content/mu-plugins`) exists only from the click to the sign-in. The agent, not the site, removes it after a minute at the
  latest and with every start, also where the code of the site is locked. It is left out of backups, copies and staging. Without a waiting link it does nothing.
- *Send somebody a link to trick them into a session:* the link has a value only for people who may sign in there already; the session is on the domain of the site alone.

**Not solved by this:** plugins for a second factor may be skipped, because the sign-in doesn't pass the form. The button says so. Multisite, a hidden `wp-content` and WordPress in a
folder that is a link are refused.

**Open:** whether an application of its own under `wp-content` is needed at all on sites with releases (Git deploys), where the folder changes with each version.
