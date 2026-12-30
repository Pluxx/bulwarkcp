# 50. A board for coding workspaces, with issues from GitHub and GitLab (proposed, nothing built)

**Goal:** see at a glance what agents work on, what waits for a person and what is done, without watching consoles. Tasks can come from issues. Second step of the studio (ADR 49); its steps 2 and 3 in one design, built one after the other. Mock: `docs/mock/board.html`.

## What is simpler than planned
ADR 49 wanted a unit of its own for each step of a fixed order. **A card uses the consoles that exist instead:** they have the sign-in of the person, so the work is paid by the plan and not by an API key; somebody can look and take over at any time; and the root agent needs no new operation. The order (build, check, correct) stays with the person, one button for each. If that proves tiresome, a chain can follow.

## Decision
1. **One board for each workspace,** a tab beside Consoles and Changes. The feature `board` is off by default. Off means no tab, no query, no work in the background. Cards stay stored.
2. **A card** has a title, a text, a project folder and an agent, nothing else. Columns are fixed: **To do, At work, Waits for you, Done.** "In check" is a mark on the card, not a column.
3. **Only a person starts a card.** "Start" shows the text that the agent will get, asks for the identity like opening a console, makes a restore point and starts the console with that text (`coding.console_start` with `task`). An awake console isn't touched: the card says so.
4. **The panel moves a card only between "At work" and "Waits for you",** from the state of its console. It is certain for Claude Code and Pi; for the others the card says "maybe finished". It never moves one to "Done".
5. **One card at work for each folder,** or two agents would write into the same files.
6. **From "Waits for you":** look at the changes, let the reviewer check them, send an answer or findings, or finish. "Finish" offers the commit and push that exist, and then a link to the page of GitHub or GitLab that opens a pull request. The person sends that page, so the panel needs no right to write.
7. **Connections are read only and by hand.** "Get issues" loads the newest 50 open ones of one repository, shows them, and only chosen ones become cards. No webhook, no timer, no writing back. Comments of issues aren't loaded.
8. **The key** is narrow: GitHub fine-grained, one repository, "Issues: read"; GitLab a project token with `read_api`, role Reporter or Planner. Public repositories need none. Sealed through `internal/secrets` for the connection, never returned, left out of panel backups. A connection belongs to one workspace; at most 10.
9. **One's own GitLab or GitHub Enterprise:** an HTTPS address, reached through `netguard`, so no private address. A server that is only in the internal network can't be connected.
10. **Limits:** 200 cards for each workspace, 200 characters of title, 20,000 of text. Done cards go after 90 days.
11. Trello and others later, each as a source of the same shape (`list`, `one`). Nothing is built for them now.

**Storage:** `coding_cards` (workspace, console, state, title, text, source link, times) and `coding_sources`. The state of a console is read when somebody looks and by the loop that exists for alerts of agents, so no new timer.

## Attack review
By the author of the design; an independent one follows before the build.

| Attack | Answer | Left over |
|---|---|---|
| An issue of a stranger gives the agent orders ("run this", "send the keys") | Never starts by itself; the whole text is shown before the start, marked as foreign; invisible characters are dropped; HTML comments, which GitHub hides, are shown | Somebody starts without reading. The agent then has what the workspace has, so keys in a workspace should be narrow |
| The issue is changed between looking and starting | The card holds a copy. Loading again shows the difference and asks | None |
| The address of a "GitLab" leads to services of this server or its network | HTTPS only, `netguard` on every connection, no redirect to another host | A foreign server learns our address |
| A key goes to another server | It is bound to the host it was saved for; a new address asks for a new key | None |
| A huge or slow answer | 4 MB a page, three pages, 20 seconds, one request at a time | None |
| A link in an issue leads to a script | Only the address that the panel builds from host, project and number is a link; the text is plain text | None |
| A person without rights starts agents through the board | Same permissions as consoles, checked on every call, reauth at the start | None that is new |
| Cards pile up costs | A start is always a person's; planned tasks stay apart | The plan of the subscription |

**Privacy:** issues can hold names and data of other people. They are copied only when chosen, and go with the card.

## Trials before the build
1. **Tried on 30 December with public projects and no key:** GitHub puts pull requests among the issues, 34 of the newest 50 at rclone. So the panel loads up to three pages of 100 until it has 50 real issues, and says if there may be more. 50 entries were 310 kB there and 210 kB at GitLab, in under a second; the limit is therefore 4 MB for each page.
   Without a key GitHub allows 60 requests an hour for each address, GitLab 500 in its window. A wrong key gives 401 at both; at GitHub 404 also stands for "no access", so the message has to name both. Open: narrow keys, private repositories, a GitLab of one's own.
2. Whether "Waits for you" is right for Claude Code when it asks for a permission in the middle of a task, and for a console that a person opened meanwhile.

## Steps
1. Board with cards of one's own. 2. GitHub and GitLab. 3. Overview across workspaces: what waits for a person, on top of the page Agents.
