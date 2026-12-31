# Changelog

What changed in each version of BulwarkCP, newest first. The panel shows this file under its version number. The entries up to 0.1.12 were
written afterwards from the commit history.

## 0.1.37 (unreleased)

### General
- Attack map under Security: a world map with the countries from which strangers try to sign in or search your websites for holes, and country flags in the audit log. Off by default. Counted on your server from its own logs; no address is sent anywhere
- The reviewer for coding workspaces works with every coding agent: Claude Code, Codex, OpenCode, Antigravity, Mistral Vibe and Pi, each with an API key of the company whose model you choose. Not tried with real keys inside the panel yet
- The board also takes tasks from Trello: connect a board with your API key and token, and choose the cards you want. The panel only reads
- Coding agents of a workspace can ask each other for a check or a second opinion, such as "ask Codex before a merge". You choose who can be asked and when. Off by default; it uses the sign-ins of the workspace, so it counts towards those plans
- VPN to your server: your phone and laptop reach the panel from anywhere, although it stays closed to the internet, and can send all their traffic through the server in a strange network. WireGuard of the kernel, set up with a QR code. Off by default
- New page Studio under Agents: all workspaces at once, with what waits for you, what is at work and what ended in the last day

### Changes
- Pages of features that are switched off say more clearly what the feature needs and installs
- Only Claude Code and Mistral Vibe stop a check at an amount of money. For the others the limits are minutes and checks a day; Codex and Antigravity don't say what a check cost
- OpenCode and Pi check with a model of Anthropic, OpenAI, Google, Mistral, DeepSeek, OpenRouter or OpenCode. You can also type the name of a model that is newer than the panel
- After choosing another tool or company, the reviewer needs a new key: the old one is never sent to somebody else
- A check ends when the project keeps the model reading without end. The dialog says when a coding agent is newer than the version that was tried with the reviewer
- An update of a coding agent no longer takes the program away from a check that is running

## 0.1.36 (unreleased)

### General
- Board for coding workspaces: write down tasks or take them from issues of GitHub and GitLab, also from a server of your own. One click gives a task to its agent, and the board shows which one is at work, which one waits for you and what is done. Off by default; switch it on in the settings of a workspace

### Changes
- No task starts by itself. You see the whole text first, with a warning if it comes from somebody else or has parts that the page of the issue doesn't show
- Two tasks never work in the same folder. A task can get a branch and a folder of its own instead
- The panel only reads issues, and only when you click. Public repositories need no key
- The link for a pull request leads to the repository that you connected, no matter what the project itself says
- Backups of the panel leave boards and the keys of their connections out

## 0.1.35 (2026-12-30)

### General
- Reviewer for coding workspaces: with one click, a second model reads what an agent changed and lists the mistakes it finds. Off by default; switch it on in the settings of a workspace. It needs Claude Code on the server and an API key of Anthropic, which is billed by use. Not tried with a real key inside the panel yet.
- Corrections for coding projects, cloud drives and planned tasks

### Changes
- The reviewer only reads: it gets a copy without `.env`, keys and settings of agents, has no access to the server or to your sign-ins, and can't change anything. You set the time, the money for each check and the checks a day
- "Send to the agent" puts the findings you choose into a console that waits for a message; otherwise copy them
- Backups of the panel leave the keys of reviewers out; enter them again after moving to a new server
- The changelog on the page "About" uses the full width, and its search marks what it found
- Quieter overview: the open alerts are only at the bell and under Monitoring, and the first steps are a button at the top that goes away once you have opened it
- New Docker app: a green, yellow or orange bar shows how much of the free memory of the server each app may take. It is an estimate from its memory limit and what is free at that moment

### Bug fixes
- Restore points of a coding project: an empty Git repository inside the project no longer keeps every point from being made
- Copying from a cloud drive: a canceled copy now counts towards the storage of the site at once, and a crowded folder in the drive no longer makes the copy of a single file look failed
- Planned tasks of coding agents keep their time limit also when the panel is restarted while one begins

## 0.1.34 (2026-12-30)

