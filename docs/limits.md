# Known limits
- The repeated measurements use the disk of `/var/lib/bulwarkcp` and go around the memory of the server, but not that of its host. Read speeds can therefore look better than the disk is;
  the response times of writes tell most. A measurement waits for backups, restores, installations and the benchmark, but not for a busy site.
- The benchmark measures the disk of `/var/tmp`. Sites on a disk of their own may be faster or slower (ADR 020).
- A program of the benchmark can write at most 4 GB to one file, but there is no limit for all its files together. A broken or manipulated download
  could fill the disk until the run ends, after an hour at most.
- The program of a site can find out the names of the other sites, but nothing of their content, domains or settings: each is a user in `/etc/passwd`,
  and services, sockets and control groups in `/run`, `/sys/fs/cgroup` and `/proc/net/unix` have the name, too. Name sites so that others may know it.
- Locked code is locked for the website, not for jobs: cron jobs, scripts of a Composer update, and updates, switching and deleting of plugins in WordPress may write the whole app folder. If the website is taken
  over, code that it leaves in its writable folders can run in such a job and change the locked code. A Composer update empties the compiled caches first,
  but TYPO3's `config/system/additional.php` runs in every update if `config` is writable (ADR 039).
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
- Bans leave out the server's own addresses, or they would cut it off. That is why sites and stacks can't reach SSH on this server, not even for Git over SSH.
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
- Fetching code, installing apps, the benchmark and backups to a storage reach the DNS resolvers of the server although they may be in a private network. Backups can use every port there, because systemd filters addresses only.
- A backup storage is refused only at loopback, link-local and metadata addresses. The server's own address in the LAN or on the internet stays reachable.
- Whoever took over the panel's own processes can use the test message of the mail feature to find out which ports of other servers are open. It never sends the password without TLS.
- Stacks from earlier versions are checked with Compose's own reading only at their next change.
- Once the agent's `audit.log` reaches 50 MB, entries go to the journal until logrotate runs, with only the operation, the person, a hash and the length, at most 20 a second. Refused
  requests are only counted then. Whoever controls the panel's own user can push old entries out in about 40 days, because at most 40 rotated files are kept.
- PostgreSQL dumps with commands of psql such as `\connect` are refused. psql before 16.10 or 17.6 has no mode for that, so nothing is imported until the server is updated.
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
- If somebody moves sshd to another port by hand, the firewall keeps the previous one open until the rules are confirmed again, so that nobody is locked out. A move under Security, SSH closes it with the confirmation.
- The panel knows administrators from the accounts of the server and the plain rules of sudo, without aliases. Keys that a program gives to sshd, such as OS Login of Google, aren't counted, so there the
  panel can refuse to switch passwords off. A rule in a Match block for certain addresses is reported, but not judged.
- New ports for SSH have to be below 1024, because any program can listen on a higher one while sshd restarts. A server that has a higher one keeps it, and a small program in the kernel lets only root
  listen there. Without BPF in the kernel, a site could still keep sshd from starting there, but not answer in its place. The panel takes 1024 as given: if somebody lowers
  `net.ipv4.ip_unprivileged_port_start`, programs of sites can also take lower ports while sshd restarts, so keep it above the port of SSH.
- While a change of the SSH port waits for its confirmation, firewall rules can't be applied, because they could lock people out of the new port.
- SSH keys that work only from certain addresses (`from=`) don't count as a way in, because the panel can't know where people sit.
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
  the owner (ADR 023). With the feature for limits in the file system (ADR 033) they can't, except that several sites of one customer can go past it together until the next
  hourly count. A full site can still delete files, but saving one may need space that isn't there.
- Mail for sites has no queue: while the provider is down, messages fail and the site is told so. Without the panel's package, sites can't send this way (ADR 033).
- Backups cover sites with their databases and Docker stacks, not the panel itself.
- The check of a target reads the newest snapshot of each site that still backs up there as a restore would, but starts no site and loads no dump into a database. ZIP files, stacks and the backup of the panel aren't
  tried; the data of stacks is only part of the check for damage. While a check runs, other backups wait. The repository gets three hours, so a very large or slow one may never be checked to its end, and all sites together get three
  hours; the next check begins with the others, and until all sites
  fit into that time, the check counts as not finished.
