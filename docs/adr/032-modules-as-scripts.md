# 32. Modules as scripts

**A module** is one text file, `<name>.star`, that an owner adds while the panel runs. It isn't compiled, isn't part of the panel's package and isn't installed by dpkg.
The first ones are `modules/minecraft-mods.star` and `modules/minecraft-players.star`: two small ones are easier to agree to, and only the second works in the background. The LLM Module stays a pack (ADR 29): it streams, holds keys and books costs.

| The panel | The script |
|---|---|
| who may see and change what, confirmation, audit | where to look, what fits together, what to say |
| draws the page from blocks: text, notice, table, form, buttons | describes the page as such blocks |
| backup, applying, waiting until the app is healthy, going back | proposes a change: fields, variables and its own notes |
| which fields and variables of a recipe a module may set and which commands it may send (`module` in the recipe), with a pattern for each | which of them, and when |

**Language:** Starlark (`go.starlark.net`), a small dialect of Python made for being embedded. It has no files, network, clock or processes, always ends (limit of steps) and gives the
same result for the same input. The runner adds `http_get(url, params)` for JSON over HTTPS, only to the hosts of the header, without redirects to others.

**Header.** The first lines are comments, `# key: value`: `bulwarkcp-module: 1` (version of this contract), `name`, `title`, `summary`, `version`, `author`, `recipes`, `hosts`, and `background: yes` if it has a `tick`. The panel reads
them without running anything and shows them before the owner agrees. Another set of hosts or recipes in a newer version needs a new agreement; so does every other change, because the
agreement is for the SHA-256 of the file. The version before stays as the way back.

**Process.** `bulwarkcp-script` (part of the panel, idle on disk) runs like a pack: one confined process for each call, started by systemd through `/run/bulwarkcp/pack-script.sock`, own made-up user, no file
of the server, no local or private addresses, 64 MB. The script travels with each call. The units exist only while there is a module; between calls nothing runs.

**Calls** (one line of JSON each way, at most 3 MB): `check` loads the script. `page(ctx)` returns blocks. `action(ctx, name, args)` returns blocks or `change(...)`. `ctx` has the language, the recipe,
the readable fields of the stack without passwords, and what the module noted last time. `tick(ctx)` see below.

**The console.** `page`, `action` and `tick` may return `ask(commands, action, args)`. The panel sends these commands to the app and makes the same call again, or the named action, with the
answers in `ctx.console` (`command`, `lines`, `ok`; not `ok` if the app isn't running or doesn't answer). At most two rounds of five commands, 64 KB each. `change(..., commands=[...])` sends commands once
somebody has confirmed them; they are shown word for word. A change with nothing but commands and notes has no backup and no restart (`restarts` is false). One that also sets something sends
its commands when the app is healthy again. If one of them fails, the job fails, but the settings stay.

Which commands exist says the recipe: `console: {read, change, background}`, patterns for whole commands. Loading the recipe refuses a pattern that isn't tight: the first word is fixed, every
repetition ends, and only letters, digits, spaces and `_.,:;!?()'+-` can match. So there is no line break, selector (`@a`), slash, quote or color code, whoever wrote the text. The panel checks every
command when the module answers and the worker again before it sends it.

**Work in the background.** `tick(ctx)` is called once a minute, but only for running stacks where a confirmed change has said `background=True` (`stacks.background`). It returns `ask`, `keep(memo, commands)` or
nothing, has no network, and is the only call with `ctx.now`, `ctx.today` and `ctx.zone`: a page or an action must give the same answer twice. Its memo is kept apart from the notes, because it belongs to no
version of the stack: it isn't in the stack's backups or the history (the panel's own backup has it, like the whole database) and is deleted when the work is switched off, the module is removed or the stack is deleted, and after a day without a tick, because it can hold names of players. Only a confirmed change of a module that is
still the same switches the work on: a restore, going back or a job from before the module was removed can't. One runner at a time, in a goroutine of its own that ends with the round, because a console
may hang (5 s for each command); a stack with a job is left out. Ten failures in a row raise an alert, thirty successes in a row end it. It names the reason in the panel's own words: what a script or
an app says is only in the worker's log, since alerts are mailed and read by the assistant. Without such a stack there is one small query a minute and nothing else. One tick in
the test VM: one runner (about 0.1 s, 8 MB) and one console call (0.1 to 0.3 s, 10 MB), one after the other, then both are gone. The first tick starts the runner twice, and each command to the app is one more call. A console call leaves
one line in the agent's log and two in the server's. Docker doesn't end a command whose caller has left, so the recipe limits `rcon-cli` to 30 s.

**Whitelist, operators, worlds.** The running server is right about whitelist and operators: its files keep what is changed by the module or in the game. The image only adds the names from the
form again at each start. So the module changes the running server, and a name that is taken off also leaves the form if it is there, which needs a restart. A world is a folder chosen with `LEVEL`,
always `world` or `world-…`, so that it can't be another folder of the server. None is ever deleted.

**A change** isn't carried out by the script. The panel shows the module's summary and, next to it, its own list of what is set, because the
summary could mislead. The button and the backup aren't up to the module either: there is always one if the stack has a backup plan. When somebody confirms, it runs the action again and goes on only if the same change comes out. Then: backup, new version of the stack,
wait until it is healthy. If it isn't, the stack gets back its previous version and, if a backup was made, its data. The notes of the module belong to the version of the stack, so they go back as well.

**Trust.** A pack is root while it is installed, therefore only ours. A script never is, so an owner may add one from others. What is left: it learns the readable settings of the stacks it is for, can tell them to its
hosts, and can propose bad software for that stack, which runs as the stack's user. What the console answers, such as names of players, also reaches a module with hosts. In the background it can do what the recipe lists
there, for Minecraft: kick and send messages. What players write is text for the script and for the page, and the patterns hold even if a script falls for it. The page says so before the owner agrees. The panel treats every answer as untrusted: known blocks, limits, plain text, links only to the hosts of the header.

**Removing** a module leaves its stacks as they are: the server keeps its mods.

**Left out until needed:** a catalogue with signed scripts (needs the signing key), other schedules than every minute, keys for services such as CurseForge, blocks beyond those above.