### General
- Cloud drives: connect your own Google Drive or OneDrive and copy files from it to a site or a coding workspace. Off by default; switch it on under Settings, Features. Not tried with real accounts yet.
- Install with one line: `curl … | sudo sh` downloads the package of the newest release and starts the setup. The README has the line

### Changes
- Cloud drives only read: the panel can't change or delete anything there. A drive belongs to the person who connected it; nobody else sees its files, and opening it always asks for your identity
- Files that a site could run, such as PHP, need an extra yes before they are copied, and nothing is overwritten without one. Inside a copied folder such files are left out, and the panel says how many
- Backups of the panel leave the connected drives out; connect them again after a restore
- A drive that nobody used for 90 days is disconnected, and also when somebody else sets a new password for its owner

### Bug fixes
- Deleting a file or folder: the languages other than English said that it is gone for good. It goes to the trash and can be restored for 7 days
- Google Drive and OneDrive for backups: a pasted address or ID that can't be right is noticed at once

## 0.1.33 (2026-12-30)

### General
- New servers hide the panel behind a secret address from the start.
- Calmer pages: what is in order steps back, and what needs you comes first.
- A security audit of sign-in, permissions, jobs, backups and the web interface, and more fixes from the audit before.

### Changes
- Secret address: on by default on new servers, off with `--secret-address=false`. Servers that exist stay as they are; switch it on under Settings, Access. `sudo bulwarkcp entrance` shows it
- New icons (Tabler), each one chosen again for what it stands for: marks of WordPress, PHP, Node.js and others, and signs of their own for variables, cron jobs, mail, DNS, updates and agents
- Security: checks that are in order are folded into one line
- Features can be searched, and each one takes less room
- Alerts have their time in the line of the text, tiles and notes of a site lose explanations that said nothing new
- Sites: all tabs fit in one row on a normal screen
- Git deploy: "Remove" is in a menu now, away from "Deploy now"

### Bug fixes
- A failed change of a site also brings back services that start on demand
- SSH: the check of the settings also understands rules for a port other than 22, and rules that let only some users in
- Backups: after a change of the place, the state no longer shows the last backup at the old one
- A second click can no longer start an update of the panel twice
- Removing the package keeps blocked countries and a firewall change that waits for its confirmation
- Uploaded savegames that nobody loads are deleted after a while

### Security
- MariaDB: accounts with rights from a role or on the database of the server itself can't be changed or deleted as if they belonged to a site
- API tokens no longer see the new values in changes that an AI proposed, which can be secrets
- Viewers no longer see the arguments of start and worker commands or nginx rules of a site, because they can hold passwords
- Customers no longer learn from an error where backups are stored
- An AI app loses its connection when its owner becomes a customer
- AI agents: a new Compose file, a proxy and more variables that steer programs always need a person. An approval for an hour holds for one variable and one action
- AI agents: more is masked, such as the passwords of the mail provider, the panel's backup and container apps, keys that a part of a file cuts off, and passwords that contain an address
- A confirmed identity is needed to delete an alert channel, to delete the database of an app with its settings, to move backups to another place, and always for SSH settings
- A terminal that was put aside can't be taken back without a confirmation, and a sign-in that a new password ended can't be completed any more
- Docker can't be installed or started while the feature is off
- Developers can't add an ending such as co.uk as a domain, or point a site with previews to another repository
- A new password also ends connected AI apps. The secret address can't be noticed through the address of the webhooks
- The weekly limit for previews by push also counts for people who are signed in
- The folder of the panel's own backups is out of reach of site backups from the first run on. Redirecting domains send HSTS, too

## 0.1.32 (2026-12-30)

### General
- Deployment tools can work with a site over SSH: single commands and rsync.
- Fixes from an audit of the part that runs as root, and a check for code that nothing uses any more.

### Changes
- SSH for sites: a new key can also be for single commands, for example `ssh webspace@server composer install` or `rsync`. Off unless you tick it, so keys that exist go on opening a shell only. Not for customers
- The package now needs `rsync`