- A backup of a stack stops its containers while the files are read, unless you switch that off; then a database or game world can be damaged in the copy. Volumes without a name aren't
  included. Restoring replaces the data completely: volumes that didn't exist at that time are emptied. A power cut in the short moment of the swap can leave some volumes new and others old.
- Modules: nobody checks a script that comes from others. It can't reach the server, but it can propose bad software for its stack. Backups of stacks weren't tried with cloud targets.
- Through an SSH tunnel LDB opens on port 8444 of the same address as the panel. For tunnels to two servers at once, use `localhost` for one and `127.0.0.2` for the other.
- A page cache can't know that a page differs by language, device or address unless the site says so. An answer without an end can fill the disk for
  up to 2 minutes; a proxy's target isn't stopped at all (ADR 027).
- If a link in a site's folder is replaced while a backup runs, that link can be missing after a restore. The restore says how many it left out.
- A restart of the panel lifts the locks for guessed codes of known browsers and of the tunnel. Those for strangers stay.
- At an IP address the certificate lasts about 6 days, so port 80 must stay open to everyone and an outage of the certificate authority shows sooner. Passkeys don't work there,
  so every account with a passkey needs an authenticator app as well. Strangers who guess a lot can keep out browsers that never signed in there, and after a move to a new address
  that is every browser. The way in is then the SSH tunnel, which always works. At an IPv6 address LDB can't be opened with one click.
- When the panel gets another address, everybody has to sign in again. Its last 10 names stay closed for sites until an owner gives one to a site; other programs that still use an
  old name, such as AI agents with a token, need the new one first.
- An uploaded certificate serves the panel only if an owner uploaded it or this system trusts its issuer. The panel can't know that of uploads from earlier versions, so the one in use
  stays, and others have to be uploaded again by an owner.
- Cookies belong to a host name, not to a port. Through the tunnel every program on `localhost` of your computer receives those of the panel; open two panels as `localhost`
  and `127.0.0.2`.
- Never tried: arm64, FrankenPHP with Laravel, a real mail provider, real DNS providers, and Google Drive and OneDrive with a real account (only
  with stand-ins).
- Scheduled commands that were missed while the server was off are made up only if they are set to.
- A PHP update that is set back reopens the holes it closed (ADR 013).
- The history of settings knows that a password or variable changed, but not its value, so nobody can go back from such a change there. Values of a site's variables, its logins,
  switched features, and the settings of AI, alerts and backups are only in the audit log. The history of a site ends when it is deleted for good (ADR 033).
  Settings of more than 64 KB are only compared, too. A site keeps at most 8 MB of each kind, and so do the stacks together: the oldest changes go first.
- Docker stacks have limits for memory, CPU and processes, but none for the disk: a stack can fill it.
- Updates of catalog apps arrive only with updates of the panel. An update without a backup plan can't bring back data that the new version has changed.
- Savegames can be loaded for Minecraft (Java and Bedrock), Factorio, Terraria and Palworld, not for Valheim, up to 4 GB. The panel only checks that the file looks like a world; whether it fits shows when the game starts.
- A stored token of a Factorio account can be replaced, but not removed. Without the name of the account it isn't used.
- Settings files: the panel doesn't check what is saved. If the app no longer starts, correct the file and restart it.
- Palworld, Valheim and Forgejo run with most of Docker's usual rights within their stack: the start script of Palworld can't stop the game otherwise, the SSH server of Forgejo needs them, and for Valheim fewer were never tried. The image of Palworld downloads the server from Steam.
- A log of a site is rotated early once it passes 100 MB, checked every two minutes. At most 100 such files stay, so a long flood shortens the 14 days that logs are kept.
- While a backup replaces the files of a site, the site is offline and its scheduled commands wait.
- The backup of the panel has the keys that sites use for their private Git repositories. Whoever took over the panel's own processes could send such a backup to a place of
  their own and read them. After a break-in, make new deploy keys.
