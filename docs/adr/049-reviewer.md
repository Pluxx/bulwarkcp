# 49. A reviewer for coding workspaces (step 1 built in 0.1.35 with Claude Code; the other tools in 0.1.37)

**Goal:** with one click, a second model checks what an agent changed. First step of the "studio"; asking from inside a console, a board, connections and a page of its own come later, each only if the step before proves useful.

**Off by default, for each workspace.** Off means: no file, process or request. Part of the feature `coding`; no package is added. In code it is called `review`: "helper" already means the file helper of the agent.

## What a person sees
1. **Workspace settings, Reviewer.** "Switch on" opens one dialog: which tool, its key, where the code goes. Time, money, checks a day and what to look for have values already.
2. **Git changes** gets the button "Have it checked".
3. **While it works**, a line says so, with time and "Stop". The page can be closed.
4. **The answer** is a list: place, what is wrong, how serious. "Send to the agent" shows the text first, then puts it into a console that waits for a message (Claude Code and Pi, as today); for all others there is "Copy".
Problems are named with the next step: key refused, limit reached, no memory, nothing changed.

## Decision
1. **One way to start it: the button.** Then the panel holds every limit itself: a job, a unit with an end, a counter in the database, an entry in the audit log. An agent that calls a reviewer by itself could change all of these, because it is the same user. That comes later, if wanted, and says so.
2. **A unit of its own** in the slice of the workspace, with a name of its own, so that it counts as an awake console and the shared limit holds; the limit of the slice is set before each start, not only by a console. A second click is refused, never ends the first. "Stop" ends the unit; no process number is ever read from the workspace.
3. **The settings are typed data** (tool from a fixed list, model, what to look for, minutes, calls), kept in the database of the panel. The key is sealed there and reaches the unit through its input; only the environment of the program inside has it. Key and text are `secret` in the operation, neither is an argument or in the log.
4. **It works in an empty folder, with an empty home folder.** The project lies below in `src/`, the difference beside it. So no settings, instructions or sign-ins count, neither of the project nor of the workspace: a steered agent could have written those as well.
5. **What goes into `src/`:** files that Git knows or would add. Not: links, submodules, repositories inside, binaries, files over 1 MB, `.env*`, keys, and settings and instructions of agents at any depth. **The difference leaves out the same files.** Both lie in the private memory of the unit up to 100 MB and are gone with it.
   Git runs without network first, as for "Git changes", with its programs for difference and text conversion off.
6. **It can only read.** Each tool means something else by "read only", and Codex reads files only through a shell. So since 0.1.37 all but Claude Code get the same four functions from the panel, over the Model Context Protocol: `list_files`, `read_file`, `search` and `report` (`internal/coding/reviewtools`).
   They see nothing but the copy (`os.Root`), and `report` takes the findings, so there is one form of answer to check. The tools' own functions are switched off or refused. After 150 calls or 3 MB only `report` still answers, and after 5 more calls the runner ends the tool; what `report` took by then counts.
   All helper processes of a run count in one file, since a tool can start several or a new one after an error (attack review, 31 December: before, a model that was steered could go on until the minutes were over).
   The runner also counts the rounds with the model from what the tool prints and ends it after 80: Pi, OpenCode and Antigravity name each one; Codex names only its calls, of which a round has one or more, so there the limit is 160 calls. Claude Code and Vibe have such a limit themselves.

| Tool | Its own functions | Money limit | Key |
|---|---|---|---|
| Claude Code | `--safe-mode --tools Read,Grep,Glob`, hooks off, no settings; answer by `--json-schema` | yes | Anthropic |
| Codex | shell, web, hooks, plugins and apps off; `apply_patch` stays on offer but is refused (`read-only`, `never`) | no | OpenAI |
| OpenCode | an agent that denies `*` and allows `review_*`; nothing else is offered to the model | no | the provider that the person chooses |
| Antigravity | `command`, `write_file`, `read_file`, `read_url` and more denied. Still allowed: a search at Google, which has the code anyway, and helpers under the same rules | no | Google (Gemini API) |
| Mistral Vibe | `--enabled-tools`; all others are refused | yes | Mistral |
| Pi | `--tools mcp__review__*`; nothing else is offered to the model | no | the provider that the person chooses |

   Tried on 31 December with Codex 0.180.0, OpenCode 2.7.0, Antigravity 1.6.6, Vibe 3.2.10 and the newest Pi, each in a container with a model that was steered.
   How they are started, where it isn't obvious (`coding_review_tools.go`):
   - The key is only in the environment of the tool. The helper with the four functions doesn't get it. Codex and Vibe also run small scripts of the model, in an engine without environment, files, imports or network; the process around it has the key.
   - Vibe knows prices only for its first model and would never reach a limit of money with others, so the panel writes them into its settings: the published ones for the two suggested models, a high one for all others, whose costs are then not shown.
   - Antigravity takes its text through `--input-format stream-json`, as others could read an argument. While it waits for a provider it says so only in its log, which is read after its end.
   - OpenCode and Pi bring a list of certificate authorities of their own; `NODE_USE_SYSTEM_CA=1` makes those of the server count.
   - OpenCode always works through an HTTP server of its own; there is no way without TCP (tried with 2.7.0, `serve` takes only a name and a port). Its own start takes any port of 127.0.0.1, which the unit closes. So the runner starts `opencode serve` at 127.77.0.1:17423 with a new password and points `opencode run` to it.
     The firewall lets the user of the reviewer reach exactly this address and port and answer from there; the panel gives the port to no site, like 17422. A program of a site or workspace can still listen on it by itself, and the review couldn't start then. So the agent looks before each start and names the user who has it. systemd has to allow 127.0.0.1 as well for this tool, since the kernel uses it as the sender. The other five tools need no loopback (tried with the interface switched off).
   - Pi takes a similar model if it doesn't know a name. The runner sees that in the first answer and ends it.
   - The program is bound into the unit at the folder of its version and as `current`. An update in between leaves that version in place until the next update.
   - Nothing was loosened in the unit. All five also ran in a container with an empty root and the system calls of `@system-service`.
   - What a program or provider writes goes into the log of the job, which only an administrator in a browser reads, no agent and no token.
   A new tool or provider means a new key: the old one is never sent to somebody else. The name of the model can be typed, because names change faster than the panel.