### Bug fixes
- Backups: if another server held the lock of a shared repository, the next run removed that lock
- Backups: a single folder with hard links in it can be restored
- Game servers: a savegame that fails to load is taken back before the server starts again, and an undecided older world is never deleted
- `bulwarkcp restore-panel`: one that stops early no longer costs the way back of the one before
- A stack whose creation was cut off can be deleted
- Many cleanings of the page cache at once no longer switch it off, and large settings of an app no longer block its installation
- Backups as ZIP files work with S3 storage at an IPv6 address
- A client that stops reading can't hold up the root agent

### Security
- nginx rules of a site can't set variables such as `$http_origin`: they became empty for every other site. Sites whose rules do this keep running, but the next save needs another name
- The deploy key goes to the trash with its site, so a new site of the same name can't use it
- SSH: users of coding workspaces and builds can never sign in, whatever the server's own SSH settings allow
- Sign-in limits also count other spellings, such as `/Login`, and paths behind any PHP file. The request limit counts an IPv6 network as one visitor
- Ports of a stack that only the server may reach stay closed to others during a change
- The sign-in log can't be emptied by programs of a site
- Backups and the prepared restore of the panel are out of reach of the panel's own user as soon as possible. Backups can't go to the server itself through special IPv6 addresses
- Downloads of programs can't be led into the local network and have a firm size limit. LDB sees none of the panel's other settings
- Settings files and restore points of untrusted projects and containers are read with fewer rights and without following links
- A command runs as the user of its site, in the same sandbox as a shell, for an hour at most. The audit log has the key, the address and the name of the program, never the whole command, because that can hold passwords

## 0.1.31 (2026-12-30)

### General
- A second look at the checks that load databases.

### Bug fixes
- No database can be created with the name of the temporary one, `bulwarkcp_backup_trial`. A check that loads databases would have removed it

## 0.1.30 (2026-12-30)

### General
- Checks of backups can prove that the databases in them really load.

### Changes
- Backups, Targets: "Load databases" makes a check also load each database dump into a temporary database, which is removed again. Off by default, because it needs free space and writes to the disk
- Coding agents, Settings: Codex and Antigravity show their company, OpenAI and Google

## 0.1.29 (2026-12-30)

### General
- One gap closed that the audit had left open.

### Bug fixes
- `bulwarkcp restore-panel` looks for running jobs once more right before it stops the panel. One that began in the seconds before was cut off

## 0.1.28 (2026-12-30)

### General
- The last unread parts went through the audit: container apps, charts, benchmark, repair, modules and the update of the panel. No way around permissions was found.

### Changes
- "Update BulwarkCP" asks again if a backup, restore, deploy or other job is running, and names it
- Automatic updates: the text says what holds an update up and what doesn't

### Bug fixes
- `bulwarkcp restore-panel` also waits for deploys, app updates and other jobs that a site started. It overlooked them
- Updates: if the list of versions can't be used, the page says so. It said "This is the newest version"
- Traffic by month: after a change of the first day, the month says since when it is counted. Months have the right name in browsers with another time zone, and a new time zone of the server counts at once
- Apps from a Git repository: the repository is no longer stored if the app is busy and refuses its other settings
- Apps: volumes with a hyphen or a digit at the start no longer block their settings

## 0.1.27 (2026-12-30)

### General
- The rest of the pages went through the audit as well. One fault broke a page, the others were misleading or lost something.

### Changes
- Plugins and themes: "Install all updates" asks first and says that WordPress itself is updated too
- Blocked networks: people who come through an SSH tunnel are told that the panel can't keep them from shutting themselves out

### Bug fixes
- Mail for sites: saving the provider broke the page until it was loaded again
- Blocked networks: a second change while the first is still being loaded is refused. It silently undid the first
- Change of the PHP version and new sites: the chosen version or backup target no longer jumps back while the dialog is open
- Pushing a copy to the live site: the question says that the old files are deleted after 7 days
- New sites: if the backup schedule or the uptime check can't be set up, the message says so
- Backup schedules: the form follows a change made elsewhere until you edit it
- "Block scans" shows the stored state again after a failed change

## 0.1.26 (2026-12-30)