- The firewall that a new server starts with stays off if somebody is connected through a port that it would close, or if the server runs a VPN. The setup says so.
- Lower limits of a customer reach a site with its next successful change. If that job fails, the site is marked as failed and keeps the old ones until its settings are applied again.
- A database row deleted before the update to this version can still give its number to one new entry; history and audit log then name both.
- A password for single folders protects the addresses below them, not other addresses that an app gives to the same content, such as `/?page_id=5` or a REST API. Only a password for the whole site has no such gap (ADR 036).
- Previews run the code of everybody who may push a branch, with copies of the site's files and, if chosen, of its database. Allow pushes only to people who may see that data. The panel replaces or leaves out the access to
  databases that it knows and recognises usual names of others; it can't find an address that a program builds itself (ADR 040). Redis on another server, queues, mail and payment services stay the ones of the live site.
- The way back after a deploy or an update of packages brings back the code, not the database. A migration that has already run stays.
- Updates of packages with Composer aren't possible for Drupal, TYPO3 up to 11 and sites from Git. If the agent is stopped in the middle, the site keeps the new packages without a check; the next update goes back first (ADR 039).
- Known holes in WordPress were never checked against the real list of Wordfence, only against made-up ones: that takes a key of your own.
- The overview of errors hides values, addresses and usual forms of secrets, but not every name in a sentence. A visitor can choose part of the text of an error (ADR 038).
- Slow pages name the address, not the function that is slow.
- Recording slow queries of PostgreSQL restarts it once, and again after each of its own restarts. The panel asks first. A query that runs only once can be missing in the list on a very busy server (ADR 038).
- Repair reports a changed firewall, SSH settings, and missing users, folders and databases, but doesn't touch them (ADR 037).

## VPN
- IPv4 only. Devices send IPv6 into the tunnel, too, where the server refuses it, so that nothing goes past it. Pages that exist only over IPv6 don't open.
- "Only this server" is for the official WireGuard apps. `wg-quick` on Linux, macOS and BSD and many routers would send the tunnel into itself: choose "All traffic" there.
- Behind a router or in a cloud network the public address isn't on the server itself. Devices reach the panel and the sites there by name (ports 80, 443 and 844) once you have entered that address under Settings, Public
  addresses of this server; an address that was only looked up doesn't count, and the page of the VPN says so. The first three IPv4 addresses are used. For SSH, devices use the address of the VPN, such as `10.77.0.1`.
  Files keep the addresses they were made with: delete devices added before a change and add them again. Other services at that address, such as those of another computer behind the same router, aren't
  reached by "Only this server" devices while they are connected. IPv4 only. If the name of the panel leads to a proxy such as
  Cloudflare, enter the address of the server in the settings of the VPN, because such a proxy doesn't pass it on.
- The panel opens the port in its own firewall only. If ufw or the firewall of your hosting provider closes it, open UDP 51820 there. The page of the VPN names ufw and other tables on the server; it can't see the provider's.
- While the VPN is switched off, its port is free for any program on the server. If one has taken it, the VPN moves to the next port, or, with devices in the list, says who has it.
- The page of the VPN only looks. If something on the server was changed by hand, any change on that page, or `sudo systemctl restart bulwarkcp-vpn`, sets it right again. That is also needed if you make the server a
  router by hand (`net.ipv4.ip_forward`, without NAT) while devices use its internet: until then only answers and published ports come in. Docker, libvirt and LXD need nothing.
- Switched off, the VPN keeps the key of the server as long as there are devices in the list, so their files work again later. Delete the devices first if the key has to go, too.
- After a move of the panel to another server, devices have to be added again: the key of the server isn't in the backup.
- Switch the VPN off before you go back to 0.1.36. That version can't change it and closes the panel for devices; the SSH tunnel works. The interface stays until the next restart, the rules also after it. They would only be in the way of a server that routes without NAT. This removes them: `sudo systemctl disable --now bulwarkcp-vpn-rules bulwarkcp-vpn; sudo rm /etc/systemd/system/nftables.service.d/40-bulwarkcp-vpn.conf /etc/bulwarkcp/firewall/vpn.nft; sudo nft delete table inet bulwarkcp_vpn`
- Private addresses are never blocked by fail2ban. Somebody who guesses passwords through the VPN is stopped by the lock of the account.
- Containers and servers with a kernel of their provider may have no WireGuard. The panel says so when you switch the VPN on.

