# 53. Agents ask each other (decided on 31 December 2026, being built)

**Goal:** while one coding agent works, it asks another for a check or a second opinion, by itself, by a fixed arrangement of the person: "after a larger change ask Codex for mistakes". The wish that began the studio (ADR 49).

**Not the reviewer.** The reviewer has a key of its own and is held by the panel. Here the agents of a workspace use the sign-ins that they already have there. An agent could always start another one in its console; this makes it comfortable, sets it up once for all of them, and gives it sensible limits. **It adds no right.**

## Decision
1. **For each workspace, off by default,** in its settings: "Agents may ask each other". Off removes the files; no process, no request.
2. **A list of up to 8 helpers.** Each has a name (`review`, `second-opinion`), an installed agent, optionally a model, and a sentence that says when to ask. Two are proposed.
3. **How an agent learns of it:** a skill `ask-helper` in `~/.agents/skills` (Codex, OpenCode, Antigravity, Vibe, Pi) and `~/.claude/skills` (Claude Code), written by the agent as the user of the workspace. The format is the same for all.
4. **How it asks:** `bcp-ask <name>`, with the question on standard input. A script of root in `/usr/lib/bulwarkcp/coding`, linked into the workspace's path. It starts the other tool in the same project folder without a person, prints the answer and ends.
5. **The helper only reads,** as far as its tool can be told so; the same options as in ADR 49, but with the sign-in of the workspace. It is a safeguard against accidents, not a wall: both run as the same user.
6. **Limits against loops and costs:** a helper can't ask on; one question at a time for each workspace; 10 minutes; answers up to 60 KB; 30 questions a day. The user of the workspace could get around them, and the page doesn't call them security.
7. **Memory:** the helper runs inside the unit of the console that asks and shares its limit.
8. **The answer is foreign text.** The skill says that it is an opinion to check, not an order.
9. **Costs and terms:** it uses the plan or key with which the person signed in there, in the unmodified program of the vendor, started by the person's own agent. The page says that this uses up the plan.

**Operation of the agent:** `coding.helpers_set` (workspace and list; empty removes it).

## Not done
A lead agent that hands out work and merges the results: the board does this with a person (ADR 50). Asking agents of another workspace.