### General
- An audit of the pages in the browser. No way was found for content of others to run as code. What it did find is fixed.

### Bug fixes
- Files: "Delete for good" names what is deleted. Chosen files that the filter hides were deleted without a word about them
- Settings of sites, stacks and apps, and backup schedules: what you type while they are being saved is no longer lost or taken for saved
- Connecting an app: if the chosen agent is paused or deleted meanwhile, you choose again. The panel took another agent by itself
- Coding consoles: changing the sleep time no longer replaces an email address in the name by its shortened form
- Passwords and tokens that are shown only once stay on screen if you are signed out in another tab
- `bulwarkcp restore-panel` refuses while important work runs, such as the restore of a site, which would be left half done

### Security
- Coding consoles: saved prompts belong to the person who saved them, also if several people use the same browser. Prompts from before this version go to whoever opens a console there first

## 0.1.25 (2026-12-30)

### General
- The last part of the audit: restoring the panel, backups and blocked networks. Two medium and two low problems, all fixed.

### Bug fixes
- Move to a new server: "Set up all" takes the newest backup of both places. It took the one of the first place, even if that was weeks old. If a place can't be read or has no backup, the list says so
- Blocked countries and networks: if a change is canceled or the panel is killed while the server loads it, the server goes back to what the panel shows
- Restores: the result names databases that stayed as they were because the backup has no dump of them
- `bulwarkcp restore-panel` names sites that are in the trash of the backup but live on this server

## 0.1.24 (2026-12-30)

### General
- The second part of the audit: areas that the first part had not read. One medium and several low problems, all fixed.

### Bug fixes
- Stacks: if the panel is killed while it updates or deletes a stack, the stack is marked as failed and has its settings from before. It stayed "pending", and its planned backups stopped without a word
- Uptime: a check that is paused while it runs no longer raises an alert that nothing closes. Alerts of sites that are suspended or in the trash are closed
- Restarts: the look for running work before a planned restart can't be canceled alone any more. Cancel the restart itself

### Security
- Firewall: if somebody applied rules at the moment a stack changed its ports, the new rules could count as confirmed without a trial, also if they locked everybody out
- Commands of `bulwarkcp` for root filter text from the database and from backups, so that it can't control the terminal or fake a line

## 0.1.23 (2026-12-30)

### General
- A security audit of the whole panel, API and root agent. It found one medium and several low problems, all fixed.

### Changes
- Downloading a database dump asks for a confirmation, like the password of a database and the download of a backup

### Bug fixes
- Sites: after two changes in a row that the server refused, the panel could show settings that the server never got, such as an IP allow list. The panel now applies the settings it goes back to, and marks the site as failed if that doesn't work
- Sites: a refused change of domains marks the site as failed if another site took the old domain meanwhile
- Sites: if the panel is killed while it changes or suspends a site, the site says so
- Deploys: a refused deploy no longer undoes settings that were saved at the same moment
- Agents: an update of a program stays installed if its old version can't be deleted
- Leftovers of downloads that were cut off are deleted at the next installation

### Security
- Sites and workspaces could see names, commands and times of other services through systemd, and who is signed in to the server
- Containers can't make the panel wait by swapping a settings file for a pipe
- Agents: the rules that keep workspaces off the ports of others are checked at each start of a console

## 0.1.22 (2026-12-30)

### General
- Findings of a security audit across the last versions are fixed. The file manager compares two files.

### Changes
- Files: choose two text files and press "Compare" to see what differs. The older one comes first

### Security
- Agents: looking at "Git changes" could start a program that a project names, with access to the sign-ins and keys of the workspace and to the internet. It now sees only the files of the projects and can't change them
- Agents: a new console with a first task needs a confirmation, like a text for a running console. API tokens can't give tasks any more
- Customers with full storage can't go back to an older release while "Back up before changes" is on, because each time would save another backup

## 0.1.21 (2026-12-30)

### General
- Less repeated work: several WordPress sites are updated at once, new sites start with the settings of another one, and the overview shows what you want to see.

