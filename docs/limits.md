# Known limits
- The benchmark measures the disk of `/var/tmp`. Sites on a disk of their own may be faster or slower (ADR 020).
- A program of the benchmark can write at most 4 GB to one file, but there is no limit for all its files together. A broken or manipulated download
  could fill the disk until the run ends, after an hour at most.
- The program of a site can find out the names of the other sites, but nothing of their content, domains or settings: each is a user in `/etc/passwd`,
  and services, sockets and control groups in `/run`, `/sys/fs/cgroup` and `/proc/net/unix` have the name, too. Name sites so that others may know it.
- A site can occupy a free port and so keep an app or database of another site from starting (ADR 008).
- Whoever knows an e-mail address can keep browsers the panel doesn't know yet from signing in to it with a password, by guessing on and on.
  Known browsers, passkeys and the SSH tunnel aren't affected. A count per address would let an attacker with many addresses guess faster.
- 300 password sign-ins a minute from 15 or more networks use up what the panel checks for strangers, for every account and for invitations.
  Known browsers, passkeys and the SSH tunnel go on.
- Whoever has a password and guesses codes can keep the owner from using codes in unknown browsers, for up to a day at a time. A passkey, a known browser,
  the SSH tunnel or `bulwarkcp unlock` gets around that. A known browser that guesses is locked just as long, but alone. Through the tunnel a lock lasts
  30 minutes at most, so somebody with access to the server and the password can try two codes an hour.
- While codes are guessed, the panel refuses to reset the second factor, because the password would then be enough to set up a new one. The
  alert about it can't be dismissed: only a new password closes it, even if the person only mistyped. For somebody who can't sign in any more,
  `bulwarkcp reset-2fa` on the server also replaces the password.
- The alert about guessed codes goes to the channels and to admins. The person themselves sees it in the panel only, after signing in.
- Failed sign-ins above 60 a minute, and the same for passkeys and for other calls of strangers, aren't in the audit log one by one. One entry a minute says how many are missing;
  a restart of the panel within that minute loses it.
- The filter for secrets in AI requests misses very short passwords and ones in plain sentences, `user:password@host` when the password looks
  like an ordinary word, some lines of `.pgpass` and `.netrc`, and quoted values over many lines. The log check doesn't depend on it: it sends only counts.
- The LLM Module was never tried with a real key of any provider, only with stand-ins. A server of your own counts as free, so the budget doesn't limit it.
- The LLM Module can reach every port of the DNS server and of your own AI server, because systemd filters addresses only. If one of them is this server, that includes its
  databases, which still ask for a password (ADR 029).
- Guessed SSH passwords from the server itself, for example by a taken-over site, are never banned, because a ban of the server's own address would cut off the server. Use keys only.
- We couldn't confirm what Mistral and DeepSeek do by default with data from their API; the panel says so before you agree.
- If the address behind the name of your own AI server changes, save its settings again, because the module may reach only the stored address (ADR 029).
- An answer of the AI starts only if the most that it can cost still fits into the month's budget, so a small rest stays unused. The share of a person who is no owner
  is compared with what they used before, so their last answer can go past the share, but never past the budget.
- Mistral lists no price for text of Mistral Small 4 that comes from its cache. The panel counts it in full, so the real bill can be lower.
- The LLM Module itself says what a request cost. A manipulated module could name less and so get around the budget; set a limit at the provider, too.
- A key that somebody saves in the same moment in which the LLM Module is removed can stay stored, encrypted. Removing the module again deletes it.
- Whoever installed an older version of the LLM Module after a removal gets an older signed one, if the file is still around: the server doesn't remember which version it had.
- After another provider, region or model is chosen, earlier conversations can only be read.
- The limits of the log check are estimates from made-up numbers. One successful request for a secret file is reported only if most similar requests to that site were
  refused. Up to 5 minutes between two planned checks can be missing. A site that floods its error log uses up what a check reads of all PHP errors; the result then says that it
  isn't complete. A check started by hand doesn't ask the AI and closes no alert (ADR 028).
  Tried with Ollama and a very small model (qwen3 1.7b): it works, but its drafts can be wrong ("every night" became Monday to Friday). Use a larger one.
- An app connected to an agent has to be connected again if the agent is paused while the app renews its access.
- When an AI suggests a value for an environment variable, the person who approves it sees that value.
- If an agent is paused and resumed while a change of it is being approved, the approved change can still get through.
- CrowdSec doesn't ban addresses of private networks, which its own rules leave out.
- An alert closes by itself when its cause is gone; nobody can dismiss one by hand. If two people save the same settings at once, the last one wins in some forms.
- After a restart of the worker, or after requests by domain are switched off and on, the visitors of the running hour can be too low. Disks behind LVM or ZFS can count twice in the disk activity.
- The panel remembers wrong passwords for 20,000 addresses, 5,000 through the tunnel. A larger flood makes it forget counts whose lock is over, so a guesser with many
  addresses gets somewhat more tries a day.
