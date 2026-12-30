# 48. Cloud drives in the file manager (first step built, not tried with real accounts)

**Goal:** people connect their Google Drive or OneDrive, see it in a second panel of the file manager and copy files between it and a site or workspace. Off by default, a feature of its own (`drives`).

**What is new about the risk.** A backup target holds encrypted data and, at Google, a token that sees only the panel's own files. A drive holds somebody's private life in plain form, and browsing it
needs a token that can read all of it. Whoever takes over the panel gets that, too. So the narrowest access that still works, no use without the person, and nothing kept on the server but the token.

## Decision
1. **A drive belongs to one person.** Nobody else sees its files, owners included. Owners see that it exists (person, service, last use) and can disconnect it. Whoever has root on the server could still read the token; the page for connecting says so.
2. **Not for customers at first.** For people who may change files (`developer` and up), in the browser only: no API tokens, no AI access, no scheduled jobs.
3. **An app of their own, apart from the backups.** Same sign-in as ADR 025 (PKCE, address pasted by hand). The panel refuses a Google app of a project that a backup target uses, for two reasons:
   `drive.file` would show the backups, and revoking at Google ends all access of the project, so disconnecting a drive would cut off the backups.
4. **Access in steps.** Nobody gets a wider one without asking for it.

| Step | Google | Microsoft | What the panel can do |
|---|---|---|---|
| Fetch (default) | `drive.readonly` | `Files.Read` | see and copy everything, change nothing |
| Fetch and store | `drive.readonly`, `drive.file` | `Files.ReadWrite` | also store new files. At Google it can change only files it made; Microsoft has nothing that narrow, so there it could change everything |

   Google's full scope `drive` is not offered. If the drive is also a backup target, OneDrive gets only the first step: else a stolen session could delete the backups.
5. **Copying only.** No moving, renaming or deleting in a drive in the first version. A move is a copy after which people delete the original themselves.

**The Picker of Google is out.** It would show single files with `drive.file` alone, but it loads Google's scripts into the panel, and the UI makes no request to third parties.

## How it works
- **Who talks to the drive.** Neither the API nor the agent itself: rclone in a sealed unit without a site, as for the first unit of a backup (`sealedUnit`, `storageNetwork`). New typed operations: `drive.list` (one folder), `drive.fetch`, `drive.store`.
- **Copying is two processes and a pipe.** `rclone cat` or `rclone rcat --size` runs in the sealed unit with the token and sees no site. The other end is the file helper as the user of the site or workspace, and sees no token.
  The agent only passes bytes on. Nothing lies on the disk in between, and a site can't reach the token through a link.
- **Whole files only.** Size and checksum come from `lsjson --hash`, and names never stand in arguments, which other users of the server can read; the file gets its name only when both are right. Storing fails if the site changes the size meanwhile. Google Docs have no size: they arrive as docx, xlsx, pptx or svg, up to a firm limit, and say so.
- **Large copies are jobs** with progress and cancel, one at a time for each person. They stop at 10,000 files, when 1 GB is left on the disk or when the storage of a customer is full. A canceled job deletes the unfinished file, keeps the finished ones and lists them.
- **Nothing is overwritten without a yes.** The yes to replacing files, and the one to files that run, count only for files that the person chose by name. Inside a chosen folder such files are left out, and the job says how many: nobody saw them, and somebody with access to a shared folder could add one meanwhile.
- **Tokens** are sealed in a new table `drives`, which goes with the account of the person. A changed token is stored only if nobody signed in again meanwhile, as for backups.
- **The file manager** gets places. `FileSource` says what a place can do (permissions, trash, zip, search), and what it can't do isn't shown. The second panel shows a drive or another folder. Copying works by menu and keyboard as well as by dragging (WCAG 2.5.7); phones show one side.
- **Off** means: no process, no request. rclone stays installed while `cloud` or `drives` needs it.