### Changes
- Sites: "Update WordPress" for all chosen sites. Those with a backup plan are backed up first, and the answer names the sites that were left out
- New site: "Settings like" takes over the PHP version, limits, caches and protection of another site. Domains, passwords, cron jobs and variables stay with that site
- Overview: hide its blocks or change their order. Open alerts always stay at the top. The browser remembers it

## 0.1.20 (2026-12-30)

### General
- Game servers: savegames can be downloaded, too. Sites: one setting for a backup before every deploy.

### Changes
- Docker: "Download the savegame" for all games that take one as an upload. The game stops for a moment, so that the copy is complete
- Docker: Valheim takes savegames as an upload and a download (worlds of version 1.0 or newer)
- Settings: "Back up before changes" saves a backup of a site before deploys, rollbacks and pushes of its staging site, and stops if the backup fails. Off by default

### Security
- Docker: deleting a stack also deletes a savegame that somebody uploaded but never loaded. Before, a new stack of the same name could have loaded it within a day

## 0.1.19 (2026-12-30)

### General
- Quicker daily use: notifications for alerts and jobs, sites and stacks you opened last, and keyboard shortcuts.

### Changes
- Account: "Notifications in this browser" for alerts and for your own jobs that failed or took longer than 20 seconds, also when the panel is closed. For owners and admins
- Sidebar and search show the sites and stacks you opened last
- Keyboard shortcuts: press ? for the list, G and a letter for a page, / for the search. They can be turned off there

### Bug fixes
- Blocked countries: the weekly refresh could undo a change that somebody made at the same time
- Account: the setting for email addresses had no space around it

### Security
- Firewall: the rules and the blocked countries and networks stay when nftables is restarted or reloaded. Before, they were gone until the next restart of the server
- The panel's own port on the server refuses coding agents, builds and connections that are already closed, as a second barrier behind the firewall

## 0.1.18 (2026-12-30)

### General
- Coding agents: tasks that start by themselves, and one place for the rules and keys of a workspace.

### Changes
- Agents: plan a task for chosen days and a time. The agent begins a new conversation with it, and the console goes to sleep after a limit that you set
- Agents: "Settings" of a workspace holds instructions that all six agents read in every project (AGENTS.md)
- Agents: variables such as API keys, which every console of the workspace gets. Their values are not shown again

### Security
- AI access: a new worker of a site, or a new command for one, always needs a person who approves it. Before, an agent that may change sites without approval could add one by itself

## 0.1.17 (2026-12-30)

### General
- Coding agents: the whole way from a repository to a pushed commit works in the panel, also on a phone.

### Changes
- Agents: clone a repository into a workspace, with the deploy key of the project
- Agents: "Git changes" shows what an agent has changed. Commit, push, pull, or discard single files. New files that you discard go to the trash
- Agents: each box says whether its agent works, waits for you or is idle. Those that wait come first, and the menu counts them
- Agents: answer Claude Code and Pi in their box when they wait for your next message, without opening the console
- Agents: restore points. The files of a project are kept each time a console starts, or by hand, and you can go back to them
- Agents: "Parallel branch" gives a second agent its own folder of the same project (a Git worktree)
- Agents: a workspace shows how much disk space it uses, and its caches can be deleted
- Agents: give a new console its first task, and the agent begins with it

## 0.1.16 (2026-12-30)

### General
- Coding agents: Antigravity from Google, Mistral Vibe, Pi, notifications of the browser when an agent waits for you, the use of your subscription at a glance, a file manager for the projects, deploy keys, and consoles that are easier to work with, also on a phone.