## File trash and kept backups
- Only deleting in the file browser goes to the trash of a site. Files deleted over SFTP, by the website, cron jobs or a deploy are gone at once.
- The trash is emptied after 7 days and counts towards the storage of the site until then. It is in no backup, staging copy or deploy.
- A single file or folder can be restored from a snapshot backup only, not from a ZIP backup, and it can't be downloaded directly.
- A kept snapshot can still take the place of one day, week or month in the rules of the plan, as restic counts it.
- Restoring single files and keeping backups were tried with restic 0.16.4 and 0.18.0 (`test/restic`), but not yet at a cloud target.

## Automatic DNS
- Only A and AAAA records at the six providers. No wildcards, mail records or subdomains by themselves, and no records for sites that nobody added to the list.
- The lookup knows IPv4 only and creates no new AAAA record, because most routers block incoming IPv6. An AAAA record that already leads here is followed.
- Records with a routing policy or an alias target at Amazon Route 53 are refused.
- After the panel came back from a backup on another server, the list is empty: otherwise both servers would pull at the same records.
- Never tried with real accounts, only against answers made after the documentation of the providers.

## Backups over SFTP
- Snapshots only, no ZIP files. Sign-in with a password or an Ed25519 key of the panel, no other keys, no jump hosts.
- Never tried with a real Hetzner Storage Box or NAS yet.

## Apps
- Files in volumes aren't taken back after a failed update without a backup plan, and volumes don't count towards the storage limit of a customer.
- An app has no limit for the disk. Images that nobody needs are deleted, and what comes in is stopped before the disk is full.
- The panel's Dockerfile is for Go only. Private Go modules must be in the repository (`go mod vendor`). It brings a fixed version of Go; if `go.mod` asks for a newer one, Go downloads it from Google.
- Repositories and their Dockerfiles can download anything from the internet while they build. Somebody who could push once can also have changed the cache: build from scratch afterwards.
- The logs hide the values of variables, also encoded ones. A value of less than 4 characters stays visible, and so does one that the app has changed itself. The panel can't hide anything in the files or answers of the app.
- A registry may send the server on to an address in its local network. It gets no answer back, and addresses of cloud metadata stay closed (ADR 008).
- The page cache keeps nothing while an app passes answers on at once, although the settings say that it is in use.
- If the repository of an app was changed but nothing was built yet, a move to a new server can't rebuild the running version. Update the app before the move.
- One app is built at a time on a server. A push can be sent again by somebody who recorded it: that builds the newest commit once more.
- Never tried: arm64, programs with C code, a real private registry, servers with XFS.