## Attack review
| Attack | Answer | Left over |
|---|---|---|
| A stolen session or an unlocked computer reads the whole drive | Connecting always asks for the identity. Opening a drive asks, too, whatever ADR 026 is set to, and holds for this session until an hour without use, eight hours at most | Within that time the thief sees what the person sees |
| The panel is taken over | Narrow steps, no passwords stored. A drive unused for 90 days is disconnected | An attacker with root gets the tokens. That is the price of the feature and has to stand on the page |
| An owner reads the drive of a colleague | No route for it: each query names the person, and a test tries it with an owner. Names of files are not in the audit log or in the titles of jobs, only only their number; the log of a copy is shown only to the person in their browser. Backups of the panel leave the drives out, or an owner could open one elsewhere | A new password set by an owner opens the account. So a password set by somebody else disconnects the drives |
| Somebody with write access to a shared folder puts `shell.php` there and waits | Before copying to a site the panel names files that the site could run or that change how it runs (`.php`, `.phtml`, `.phar`, `.user.ini`, `.env`, `.htaccess`) and wants a yes for them. rclone's `acknowledge_abuse` stays off, so files that Google flags as malware don't arrive | Unknown malware. The panel is no scanner |
| Names such as `../x`, with line breaks or reversed text; two files with one name (Google allows it) | Names go through the rules for fetched files (`cleanName`), paths through `os.Root`. Duplicates are shown and can't be copied until one is renamed | The name on the server can differ. The job says so |
| Shortcuts that lead in circles or to files of others | Skipped (`--drive-skip-shortcuts`) | They are missing from the list, which says how many can't be shown only if rclone tells |
| A file in the drive runs scripts in the panel | Same way as site files: a download, or a viewer that treats it as text or picture | None that is new |
| A huge or endless file, millions of entries | Limits for the size of a list (`helperAnswer`), files, bytes and time; memory of the unit is limited | A folder with very many entries can't be opened |
| The site swaps a file for a link while it is copied to the drive | It is read as the user of the site through `os.Root` | None that is new |
| Customer data leaves the server through a drive | Whoever may use this can download the same files today. The audit log names person, site and number of files | Where it goes afterwards |
| The token or a name leaks through a log, an argument or an error | Token: file in the private memory of the unit; names: environment and such a file; `hider` over the output, never an argument | As for backups |
| A forged end of the sign-in ties a drive of the attacker to the victim | State, session and PKCE as in ADR 025. The panel names the account right after connecting and in the list of drives, for the person only | Somebody who confirms a strange account |
| Files of a workspace: a coding agent reads what was copied there | It gets the copy, never the drive | The dialog says that the agent can read it |

**A second attack review** (30 December, after the build) found eleven weak points, all closed: names in job logs and process lists, tokens in panel backups, drives that a restore brought back, a yes that covered unseen files, copies that went on after disconnecting, and smaller ones.

**Disconnecting** ends running copies, deletes the token here first and then revokes it at Google. Microsoft has no such call for a single app that we know of, so the panel links to the page of the account.

**Privacy.** Private drives hold data of other people. The panel keeps no lists, previews or search index of them. Copies are ordinary files afterwards and also get into the backups of the site.

## To try with real accounts
The owner chose on 30 December to build the first step before these trials, so its code rests on the documentation of Google, Microsoft and rclone. None of this was tried with a real account; ADR 025 wasn't either. Script and guide: `test/cloud`. An app at Microsoft needs an Azure account with a subscription, which people have to know before they start.
1. Google's "Personal" mode for apps: no review, no limit of 7 days, but only for the account that made the app and only chosen when the app is created. Does it allow a "Desktop app" and `drive.readonly`? If not: a published app without review, with Google's warning at the sign-in.
2. Can `drive.file` create a file in a folder that the panel didn't make? If not, files go to a folder of the panel.
3. Does rclone work with `Files.Read` alone?
4. How long does opening a folder take, with a new unit and rclone each time? Above about 2 seconds the listing needs another way.
5. `rcat --size` with a file that changes meanwhile, and checksums at OneDrive for private and work accounts.

## Steps
1. Connect, browse, fetch into a site or workspace; second security review. **Built for 0.1.34.**
2. The five trials, with throwaway accounts, and what they change.
3. Store in the drive, dragging between the panels.
4. Later, if wanted: search, customers, moving.

## Decided by the owner on 30 December 2026
1. A drive belongs to one person.
2. No customers at first.
3. Storing files is offered as the second step, off unless somebody chooses it.
4. Opening a drive always asks for the identity.

Sources: [Google, app audience](https://support.google.com/cloud/answer/15549945), [scopes of Drive](https://developers.google.com/workspace/drive/api/guides/api-specific-auth) and
[revoking](https://developers.google.com/identity/protocols/oauth2/native-app); [Microsoft, OneDrive permissions](https://learn.microsoft.com/en-us/onedrive/developer/rest-api/concepts/permissions_reference?view=odsp-graph-online);
[rclone drive](https://rclone.org/drive/), [onedrive](https://rclone.org/onedrive/), [rcat](https://rclone.org/commands/rclone_rcat/). Read on 30 December 2026.