### Changes
- Agents: Antigravity from Google, Mistral Vibe and Pi as further agents. The list has two groups: those from the makers of models, and those for any model
- Agents: the page shows the workspaces only. Programs and notifications are behind the cogwheel next to "Create workspace"
- Agents: turn on notifications in a browser, and it tells you when an agent has finished or needs an answer, also while the panel is closed. A click opens the console. Claude Code, Codex, Antigravity, Mistral Vibe and Pi call by themselves, and so does every program that rings the terminal bell. It needs a certificate that the browser trusts
- Agents: consoles show how much of a subscription is used and when it starts anew, for Claude Code, Codex and Antigravity
- Agents: the file manager works in the project folder of a workspace, with editor, search, zip files and trash
- Agents: make a deploy key per project and copy its public half, with the Git commands to go with it
- Agents: every console that runs has a box on the page with a small picture of its screen, renewed each minute, and how long it has been running
- Processes: the names of programs are no longer cut after 15 letters
- Consoles: attach files, drop them on the terminal or paste a screenshot. The agent gets the path of the file
- Consoles: a box for longer messages, which can keep prompts that you use often
- Consoles: give them a name, change when they go to sleep, and restart them, for example after an update of the agent
- Consoles: the address of the page leads back to the console that was open

### Security
- The update itself now closes the hole of 0.1.14 in existing workspaces. With 0.1.15 that happened only when somebody opened a console

## 0.1.15 (2026-12-29)

### General
- Closes a security hole of 0.1.14. Install it soon if you use coding agents.

### Security
- An agent could write a key into its folder .ssh that the SSH service of the server accepts, and so let others sign in as the user of its workspace, outside of the sandbox. That folder now belongs to root and only leads to the keys of the workspace

## 0.1.14 (2026-12-29)

### General
- Consoles of coding agents: they stay open while nothing happens, and links, copying, SSH keys and switching with the keyboard work.

### Changes
- Consoles and terminals: a click on a web address opens it. Programs that use the mouse themselves, such as OpenCode, can copy to your clipboard
- Agents: Ctrl+Shift or Ctrl+Alt with the left and right arrow keys switches between the consoles of a workspace that are awake
- An alert when a Docker stack should run but none of its containers does, also after they ended without an error

### Bug fixes
- Consoles of coding agents no longer close after a minute without output
- SSH in a workspace of a coding agent now finds its keys in the folder .ssh, so that Git can use them

### Security
- The user of a Docker stack can no longer lead the count of its disk use to another folder of the server

## 0.1.13 (2026-12-29)

### General
- Backups to your own SFTP server, DNS records that follow the server, six more apps, a trash for deleted files, planned restarts for game servers, and this version history inside the panel.

### Changes
- Backups: SFTP servers as a target, such as a Hetzner Storage Box or a NAS, with a password or a key that the panel makes. You confirm the key of the server once, and the panel then connects to no other
- Automatic DNS: the panel creates missing A and AAAA records at the six supported providers and changes them when the address of the server changes. Records that lead somewhere else stay as they are. For a connection at home, it can look up the public address
- Six more apps: Immich, Jellyfin, Paperless-ngx, Audiobookshelf, FreshRSS and Actual Budget
- Shorter labels and descriptions in the whole panel
- The bell also reports waiting updates of the system, security updates by name
- Fast tooltips for all buttons and shortened texts, also with the keyboard
- Monitoring shows the hardware of the server on top, with the hosting provider and plan if the server names them
- Files: choose several to move, zip or delete at once, and upload whole folders. Deleted files stay in a trash for 7 days
- Backups: restore a single file or folder from a snapshot, write a note on a backup, or keep it for good
- Docker: planned restarts, and most games can warn their players beforehand. Minecraft Java can choose whether an empty server pauses
- Docker: disk use of each stack, and a clean-up of images and build cache that nothing needs
- Git deploys show the commit, the first line of its message and the author
- Sites and stacks: notes, tags with a filter, and favourites
- Restart, back up or switch maintenance mode for several sites at once
- Alerts when a scheduled command fails, a Docker stack keeps crashing or a disk will be full within a week, and on request before a domain registration ends
- Alerts can be muted for 1, 8 or 24 hours, for everything or for one site
- Uptime checks show the availability of the last 30 days and a list of outages
- Names of agent workspaces may contain - and _
- The panel can be added to the home screen of a phone as an app
- About page with the version and a searchable changelog. The logo leads to the overview, the name and version below it to the changelog

### Bug fixes
- Coding agents and Node.js could not be installed on Ubuntu 26.04 with its newest tar ("Function not implemented")

