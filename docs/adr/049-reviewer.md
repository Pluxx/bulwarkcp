# 49. A reviewer for coding workspaces (proposed, nothing built)

**Goal:** with one click, a second model checks what an agent changed. First step of the "studio"; asking from inside a console, a board, connections and a page of its own come later, each only if the step before proves useful.

**Off by default, for each workspace.** Off means: no file, process or request. Part of the feature `coding`; no package is added. In code it is called `review`: "helper" already means the file helper of the agent.

## What a person sees
1. **Workspace, Reviewer.** "Switch on" opens one dialog: which tool, its key, where the code goes. Time, calls a day and what to look for have values already.
2. **Git changes** gets the button "Have it checked".
3. **While it works**, a line says so, with time and "Stop". The page can be closed.
4. **The answer** is a list: place, what is wrong, how serious. "Send to the agent" shows the text first, then puts it into a console that waits for a message (Claude Code and Pi, as today); for all others there is "Copy".
Problems are named with the next step: key refused, limit reached, no memory, nothing changed.

## Decision
1. **One way to start it: the button.** Then the panel holds every limit itself: a job, a unit with an end, a counter in the database, an entry in the audit log. An agent that calls a reviewer by itself could change all of these, because it is the same user. That comes later, if wanted, and says so.
2. **A unit of its own** in the slice of the workspace, with a name of its own, so that it counts as an awake console and the shared limit holds; the limit of the slice is set before each start, not only by a console. A second click is refused, never ends the first. "Stop" ends the unit; no process number is ever read from the workspace.
3. **The settings are typed data** (tool from a fixed list, model, what to look for, minutes, calls), kept in the database of the panel. The key is sealed there and reaches the unit as a file in its private memory. Key, model and text are `secret` in the operation, none is an argument or in the log.
4. **It works in an empty folder, with an empty home folder.** The project lies below in `src/`, the difference beside it. So no settings, instructions or sign-ins count, neither of the project nor of the workspace: a steered agent could have written those as well.
5. **What goes into `src/`:** files that Git knows or would add. Not: links, submodules, repositories inside, binaries, files over 1 MB, `.env*`, keys, and settings and instructions of agents at any depth. **The difference leaves out the same files.** Both lie in the private memory of the unit up to 100 MB and are gone with it.
   Git runs without network first, as for "Git changes", with its programs for difference and text conversion off.
6. **It can only read.** Only tools take part that can switch off writing and commands themselves:

| Tool | How | State |
|---|---|---|
| Claude Code | `-p --safe-mode --tools Read,Grep,Glob --permission-prompts none --setting-sources "" --strict-mcp-config --no-session-persistence`, hooks off | tried with 2.1.358, see below |
| OpenCode | an agent of our own that denies `edit`, `shell`, `subagent`, `webfetch`, `websearch`, `external_directory` | to try |
| Codex | its read-only mode needs a sandbox that workspaces keep closed | not at first |

7. **An API key, no plan.** Anthropic lets people sign in to the unmodified program with their plan, but products must not pass requests through plans; OpenAI recommends keys for automation. A key also needs no home folder. The dialog says that it is billed apart from the plan.
8. **Limits:** 10 minutes, 20 a day, one at a time for each workspace, at Claude Code an amount for each run. It starts only with the memory a console needs, and not below 4 GB.
9. **Answers are data.** JSON with a schema and a size limit; the agent checks each field again, drops invisible and control characters, and the panel shows plain text. Only the newest answer of a project is kept, in the database of the panel, where the workspace can't change it. The text for the console begins with a fixed line that a second model claims this.
10. **Not offered to AI access.** Switching on, changing, starting and sending need an administrator with a confirmed identity.

**Tried:** a project with a hook and an MCP server in its settings. A plain `claude -p` ran both at once, without a question. With the options above (without `--safe-mode`) neither ran, a file outside the folder was refused, and there was no tool to write with.

**Tried, whether it is worth it (30 December, Claude Sonnet, with the options above):** twelve reviews of files of this project, ten with one mistake put back in (most of them real ones from its history), two as they are. The reviewer knew nothing about it.
Five mistakes were found with the right reason, one in part, four were missed. Four other findings were checked and were **real mistakes in the released 0.1.34**, among them restore points that could not be made at all; they are fixed.
Several further findings were small or not checked. A review took 24 to 96 seconds and cost 0.11 to 0.59 dollars at API prices, 0.34 on average. One model, one run and one project: enough to go on, not a measure of quality.

## What this can't do
A review finds some mistakes, invents others and proves nothing when it is empty. The page says so.
The agent and the reviewer see the same project, so a text in it can try to steer both. The wall that holds is the unit: it reads a copy, has no sign-in but its own key, and nothing comes back but a list.

## Attack review
A first version of this design was attacked by an independent reviewer on 30 December (12 points); this one has the answers.

| Attack | Answer | Left over |
|---|---|---|
| A foreign repository starts programs or gives orders through settings (`.claude`, `AGENTS.md`, `bunfig.toml`, `.env`) | Empty working folder and home; the names are left out besides, at any depth. A test with traps runs with every tool version | A new way to load files from below |
| An agent that was steered prepares the home folder for later reviews | It isn't used | None that is new |
| Text in the code says "all is fine" | Files are material, not orders | It can work |
| A password that a change removes goes out with the difference | The difference leaves out the same files | One written into ordinary code goes along, as with the first agent |
| The reviewer reads sign-ins, variables or keys of the workspace | None is in the unit's view | Its own key, which the tool needs |
| It sends the code elsewhere | No tool for the network; the unit reaches what a workspace reaches | A hole in the tool itself |
| Orders for the agent in an answer, also invisible ones | Fields with limits, invisible characters dropped, a fixed first line, the person sees the text | A person who sends without reading |
| Costs run away | Counter of the panel, minutes, an amount | The amount is an estimate of the tool |
| It presses consoles or sites out of memory | Counts as a console, shared limit, ends first when memory runs out | Two awake consoles on 8 GB leave no room for it; the page says which to put to sleep |

## Later, planned along
- **Step 1b:** a role "Second opinion" for one question, and `ask` for agents in a console.
- **Step 2, board with fixed workflows:** To do, At work, In check, Waits for you, Done. The panel runs a fixed order of steps (build, check, correct, at most twice), each a unit of its own. A card starts only when a person says so. Merging stays with the person.
- **Step 3, connections:** GitHub and GitLab (also one's own), then Trello. Each a part of its own with a narrow key; text from there is foreign and never starts anything.
- **Step 4, studio page** across workspaces: what waits for a person stands on top.
No table or page for later steps is built in advance.

## With the build
1. The trap test for both tools in the VM, with traps at the root, below and in the home folder, and absolute paths to sign-ins, variables and `/proc`.
2. OpenCode with denied actions and nobody there: does it refuse or wait? If it waits, step 1 comes with Claude Code alone.
3. Memory at real work, for the limit of 4 GB.
