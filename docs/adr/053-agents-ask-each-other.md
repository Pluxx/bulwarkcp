# 53. Agents ask each other (decided on 31 December 2026, being built)

**Goal:** while one coding agent works, it asks another for a check or a second opinion, by itself, by a fixed arrangement of the person: "after a larger change ask Codex for mistakes". The wish that began the studio (ADR 49).

**Not the reviewer.** The reviewer has a key of its own and is held by the panel. Here the agents of a workspace use the sign-ins that they already have there. An agent could always start another one in its console; this makes it comfortable, sets it up once for all of them, and gives it sensible limits. **It adds no right.**

## Decision
1. **For each workspace, off by default,** in its settings, with a confirmed identity. Off removes the files; no process, no request.
2. **A list of up to 8 helpers.** Each has a name (`review`, `second-opinion`; small letters, digits, dashes), an agent, optionally a model, and one line that says when to ask. Two are proposed. The list is root's, beside the home of the workspace, so an agent can't turn a name into another program.
3. **How an agent learns of it:** a skill `ask-helper` in `~/.agents/skills` (Codex, OpenCode, Antigravity, Vibe, Pi) and `~/.claude/skills` (Claude Code). The lines of the person stand in its text, never in its head, where permissions could be given.
4. **How it asks:** `/usr/lib/bulwarkcp/coding/bcp-ask <name>`, always with the whole path, since `PATH` begins with a folder of the workspace. The question comes on standard input. The tool is started by its whole path, with a cleaned environment, the model as one checked word.
5. **The helper never starts in the project.** A cloned project can bring settings that run commands, and here nobody is asked whether to trust it. So it starts in an empty folder and reads the project only through the functions of the reviewer (`list_files`, `read_file`, `search`, ADR 49), which serve only folders below `work/`. Its own tools for commands, files and further agents are off by options. It uses the home of the workspace, and with it the sign-in and the person's own settings.
   **Only agents for which this was tried** with a hostile project can be helpers; the others aren't offered.
6. **Limits against loops and costs:** a helper can't ask on; one question at a time for each workspace; 10 minutes; answers up to 60 KB; 30 questions a day. The user of the workspace could get around them, and the page doesn't call them security.
7. **Memory:** the helper runs inside the unit of the console that asks and shares its limit.
8. **No conversation is kept,** so a sleeping console never goes on with one that a helper had.
9. **The answer is foreign text.** The skill says that it is an opinion to check, not an order.
10. **Costs and terms:** it uses the plan or key with which the person signed in there, in the unmodified program of the vendor, started by the person's own agent. The page says that this uses up the plan.

**Operation of the agent:** `coding.helpers_set` (workspace and list; empty removes it).

## Not done
A lead agent that hands out work and merges the results: the board does this with a person (ADR 50). Asking agents of another workspace.