- The alert about guessed codes goes to the channels about once a day for each account; the panel always shows it.
- In log lines for the AI, a password in quotes that goes over several lines is hidden only on its first line. In text that comes in one piece, a line that opens such a quote can hide
  up to 60 lines after it.
- An AI agent needs a person for every new program: cron commands, the start command of an app and variables known to load code, such as `NODE_OPTIONS`. A variable of an app's own that
  holds a command isn't recognised.
- Fetching code, installing apps, the benchmark and backups to a storage can reach every port of the server's DNS resolvers, because systemd filters addresses only.
- A backup storage is refused only at loopback, link-local and metadata addresses. The server's own address in the LAN or on the internet stays reachable.
- Stacks from earlier versions are checked with Compose's own reading only at their next change.
- Once the agent's `audit.log` reaches 50 MB, entries go to the journal until logrotate runs, with only the operation, the person, a hash and the length, at most 20 a second. Refused
  requests are only counted then. Whoever controls the panel's own user can push old entries out in about 40 days, because at most 40 rotated files are kept.
- PostgreSQL dumps with commands of psql such as `\connect` are refused. psql before 16.10 or 17.6 has no mode for that; there only the sandbox protects.
- With access to files switched on, the AI may read docker-compose files. Passwords in them are hidden by the same filter as everywhere else.
- A running change of a site can't be canceled. It holds back other changes of that site until it ends or its time is up.
- Without access to all sites, people don't see the address of a backup target, but the output of a backup job of their sites can name it.
- A program on another port of `localhost` can sign you out by planting cookies. Signing in again works.
- After "Load older jobs" the list of jobs loads all its pages again when a job changes. Leave the page or load it anew if that takes long.
- Accounts with access to single sites see which services the server runs, but not their settings.
- Backups made by an early version don't name their target. The bin for deleted sites doesn't show whether a site was paused. A canceled deletion of a stack is shown as failed.
- The signing key of the panel's repository can't be changed by an update; that takes a new installation of the repository file.
- Node.js, Composer and WP-CLI are updated with a button, not by themselves.
- FrankenPHP comes from a repository run by one person; WordPress offers only weak checksums (ADR 010, 011).
- A site that stops or starts slowly can hold back other changes of nginx for about 90 seconds.
- Not supported: GitLab signing tokens, Bitbucket Data Center.
- After sshd moves to another port, the firewall keeps the previous one open until the rules are confirmed again, so that nobody is locked out.
- If the page's own frame can't be loaded, SvelteKit's plain error page stays empty, because Trusted Types block it.
- Translations were made by an AI model and not yet read by native speakers. Alerts by email and chat, the setup in the terminal and output
  of commands stay in English (ADR 015), and so do errors of single nginx rules, of policies for agents and of the root agent, and log lines
  that start with a name.
- The terminal of a site forgets its history and home folder when it closes, on purpose (ADR 016). A folder that the website can write to
  stays risky: a program started there may read settings that the website planted.
- SSH for sites opens a shell only: no `ssh host command`, no rsync and no VS Code. Its keys belong to the site, so remove those of a person who
  leaves (ADR 022).
- Countries go by where a network is registered; a VPN gets around the block (ADR 014).
- The storage limit of a customer stops uploads and new sites, but SFTP and the sites themselves can write past it; an hourly check then alerts
  the owner (ADR 023).
- Backups cover sites and their databases, not Docker stacks and not the panel itself.
- Through an SSH tunnel LDB opens on port 8444 of the same address as the panel. For tunnels to two servers at once, use `localhost` for one and `127.0.0.2` for the other.
- A page cache can't know that a page differs by language, device or address unless the site says so. An answer without an end can fill the disk for
  up to 2 minutes; a proxy's target isn't stopped at all (ADR 027).
- If a link in a site's folder is replaced while a backup runs, that link can be missing after a restore. The restore says how many it left out.
- A restart of the panel lifts the locks for guessed codes of known browsers and of the tunnel. Those for strangers stay.
- Cookies belong to a host name, not to a port. Through the tunnel every program on `localhost` of your computer receives those of the panel; open two panels as `localhost`
  and `127.0.0.2`.
- Never tried: arm64, FrankenPHP with Laravel, a real mail provider, real DNS providers, and Google Drive and OneDrive with a real account (only
  with stand-ins).
- Scheduled commands that were missed while the server was off aren't made up. A site can't have daemons of its own, such as queue workers,
  except as a Node.js app or a Docker stack.
- A PHP update that is set back reopens the holes it closed (ADR 013).