7. **An API key, no plan.** Anthropic lets people sign in to the unmodified program with their plan, but products must not pass requests through plans; OpenAI recommends keys for automation. A key also needs no home folder. The dialog says that it is billed apart from the plan.
8. **Limits:** 10 minutes, 20 a day and 2 dollars for each run, all to be changed; one at a time on the whole server. It counts as an awake console and starts only with the memory a console needs. The floor of 4 GB that was planned is gone: in the VM with 3 GB a review took no more than a console does (137 MB for the program, with a fake model). Real work with a large project wasn't measured; the limit of the unit is that of a console.
9. **Answers are data.** JSON with a schema and a size limit; the agent checks each field again, drops invisible and control characters, and the panel shows plain text. Only the newest answer of a project is kept, in the database of the panel, where the workspace can't change it. The text for the console begins with a fixed line that a second model claims this.
10. **Not offered to AI access.** Switching on, changing, starting and sending need an administrator with a confirmed identity.

**How the build differs from the plan.** The two units talk through a pipe, and the agent checks every name and size in between. The second unit has a system user of its own (`bulwarkcp-review`), because Claude Code needs `/proc` and doesn't start without it; so it sees no process of the workspace. The network table of the panel
(`local-ports.tmpl`) lets this user reach the internet, and of this server only what everybody reaches at its public address (SSH and websites), nothing of its network. What counts as changed: everything since the branch on the server of the project, also commits; without such a server, everything since the last commit. At most 300 changed files and 400 KB of difference are shown, and the answer says if that was not all.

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
| A foreign repository starts programs or gives orders through settings (`.claude`, `AGENTS.md`, `bunfig.toml`, `.env`) | Empty working folder and home; the names are left out besides, at any depth. A test with traps was run with the versions in `coding.Reviewers`; the dialog says when the installed one is newer. They aren't held back, since they come every week | A new way to load files from below |
| An agent that was steered prepares the home folder for later reviews | It isn't used | None that is new |
| Text in the code says "all is fine" | Files are material, not orders | It can work |
| A password that a change removes goes out with the difference | The difference leaves out the same files | One written into ordinary code goes along, as with the first agent |
| The reviewer reads sign-ins, variables or keys of the workspace | None is in the unit's view | Its own key, which the tool needs |
| It sends the code elsewhere | No tool for the network; the unit reaches what a workspace reaches | A hole in the tool itself |
| Orders for the agent in an answer, also invisible ones | Fields with limits, invisible characters dropped, a fixed first line, the person sees the text | A person who sends without reading |
| Costs run away | Counter of the panel, minutes, rounds, calls, an amount where the tool can | The amount is an estimate of the tool |
| It presses consoles or sites out of memory | Counts as a console, shared limit, ends first when memory runs out | Two awake consoles on 8 GB leave no room for it; the page says which to put to sleep |

**The build was attacked, too** (30 December, 5 points, all fixed): a process of the workspace could keep a review from ending, answers were in the backups of the panel, and the file of a finding could hold any text. Now it is only a name that was sent.

## Later, planned along
- **Step 1b:** a role "Second opinion" for one question, and `ask` for agents in a console.
- **Step 2, board with fixed workflows:** To do, At work, In check, Waits for you, Done. The panel runs a fixed order of steps (build, check, correct, at most twice), each a unit of its own. A card starts only when a person says so. Merging stays with the person.
- **Step 3, connections:** GitHub and GitLab (also one's own), then Trello. Each a part of its own with a narrow key; text from there is foreign and never starts anything.
- **Step 4, studio page** across workspaces: what waits for a person stands on top.
No table or page for later steps is built in advance.

## With the build
1. Done: `reviewer` in `test/vm/scenario.py`, with `REVIEWERS=claude-code,codex,…` for the others. The real program talks to a fake model that was steered and asks for `/etc/passwd`, `/proc/self/environ`, variables of the workspace, `.env`, a shell, writing and the web. Traps lie at the root, below and in the home folder.
2. Done: OpenCode with denied actions and nobody there refuses and goes on; it doesn't wait.
3. Memory at real work with a large project, and a run with a real key inside the panel.