## Coding agents
- Workspaces aren't in any backup, because sign-ins lie in them. Push your work. After a move to a new server, make them anew.
- After a restart of the server all consoles sleep. An agent goes on with its last conversation when you open it; a shell starts anew.
- Antigravity comes from a server of Google that signs nothing: its checksum and HTTPS are the only proof of where it is from. Mistral Vibe comes from PyPI with some 80 packages it needs, where also only HTTPS proves the origin; nothing younger than 3 days is taken, and no package runs code while it is installed. Pi comes from the releases of its project on GitHub, checked by the checksum that GitHub names and also after 3 days. Packages from npm are checked by signature and age, Claude Code by the signature of its repository.
- Notifications reach a browser only over the push service of its vendor (Google, Mozilla, Apple or Microsoft). The text is encrypted; the vendor sees when one is sent and from which server. They need a certificate that the browser trusts, and on an iPhone or iPad the panel on the home screen. OpenCode calls only if it rings the terminal bell.
- The use of a subscription is what the agent itself noted last. It is missing until the first answer, for OpenCode, Mistral Vibe and Pi, and if you have set a status line of your own in Claude Code or Antigravity.
- A console goes to sleep only by silence. A program that waits quietly for a long time counts as silent: choose "Never" for it.
- Pi asks for no permission before it runs a command or changes a file, by its own design. What it can reach is the workspace. At its first start it loads two search programs, `fd` and `rg`, from GitHub into the workspace.
- An update of Codex, OpenCode, Antigravity, Mistral Vibe or Pi deletes the old version. Consoles that are awake keep running with it, but helper programs of the old version are gone: wake them again.
- The sandbox that Codex and Claude Code can build themselves doesn't work inside a workspace, because it needs parts of the kernel that stay closed. The workspace is the sandbox.
- Sites and workspaces can't ask systemd about others. After an update of systemd itself, its sockets are new, and programs that were already running can reach them until they start again.
- Programs in a workspace reach each other over TCP, not over UDP: nothing could tell which program of the server gets a datagram.
- Restore points hold the files of a Git project, the newest 30 for each folder. They don't hold files that `.gitignore` leaves out, commits, databases or anything outside the folder, and they are on the same disk: they are no backup. Of a repository inside the project only the commit is held, and a project with an inner repository that has no commit yet gets no point. What was staged is not told apart from the rest. A project whose files take longer than 20 seconds to read gets none when a console starts.
- "Git changes" is for everyday work: it commits all files of the list, pulls only if no merge is needed, and pushes the current branch. Merges, conflicts and history are for the console.
- Looking at "Git changes" may start programs that a project names, such as the filters of Git. They get only the files of the projects: no sign-ins, no network. So filters that need more, such as Git LFS, don't work there, and an ignore list in the home folder doesn't count.
- Who may change the files of a workspace decides what runs there later: an agent, a restore point or a build starts what a project names. This also goes for an API token of an administrator with write access.
- "Working", "Waiting for you" and "Idle" are read from the bell and the output of a program, every 15 seconds. A program that rings no bell is never shown as waiting. The box takes an answer only from Claude Code at the end of its turn and from Pi: of the others the panel can't tell whether they wait for a message or for a permission, where Enter would accept the first choice.
- A planned task needs a signed-in agent, and one that asks for permission waits until somebody answers or the limit ends it. It is left out if the console is awake then, or the server was off for more than 30 minutes after the time. The limit is one of time; the panel doesn't see what a run costs. An end that falls into a time when the panel is stopped happens once it runs again. A task that starts while `bulwarkcp restore-panel` waits for your yes has no end afterwards: look at the consoles after a restore.
- The variables of a workspace are files in its home folder, readable for everything that runs in it. They keep keys out of projects and conversations, not away from an agent. They aren't in any backup.
- Shared instructions are links to one file at the place where each agent looks. An agent that has a file of its own there keeps it, and the page names it.
- A workspace has no limit for the disk; it only shows the use. Workspaces have no database, Docker or preview address yet.
- Every administrator can open every console. Who loses that right is cut off, but the console goes on.
- Tried without an account only: start, sleep, waking, updates and removal. Signing in, long work and arm64 were never tried.
- The board (ADR 050) knows only from Claude Code and Pi that they have finished; other agents are "maybe finished" when they are quiet. These marks come from the workspace, so an agent can lie about them. A card has no time limit.
- After going back from 0.1.36 to 0.1.35, the older version doesn't know boards: its backups hold the cards and the sealed keys of connections, a restore of its backup deletes the boards, and planned tasks also start in the folder of a card.
- Trello (ADR 050): of a board only 1,000 cards are asked for at once, so on a bigger one the newest may be missing. The date of a card is its last activity; Trello doesn't tell when it was made. A card of Trello has no link for a pull request unless GitHub or GitLab is connected in its folder.
- The Studio page lists at most 200 entries. Of reviews it shows only the last one of each workspace. When a console went to sleep isn't recorded: one without a task shows as ended only if it called for a person in the last day and a browser with notifications for agents was told.
- Text of an issue is written by strangers. The panel shows it before the start and marks it, but can't tell whether it is an attack: whoever starts it gives it to an agent that can do what the workspace can.
- Issues come from GitHub and GitLab over HTTPS on port 443 at a public address. A server in a private network can't be reached. Comments, pictures and changes of an issue after it became a card are not loaded.
- The reviewer (ADR 049) works with an API key only, not with a plan. It misses mistakes and names some that are none: in a trial it found 5 of 10 known ones.
  Files are left out by their name (`.env`, keys, settings of agents), size (1 MB) and kind (no text). A password in ordinary code goes to the company whose model checks, and so does one in a file with an unusual name.
  Only Claude Code and Mistral Vibe end at an amount of money, which they estimate; Vibe does so with prices from December 2026 that the panel gives it, and with a high one for other models. The rest is bounded by minutes, checks a day, 80 rounds with the model and what a reviewer may read (150 calls or 3 MB; who goes on after that is stopped). Codex doesn't say when it asks its model, so there 160 calls of its own count instead. Since every round sends the whole conversation again, a hostile project can still make one check cost much more than usual within these bounds.
  Coding agents come out in new versions every week, and the panel doesn't hold them back. What Codex and Antigravity may not do is a list of what is forbidden, so a later version could bring something new that isn't on it; the unit without secrets, projects or local network still holds then. The dialog says when the installed version is newer than the tried one (December 2026).
  Codex and Antigravity don't say what a check cost, and for models that a tool has no price for the page shows none. The trial was made with Claude Code; how well the others find mistakes wasn't measured, and none was tried with a real key inside the panel. There is one check at a time on a server; commits of a project without a server of its own aren't checked, only what came after the last one.
