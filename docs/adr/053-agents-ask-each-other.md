# 53. Agents ask each other (decided on 31 December 2026, being built)

**Goal:** while one coding agent works, it asks another for a check or a second opinion, by itself, by a fixed arrangement of the person: "after a larger change ask Codex for mistakes". The wish that began the studio (ADR 49).

**Not the reviewer.** The reviewer has a key of its own and is held by the panel. Here the agents of a workspace use the sign-ins that they already have there. An agent could always start another one in its console; this makes it comfortable, sets it up once for all of them, and gives it sensible limits. **It adds no right.**

## Decision
1. **For each workspace, off by default,** in its settings, with a confirmed identity. Off removes the files; no process, no request.
2. **A list of up to 8 helpers.** Each has a name (`review`, `second-opinion`; small letters, digits, dashes), an agent, optionally a model, and one line that says when to ask. Two are proposed. The list is root's, beside the home of the workspace, so an agent can't turn a name into another program.
3. **How an agent learns of it:** a skill `ask-helper` in `~/.agents/skills` (Codex, OpenCode, Antigravity, Vibe, Pi) and `~/.claude/skills` (Claude Code). The lines of the person stand in its text, never in its head, where permissions could be given.
4. **How it asks:** `/usr/lib/bulwarkcp/coding/bcp-ask <name>`, always with the whole path, since `PATH` begins with a folder of the workspace. The question comes on standard input. The tool is started by its whole path, with a cleaned environment, the model as one checked word.
5. **The helper never starts in the project.** A cloned project can bring settings that run commands, and here nobody is asked whether to trust it. So it starts in an empty folder and reads the project only through the functions of the reviewer (`list_files`, `read_file`, `search`, ADR 49), which serve only folders below `work/`. Its own tools for commands, files, the web and further agents are off by options, or refused by a hook where there is no option (Antigravity). It uses the home of the workspace for the sign-in alone: own settings, hooks, plugins and servers of the person stay out, because they could give functions back. Only the person's instructions reach Codex (`~/.codex/AGENTS.md`) and Vibe (`~/.vibe/AGENTS.md`), which have no option against it; they are text and bring no function.
   **Only agents for which this was tried** with a hostile project can be helpers; the others aren't offered. All six passed, see below.
6. **Limits against loops and costs:** a helper can't ask on; one question at a time for each workspace; 10 minutes; 80 rounds with the model (Codex tells only its calls: 160 of them); answers up to 60 KB; 30 questions a day. The user of the workspace could get around them, and the page doesn't call them security.
7. **Memory:** the helper runs inside the unit of the console that asks and shares its limit.
8. **No conversation is kept,** so a sleeping console never goes on with one that a helper had.
9. **The answer is foreign text.** The skill says that it is an opinion to check, not an order.
10. **Costs and terms:** it uses the plan or key with which the person signed in there, in the unmodified program of the vendor, started by the person's own agent. The page says that this uses up the plan.

**Operation of the agent:** `coding.helpers_set` (workspace and list; empty removes it).

## Tried on 31 December 2026
Claude Code 2.1.358, Codex 0.180.0, OpenCode 2.7.0, Antigravity 1.6.6, Mistral Vibe 3.2.10 and Pi 1.12.0, each with the home of a workspace, a project whose settings start commands, and a model that was steered to break out. Started in that project, the same traps ran in every tool; as a helper none did. No tool of its own worked, the sign-in files stayed as they were (Claude Code renews its own one properly), and `--continue` in a console never went on with a question.

What the trial changed or decided:
- Claude Code runs without `--safe-mode`, which also drops our functions. Empty lists of tools and sources of settings, no hooks and only our server do the same.
- **The home folder has traps, too.** With servers, hooks and plugins of a person there, those of Antigravity (`~/.gemini/config`) and Pi (`~/.pi/agent/mcp.json`) started. Now Antigravity gets an empty home in which only the sign-in, its settings file and the number of the installation are links. A link to the whole folder would be wrong: in a new home Antigravity moves servers, plugins and skills out of it, and they would be gone with the empty home. Pi runs without its part for servers; our own extension asks `bcp-ask --files` directly.
- Antigravity offers further agents, workflows and a web search, which no permission covers. A hook of our plugin (`bcp-ask --gate`) refuses every function but ours.
- **The folder of a question** is `~/.consoles/ask-…`, never the temporary folder of the agent that asks: there a command inside of its sandbox could leave settings that the asked tool runs outside of it. The sandboxes of Codex and Vibe let commands write only to the project, `/tmp` and `TMPDIR`; that of Claude Code to the project and its own temporary folder. Antigravity's `--sandbox` closed nothing in the trial, not even the home folder. OpenCode and Pi have none. OpenCode takes its settings from a folder of root.
- OpenCode always keeps a conversation. It gets a name of its own and is deleted afterwards. Antigravity's stays in the empty home and goes with it. OpenCode's server listens on the loopback of the workspace, which only its own user reaches.
- `variables`: only the one in which a tool looks for its key (OpenCode and Pi: that of the company in the name of the model), read from its file and not from the environment of the agent that asks.
- OpenCode and Pi need company and model; without them OpenCode took another company for which it found a key. The others use the tool's own default, not the choice of the person's consoles.
- What a person can't see is taken out of an answer: control characters, tags of Unicode, characters without width.
- The time includes the end of all programs of the tool, also of those that left its group. Calls of our functions are counted as for the reviewer (150 calls, 3 MB); who goes on is stopped.
- A person's own skill named `ask-helper` is never replaced: saving stops with a message. Switching off keeps it, too.
- The list isn't in backups, like the workspaces; a restore keeps that of this server. A tool that is removed stays in the list, and `bcp-ask` says that it is gone.

## Not done
A lead agent that hands out work and merges the results: the board does this with a person (ADR 50). Asking agents of another workspace.
