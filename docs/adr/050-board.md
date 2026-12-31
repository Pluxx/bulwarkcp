# 50. A board for coding workspaces, with issues from GitHub and GitLab (built in 0.1.36; Trello and the studio in 0.1.37)

**Goal:** see at a glance what agents work on, what waits for a person and what is done, without watching consoles. Tasks can come from issues. Second step of the studio (ADR 49); its steps 2 and 3 in one design, built one after the other. Mock: `docs/mock/board.html`.

## What is simpler than planned
ADR 49 wanted a unit of its own for each step of a fixed order. **A card uses the consoles that exist instead:** they have the sign-in of the person, so the work is paid by the plan and not by an API key; somebody can look and take over at any time; and the root agent needs no new operation. The order (build, check, correct) stays with the person, one button for each. If that proves tiresome, a chain can follow.

## Decision
1. **One board for each workspace,** a tab beside Consoles and Changes, off by default. The switch is in the settings of the workspace, like the reviewer; it is no feature of its own, because consoles need `coding` anyway. Off means no tab and no request; cards stay stored.
2. **A card** has a title, a text, a project folder and an agent. Columns are **To do, At work, Waits for you, Done.**
3. **Only a person starts a card.** The dialog shows the text that the agent gets, and "Start" asks for the identity. It sends the version of the card that was shown; if the card has changed since, nothing starts. The console of this agent and folder is made or used with a **new conversation**; one that is awake isn't touched, and the card stays in "To do".
   A console makes a restore point at its start as always, if the folder is a Git project and quick to read; the dialog promises no more than that.
4. **Stored is only: not started, started, done.** Where a started card stands is worked out from its console when somebody looks: at work; waits; quiet ("maybe finished"); ended (asleep, killed, deleted, or a start that was cut off). All but the first are "Waits for you". So no state can hang, and nothing runs in the background. The marks come from files of the workspace, so an agent can lie about them; nothing depends on it.
5. **A started card holds its folder until it is done or put back,** also folders above and below it. No second card and no planned task starts there, because changes, reviews and commits belong to the folder. A start ends the time limit that an earlier planned task has left behind.
6. **From "Waits for you":** changes, reviewer, answer, console, put to sleep, finish. "Finish" can commit and push with the operations that exist. Then it shows a link for the pull request, which the person opens.
   **Host and project of the link come from the saved connection, never from the repository:** an agent could point its `origin` at a lookalike with a false sign-in page. The branch is encoded. Without a connection there is no link.
7. **Connections are read only and by hand.** "Get issues" lists the newest open ones of one repository. The chosen ones, at most 20 at once, are loaded one by one and become cards. No webhook, no timer, no writing back, no comments, no confidential issues of GitLab.
8. **The key** is narrow: GitHub fine-grained, one repository, "Issues: read"; GitLab a project token with `read_api`. Public repositories need none. It is sealed with workspace, host and project in the label. A connection can't be changed, only made anew, so no key ever goes to another host. At most 10 for each workspace.
9. **One's own GitLab or GitHub Enterprise:** HTTPS through `netguard`, so no private address, and no redirect is followed: Go would hand `PRIVATE-TOKEN` on to another host.
10. **Text from outside** loses invisible characters and control characters, keeps HTML comments visible, gets plain line ends, and is cut at 20,000 bytes with a note. That is also the limit of a task.
11. **Limits:** 200 cards for each workspace, 200 characters of title. Done cards go after 90 days.
12. **Backups of the panel** hold neither cards nor connections: workspaces don't come back from one either, and issues can hold names of other people. A restore on the same server keeps what is there.

**Storage:** `coding_cards`, `coding_sources`, a column `board` at the workspace. No new operation of the root agent.

## Added in 0.1.37
**Trello** is a third kind of connection, read only and by hand like the others. The host is always `api.trello.com`, the "project" is the short name of a board. It needs an API key and a token of the person with the right `read`; both go in the header `Authorization`, never in the address, where Trello's own examples put them. Archived cards and lists are left out. Unlike the narrow keys of GitHub and GitLab, such a token reads all boards of its account; the page says so and proposes an account that sees only this board. There is no link for a pull request: that needs GitHub or GitLab.

**The page "Studio"** (`/coding/studio`) lists across all workspaces what waits for a person, what is at work, and what ended in the last day: cards, consoles, reviews. One request while the page is open, answered from what the boards ask anyway; nothing new is stored. People see only what they may see in the workspaces.

## Attack review
An independent reviewer attacked the first version on 30 December: 11 points, all answered above. The gravest were the link built from the repository, planned tasks and cards in one console, and stored states that lie. The answers made the design smaller.

The finished code was attacked again on 31 December (8 points) and went through a code review (12); all are fixed except that 0.1.35 doesn't know boards, see `docs/limits.md`.

| Attack | Answer | Left over |
|---|---|---|
| An issue of a stranger gives the agent orders | Never starts by itself; the whole text is shown before, marked as foreign, with hidden parts | Somebody starts without reading. The agent then has what the workspace has; Pi doesn't even ask before a command, and the dialog says so |
| An issue hides text from its page | Comments, processing instructions, titles, definitions of links and signs without a shape are found and set a warning | Markdown has more ways than we know; the panel shows the raw text, whatever the warning says |
| The text changes between looking and starting | The start names the version that was shown | None |
| The address of a "GitLab" leads to services of this server | HTTPS, `netguard` on every connection, no redirect | A foreign server learns our address |
| Huge issues block the list | Read entry by entry, texts dropped at once, 16 MB a page, three pages, 20 seconds each | A repository full of them shows fewer entries |
| A person without rights starts agents through the board | Same rights as consoles, checked on every call | None that is new |
| Costs and memory | A start is always a person's; the limits for awake consoles hold, and the card offers to put one to sleep | A card has no time limit |

## Trials before the build
1. **Tried on 30 December with public projects and no key:** GitHub puts pull requests among the issues, 34 of the newest 50 at rclone. So the panel loads up to three pages of 100 until it has 50 real issues, and says if there may be more. 50 entries were 310 kB there and 210 kB at GitLab, in under a second.
   Without a key GitHub allows 60 requests an hour for each address, GitLab 500 in its window. A wrong key gives 401 at both; at GitHub 404 also stands for "no access", so the message has to name both. Open: narrow keys, private repositories, a GitLab of one's own.
2. Open: whether "Waits for you" is right for Claude Code when it asks for a permission in the middle of a task.

## Steps
1. Board with cards of one's own, GitHub and GitLab. 2. Overview across workspaces: what waits for a person, on top of the page Agents.