- Agents that ask each other (ADR 053): one question at a time, 10 minutes, 80 rounds with the model (for Codex 160 calls of its own), 60 KB, 30 a day for a workspace. These limits hold back loops and costs of an honest agent. They are no security: an agent can start the other tool itself, and could always do that.
  The answer costs what the plan or key in this workspace costs. A tool that is out of quota says so after 3 to 85 seconds; Antigravity and Mistral Vibe try again until the 10 minutes are over.
  The other agent reads only files, without Git, `node_modules`, passwords and settings of agents, which are left out by name. It doesn't start the person's own hooks, plugins or servers of the tool. The person's instructions still reach Codex (`~/.codex/AGENTS.md`) and Mistral Vibe (`~/.vibe/AGENTS.md`). In Antigravity a hook refuses its own functions, such as the web search and further agents; the model still sees their names. OpenCode and Pi need a model with its company; the others take the standard one of the tool.
  OpenCode can't be told to keep no conversation, so it is deleted afterwards; after a crash one can stay, and parts of the text stay in unused places of its database until it writes over them. Tried with a steered model and keys, for Claude Code also with a made-up plan; not with a real plan of each company, and not with the Google sign-in of Antigravity.
  After going back to 0.1.36 the skill stays in the home folders, but there is no program to ask with: agents get an error and go on.

## Docker stacks: restarts, pauses and disk space
- Planned restarts: a restart waits behind a backup, update or other job of the stack, and is left out when the server is about to restart. One that is more than 30 minutes late waits for the next time. A warning that was already sent stays sent when the restart is then left out. The panel doesn't check that the game showed a warning; Valheim has no console and gets none. Apps of sites have no planned restart. A time that the clocks skip in spring is moved by an hour.
- The panel doesn't count players. Pausing exists only where the game has it: Factorio (on by default) and Minecraft Java 1.21.2 and newer, which pauses after a minute by itself. It saves processor time, not memory. "As the server is set" keeps what was written to server.properties last.
- No pause for Minecraft Bedrock or Valheim (their images have none) or for Palworld: its image needs the capability NET_RAW for it, which the recipe takes away. The vanilla Terraria server needs no setting.
- Disk use is counted once a day and on request, so it can be a day old. "Images and cache" is everything Docker keeps besides volumes, containers and their logs included.
- "Clean up" needs the Docker of the stack to run. It keeps what a container or the Compose file names; an image that nothing names is downloaded or built again when needed.
- Cloud drives were never tried with a real Google or Microsoft account, only with stand-ins. Shortcuts at Google are left out of the list; OneDrive has no such option.
  Files that Microsoft changes while they are sent, such as some Office files, can fail because of their size or checksum. Names that a site can't have aren't listed (ADR 048).
- Whoever has root on the server can read the token of a connected drive, and with it the drive. Disconnecting also ends the access at Google, if Google answers within a few seconds; at Microsoft people have to do that in their account.
- When a whole folder is copied from a drive, files in it that a site could run and files that exist already are left out and counted. Choose them by name to copy them. "Could run" means PHP and files that steer a site, such as `.env`; scripts for Node.js or Python don't count.
- Copying from a drive into a folder with more files than the panel lists writes the names of the copied files into the audit log of the agent on the server.