## 0.1.12 (2026-12-29)

### General
- Coding agents can work on the server in consoles that stay open. Off by default.

### Changes
- Claude Code, Codex and OpenCode run in workspaces with a user of their own, each installed on its own
- Consoles go on without the browser and the panel, and sleep when nobody needs them
- "AI & agents" is now called "AI access"

## 0.1.11 (2026-12-29)

### General
- Apps from the catalog stay up to date with one click, and game servers are easier to set up.

### Changes
- Catalog apps show newer versions and update after a backup, with a check and a way back. Automatic updates are off by default
- Savegames can be uploaded, and settings files of catalog apps edited in the panel
- Factorio: with or without Space Age, account, autosaves and more
- New app: Palworld
- "bulwarkcp access" shows or replaces who may open the sign-in page
- Sign-ins last 30 days
- Wider window for the logs of jobs

### Bug fixes
- The limit of the setup link to one address stayed after the first account was complete, and locked out people whose address changes

## 0.1.10 (2026-12-29)

### General
- Backups are checked before you need them, and Ubuntu 26.04 LTS is supported.

### Changes
- Backup targets can be checked every week, every month or by hand: for damage, by reading a part of the data back, and by reading the newest snapshot of each site in full. An alert tells if something is wrong. Off by default
- Runs on Ubuntu 26.04 LTS as well
- Running the setup again shows the address of the panel with its secret part

### Bug fixes
- Backup targets fit on narrow screens

### Security
- The setup link opens the panel at the address of the server with HTTPS, only for the address that is signed in over SSH
- LDB: a way around its second factor is closed. Everybody signs in to LDB once more

## 0.1.9 (2026-12-27)

### General
- Go applications run in containers, from a prebuilt image or a Git repository.

### Changes
- Apps with a domain, their own PostgreSQL, volumes, variables and secrets
- Updates save the database, migrate, wait for the health check and go back by themselves. Five earlier releases stay on the server
- nginx keeps connections to apps, Node.js and proxy sites open. Go and PostgreSQL are told the limits of their containers

### Security
- Builds run as a user of their own on a disk of their own, with limits, without secrets and without a way to this server or its network
- What a build or a registry delivers goes through a filter before Docker unpacks it
- Docker: ports published on 127.0.0.1 could be reached from outside. A port without a number of the server is refused now

## 0.1.8 (2026-12-27)

### General
- Tools for daily work: finding faults, safer deploys and repairs.

### Changes
- Logs with search and filters, slow pages and slow queries on demand, a check of a domain's DNS, certificate and mail records, optionally an overview of errors with alerts
- Git deploys: a page check with a way back, optionally a site of its own for each branch
- Sites: queue workers, error pages, a password for single folders, Composer updates with a way back
- WordPress: list, switch off and delete plugins, optionally known holes from Wordfence
- Docker: look for newer images and update them after a backup, with a way back
- Repair compares services, files, rights and sites with the settings of the panel, also as "bulwarkcp repair"

### Security
- A tag with the name of the live branch was deployed instead of the branch, so whoever may push tags could get code live

## 0.1.7 (2026-12-27)

### General
- Attacks on the sign-in and searches for security holes are blocked.

### Changes
- Databases: MariaDB and PostgreSQL as subtabs
- The accent is the red of the logo with a lighter second tone instead of blue. Numbers change without animation

### Security
- fail2ban also blocks addresses that keep failing to sign in to the panel, and those that search websites for holes. Both close only the web ports for 30 minutes. The second can be switched off under Firewall
- Overview: a notice for owners and admins without a second factor
- Whole email addresses are hidden again by themselves, after 5 minutes unless the account says 1 to 10

## 0.1.6 (2026-12-27)

### General
- A new look with smoother motion, and a cleanup of the code.

### Changes
- One accent colour, tighter corners and soft shadows in the whole panel, light and dark
- Charts glide to new values, sections fold, and the theme spreads from its button. All of it stops with reduced motion
- Overview: load of the processor as a bar, temperature now and on average in 30 minutes

### Bug fixes
- Every second row of a long table had no highlight under the pointer

