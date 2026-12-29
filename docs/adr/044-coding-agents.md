# 44. Coding agents in permanent consoles

**Optional, part by part.** The feature `coding` is off by default and then has no process, package or user. Each agent is installed on its own; `internal/coding` has one entry for each. A new one from npm needs only that entry.

**A workspace is a user of its own** (`a_<name>`, numbers from 65600 that are never used twice), not the user of a site: a hacked website could steal the sign-in of the agent, and an agent could change the live site past every check. Work reaches a site through Git.
The plan is that a workspace gets taken over one day, because an agent runs commands that a text can influence. So it gets the sandbox of sites, sees neither sites nor other workspaces, and reaches the internet and its own ports, but no program of the server on loopback.
The firewall marks a connection with the user who listens (`local-ports.tmpl`), so even two workspaces can't reach each other.

**A console is a unit that doesn't depend on the panel.** In it, tmux keeps the terminal, with a configuration of root, no status line and no keys. A second, short unit draws it on a terminal of the panel and ends with it, like the terminal of a site (ADR 016).
So a console goes on when the browser closes or the panel is updated. It belongs to the workspace, not to a session: every administrator can open it, and has to confirm their identity for that. The audit log has who opened, ended and installed what, never input or output.

**Memory.** Two consoles may be awake on 8 GB; each gets at most a quarter of the memory and all together half. None starts while less than 1.5 GB is available, and below 2 GB none starts at all. When memory runs out, agents go before sites, and one of their commands before the agent.
A console that has been silent for long while nobody looks goes to sleep: tmux notices it, so no process waits for that. An agent goes on with its last conversation when somebody opens it. The state comes from the control groups of the kernel; nothing asks regularly.
One tool has one console in a folder, because two would take up the same conversation.

**Installing.** Claude Code comes from Anthropic's apt repository with a pinned key. Codex and OpenCode come from npm, without npm or Node.js: the agent checks the signature of the registry with pinned keys, then the hash, and runs no script of the package.
The signature proves what the registry delivered, not that the vendor's account was safe. So only versions that are at least three days old are taken. Files belong to root and exist once for all workspaces; the updaters of the tools are off.

**Accounts.** People sign in inside the console, with the dialog of the tool. The panel never asks for these accounts, stores or reads them, and backups don't hold them.

**Not offered to AI agents.** No operation has `x-mcp`: an AI must not open a console.