### Security
- Answers of helper programs could grow past their limit in the memory of the root agent

## 0.1.5 (2026-12-27)

### General
- The overview updates itself, and the panel can hide behind a secret address.

### Changes
- The overview updates every 1, 3, 5 or 10 seconds, or not at all
- Charts and small lines are curved and never leave the real values
- The account menu shows whole email addresses until the page is reloaded

### Security
- Optional: a secret address hides the panel from strangers, who get a 404 page. SSH tunnel, webhooks, API tokens and updates keep working. Also as "bulwarkcp entrance"

## 0.1.4 (2026-12-27)

### General
- Alerts can be marked as read, and checks need less of the server.

### Changes
- The bell counts only unread alerts. The overview shows the last visit and failed sign-ins since then
- New versions are looked for every 30 minutes instead of every 6 hours, without apt writing its cache files each time
- The updates page asks apt once, and helper programs start faster

### Bug fixes
- The check for idle sites filled the system log

### Security
- Email addresses are shortened in all views, so that screenshots don't give them away

## 0.1.3 (2026-12-26)

### General
- Sites are better protected from attacks.

### Changes
- Room for more connections, by the memory of the server

### Security
- WordPress: PHP runs only from WordPress itself, its plugins and themes. New sites get the rule, the security report offers it for others
- Limits for sign-in forms, for each site, and for PHP requests of one visitor at the same time
- Optional daily look for known holes in Composer packages

## 0.1.2 (2026-12-26)

### General
- The panel shows whether the host of a virtual server is overloaded, and counts traffic by month.

### Changes
- Metrics that warn without setup, and more of them on virtual servers
- Traffic of the server by month with an optional limit, off by default
- Benchmark: measure disk and network again and again for up to 30 days
- Usage bars with the percentage inside
- Certificates for new sites can be switched off, and HTTPS for each site

### Bug fixes
- Failed certificate requests were repeated every hour. Now it is once a day, and never for names of private networks
- A panel that moves to another server no longer takes the traffic and the measurements of the old one along

## 0.1.1 (2026-12-26)

### General
- Care for the whole server, backups of Docker stacks, modules, and the fixes of a second audit.

### Changes
- Backups of Docker stacks, and modules as scripts, with Minecraft mods and players as the first ones
- SSH settings with a way back, disk health, swap file, time zone, system log, held packages and storage limits
- Mail of sites through a provider, a history of settings, files fetched from an address, more kinds of uptime checks
- Backup of the panel itself, and moving everything to a new server
- Alerts are boxes in the colour of their severity

### Bug fixes
- Lowered limits of a customer were lost when a later change failed
- Large logs are rotated early, and searching logs has a limit
- A restore that was cut off blocked the next backup

### Security
- The firewall is on by default on a new server, except where it could cut off a VPN
- fail2ban is installed by default on a new server
- nginx rules of a site could read the files of other sites
- A site could swap in links while a backup was restored over it
- Sites no longer reach the SSH server, and downloads and the benchmark reach only the ports 22, 80 and 443 of the server
- Viewers could see the commands of cron jobs
- Old API tokens and AI connections kept working after the panel was restored

## 0.1.0 (2026-12-25)

### General
- First version: a hosting panel for one Ubuntu 24.04 or Debian 13 server, under the Apache License 2.0.

### Changes
- LLM Module: the AI features as the first optional package, with Claude, OpenAI, Gemini, Mistral, DeepSeek or a server of your own
- Log check: a daily report about errors and attacks, with a summary by AI if wanted
- LDB as the database tool

### Security
- The second factor at sign-in and the confirmation of risky actions are choices. Passwords need upper and lower case, a digit and a special character
- A site could freeze the root agent by stopping a process that the agent had just started as its user
- Commands of a site, database imports and backup storages run in tighter sandboxes
- Compose files are also checked the way Docker Compose reads them
- Numbers of deleted users could be given out again, and the audit log could be used to hide a command
- New commands from AI agents always need a person, and the filter for secrets knows more formats
- Accounts with access to some sites could see disks and network cards of the server
