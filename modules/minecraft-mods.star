# bulwarkcp-module: 1
# name: minecraft-mods
# title: Mods and plugins
# summary: Finds mods, plugins and data packs on Modrinth that fit your Minecraft server, installs them with what they need, and keeps them up to date.
# version: 1.0.0
# author: BulwarkCP
# recipes: minecraft-java
# hosts: api.modrinth.com, modrinth.com

# The list of mods lives in the notes, with exact versions. The image gets it as MODRINTH_PROJECTS and downloads the files itself.
# An entry: p project, v version, n number of the version, t title, k "mod" or "datapack", c release, beta or alpha,
# w date of the version, a only there because others need it, d projects it needs, x projects or versions it doesn't work with.

API = "https://api.modrinth.com/v2"
MAX_MODS = 150
SINGLE = 5  # up to so many projects are asked one by one
BATCH = 350  # versions in one request
PAGE = 20  # search results

LOADERS = {
    "VANILLA": [],
    "PAPER": ["paper", "spigot", "bukkit"],
    "PURPUR": ["purpur", "paper", "spigot", "bukkit"],
    "FABRIC": ["fabric"],
    "FORGE": ["forge"],
    "NEOFORGE": ["neoforge"],
}
PLUGINS = ["PAPER", "PURPUR"]
NAMES = {"VANILLA": "Vanilla", "PAPER": "Paper", "PURPUR": "Purpur", "FABRIC": "Fabric", "FORGE": "Forge", "NEOFORGE": "NeoForge"}
CHANNELS = {"release": 2, "beta": 1, "alpha": 0}
ID_LETTERS = "ABCDEFGHIJKLMNOPQRSTUVWXYZabcdefghijklmnopqrstuvwxyz0123456789"

EN = {
    "mods": "Mods",
    "plugins": "Plugins",
    "datapacks": "Data packs",
    "vanilla": "Vanilla takes data packs only. For mods or plugins, set the server type of the app to Paper, Fabric, Forge or NeoForge.",
    "latest": "The Minecraft version of this server is {version}, so it can change with every restart, and mods would stop working. Set a fixed version first. The world may already be on the newest one, and going back can destroy it.",
    "set_first": "Set a fixed Minecraft version first.",
    "other_type": "These mods were chosen for {old}, but the server is {new} now. Remove them, or change the server type back.",
    "other_version": "These mods were chosen for Minecraft {old}, but the server is set to {new}. Check which versions fit.",
    "check_version": "Check for {version}",
    "installed": "Installed",
    "nothing": "Nothing installed yet",
    "name": "Name",
    "version": "Version",
    "newest": "New version",
    "needed_by": "Needed by {names}",
    "remove": "Remove",
    "remove_all": "Remove all {things}",
    "check_updates": "Check for updates",
    "change_version": "Change Minecraft version",
    "fix_version": "Set a fixed version",
    "find": "Search Modrinth",
    "kind": "Kind",
    "search": "Search",
    "results": "{things} for {server} {version}",
    "no_results": "Nothing found that fits this server",
    "description": "Description",
    "downloads": "{n} downloads",
    "add": "Add",
    "is_installed": "Installed",
    "more": "More results",
    "back": "Back",
    "minecraft_version": "Minecraft version",
    "now": "{version} (now)",
    "is_newest": "{version} (newest)",
    "continue": "Continue",
    "up_to_date": "Everything is up to date.",
    "not_found": "{names}: no version found that fits {version} any more.",
    "update": "Update",
    "update_all": "Update all",
    "line_add": "New: {name} {version}",
    "line_add_for": "New: {name} {version}, needed by {names}",
    "line_remove": "Removed: {name}",
    "line_orphan": "Removed: {name}, because nothing needs it any more",
    "line_update": "{name}: {old} → {new}",
    "line_version": "Minecraft: {old} → {new}",
    "line_same": "Unchanged: {n}",
    "add_title": "Add {name}",
    "remove_title": "Remove {name}",
    "update_title": "Update {name}",
    "update_all_title": "Update {n} entries",
    "version_title": "Set Minecraft to {version}",
    "warn_channel": "{name} {version} is a test version ({channel}).",
    "warn_needs": "{name} needs {need}, but there is no version of it for this server.",
    "warn_elsewhere": "{name} needs something that is not on Modrinth: {need}",
    "warn_still_needed": "Without {name}, this will probably stop working: {names}",
    "warn_world": "Blocks and items that only come from this mod disappear from the world.",
    "warn_conflict": "{a} and {b} don't work together.",
    "warn_downgrade": "This version is older than one that this world may have used. Minecraft can't convert a world back: it can be damaged or fail to load. Do this only with a new world or a backup from that time.",
    "warn_upgrade": "The world is converted at the first start. The only way back is the backup.",
    "warn_server": "If {server} has no build for this version yet, the server doesn't start and the panel goes back to the version before.",
    "warn_dropped": "No version for Minecraft {version}, so it is removed: {names}",
    "warn_kept": "No version for Minecraft {version}, but it stays: {names}. The server may not start with it.",
    "preview": "What happens with Minecraft {version}",
    "no_fit": "No version found",
    "stays": "Stays",
    "some_missing": "Not everything has a version for Minecraft {version}. You can wait, go on without these, or keep them at your own risk.",
    "go_without": "Go on without them",
    "go_with": "Keep them anyway",
    "no_project": "This project does not exist on Modrinth any more.",
    "no_version": "{name} has no version for {server} {version} that runs on a server.",
    "is_there": "{name} is already installed.",
    "not_there": "This entry is not in the list any more. Go back and look again.",
    "too_many": "This page can manage up to {n} entries.",
    "bad_version": "Minecraft {version} is not a release.",
    "same_version": "The server already uses this version, and everything fits.",
}

DE = {
    "datapacks": "Datenpakete",
    "vanilla": "Vanilla kann nur Datenpakete laden. Für Mods oder Plugins muss der Servertyp der App Paper, Fabric, Forge oder NeoForge sein.",
    "latest": "Als Minecraft-Version ist {version} eingestellt. Sie kann sich also bei jedem Neustart ändern, und Mods würden nicht mehr laufen. Lege zuerst eine feste Version fest. Die Welt kann schon auf der neuesten sein, und ein Schritt zurück kann sie zerstören.",
    "set_first": "Lege zuerst eine feste Minecraft-Version fest.",
    "other_type": "Diese Mods wurden für {old} ausgewählt, der Server ist jetzt aber {new}. Entferne sie, oder stelle den Servertyp zurück.",
    "other_version": "Diese Mods wurden für Minecraft {old} ausgewählt, eingestellt ist aber {new}. Prüfen Sie, welche Versionen passen.",
    "check_version": "Für {version} prüfen",
    "installed": "Installiert",
    "nothing": "Noch nichts installiert",
    "newest": "Neue Version",
    "needed_by": "Benötigt von {names}",
    "remove": "Entfernen",
    "remove_all": "Alle {things} entfernen",
    "check_updates": "Nach Updates suchen",
    "change_version": "Minecraft-Version ändern",
    "fix_version": "Feste Version festlegen",
    "find": "Bei Modrinth suchen",
    "kind": "Art",
    "search": "Suchen",
    "results": "{things} für {server} {version}",
    "no_results": "Nichts gefunden, was zu diesem Server passt",
    "description": "Beschreibung",
    "downloads": "{n} Downloads",
    "add": "Hinzufügen",
    "is_installed": "Installiert",
    "more": "Weitere Treffer",
    "back": "Zurück",
    "minecraft_version": "Minecraft-Version",
    "now": "{version} (jetzt)",
    "is_newest": "{version} (neueste)",
    "continue": "Weiter",
    "up_to_date": "Alles ist auf dem neuesten Stand.",
    "not_found": "{names}: keine Version gefunden, die noch zu {version} passt.",
    "update": "Aktualisieren",
    "update_all": "Alle aktualisieren",
    "line_add": "Neu: {name} {version}",
    "line_add_for": "Neu: {name} {version}, benötigt von {names}",
    "line_remove": "Entfernt: {name}",
    "line_orphan": "Entfernt: {name}, weil es nicht mehr benötigt wird",
    "line_same": "Unverändert: {n}",
    "add_title": "{name} hinzufügen",
    "remove_title": "{name} entfernen",
    "update_title": "{name} aktualisieren",
    "update_all_title": "{n} Einträge aktualisieren",
    "version_title": "Minecraft auf {version} setzen",
    "warn_channel": "{name} {version} ist eine Testversion ({channel}).",
    "warn_needs": "{name} benötigt {need}, davon gibt es aber keine Version für diesen Server.",
    "warn_elsewhere": "{name} benötigt etwas, das es bei Modrinth nicht gibt: {need}",
    "warn_still_needed": "Ohne {name} funktioniert das hier wahrscheinlich nicht mehr: {names}",
    "warn_world": "Blöcke und Gegenstände, die nur aus diesem Mod stammen, verschwinden aus der Welt.",
    "warn_conflict": "{a} und {b} vertragen sich nicht.",
    "warn_downgrade": "Diese Version ist älter als eine, die diese Welt schon benutzt haben kann. Minecraft kann eine Welt nicht zurückwandeln: Sie kann beschädigt werden oder nicht mehr laden. Mach das nur mit einer neuen Welt oder einem Backup aus dieser Zeit.",
    "warn_upgrade": "Die Welt wird beim ersten Start umgewandelt. Zurück geht es nur mit dem Backup.",
    "warn_server": "Falls es {server} für diese Version noch nicht gibt, startet der Server nicht, und das Panel kehrt zur vorigen Version zurück.",
    "warn_dropped": "Keine Version für Minecraft {version}, wird deshalb entfernt: {names}",
    "warn_kept": "Keine Version für Minecraft {version}, bleibt aber: {names}. Der Server startet damit vielleicht nicht.",
    "preview": "Das passiert mit Minecraft {version}",
    "no_fit": "Keine Version gefunden",
    "stays": "Bleibt",
    "some_missing": "Nicht alles hat eine Version für Minecraft {version}. Sie können warten, ohne diese Einträge weitermachen oder sie auf eigenes Risiko behalten.",
    "go_without": "Ohne sie weitermachen",
    "go_with": "Trotzdem behalten",
    "no_project": "Dieses Projekt gibt es bei Modrinth nicht mehr.",
    "no_version": "{name} hat keine Version für {server} {version}, die auf einem Server läuft.",
    "is_there": "{name} ist schon installiert.",
    "not_there": "Dieser Eintrag ist nicht mehr in der Liste. Geh zurück und sieh noch einmal nach.",
    "too_many": "Diese Seite kann bis zu {n} Einträge verwalten.",
    "bad_version": "Minecraft {version} ist keine fertige Version.",
    "same_version": "Der Server benutzt diese Version schon, und alles passt dazu.",
}

# What the server is

def server_of(ctx):
    """Everything that the functions below need to know, in one dict."""
    notes = json.decode(ctx.notes) if ctx.notes else {}
    kind = ctx.fields.get("type", "VANILLA")
    game = ctx.fields.get("version", "LATEST")
    return {
        "texts": DE if ctx.language.split("-")[0] == "de" else EN,
        "type": kind,
        "loaders": LOADERS.get(kind, []),
        "game": game,
        "fixed": game.upper() not in ("", "LATEST", "SNAPSHOT"),
        "used": bool(ctx.notes),
        "mods": notes.get("mods", []),
        "old_type": notes.get("type", kind),
        "old_game": notes.get("game", game),
        "seen": notes.get("seen", ""),
    }

def say(s, key, **values):
    return s["texts"].get(key, EN[key]).format(**values)

def things(s, kind, server = None):
    if kind == "datapack":
        return say(s, "datapacks")
    return say(s, "plugins" if (server or s["type"]) in PLUGINS else "mods")

def names(mods):
    return ", ".join([m["t"] for m in mods])

def by_project(mods):
    return {m["p"]: m for m in mods}

def find(s, project):
    mod = by_project(s["mods"]).get(project)
    if not mod:
        refuse(say(s, "not_there"))
    return mod

def family(kind):
    return "PAPER" if kind in PLUGINS else kind

def is_id(text):
    return len(text) == 8 and all([c in ID_LETTERS for c in text.elems()])

def short(text, most = 80):
    letters = list(text.codepoints())
    return text if len(letters) <= most else "".join(letters[:most - 1]) + "…"

def grouped(s, number):
    digits = str(number)
    head = len(digits) % 3
    parts = ([digits[:head]] if head else []) + [digits[i:i + 3] for i in range(head, len(digits), 3)]
    return ("." if s["texts"] == DE else ",").join(parts)

# Modrinth

def chunks(items, size):
    return [items[i:i + size] for i in range(0, len(items), size)]

def get_titles(ids):
    found = {}
    for part in chunks(ids, 75):
        for p in http_get(API + "/projects", {"ids": json.encode(part)}):
            found[p["id"]] = short(p["title"])
    return found

def get_versions(ids):
    found = []
    for part in chunks(ids, BATCH):
        found += http_get(API + "/versions", {"ids": json.encode(part), "include_changelog": False})
    return found

def get_releases():
    """Minecraft releases, newest first."""
    return [v["version"] for v in http_get(API + "/tag/game_version") if v["version_type"] == "release"]

def loaders_for(s, kind):
    return ["datapack"] if kind == "datapack" else s["loaders"]

def fits(s, version, kind, game):
    return (version.get("status", "listed") == "listed" and game in version["game_versions"] and
            version.get("environment") not in ("client_only", "singleplayer_only") and
            any([l in version["loaders"] for l in loaders_for(s, kind)]))

def best(s, versions, kind, game):
    """The newest release, otherwise the newest beta or alpha."""
    good = [v for v in versions if fits(s, v, kind, game)]
    if not good:
        return None
    return max(good, key = lambda v: (CHANNELS.get(v["version_type"], 0), v["date_published"]))

def ask_one(s, project, kind, game):
    versions = http_get("%s/project/%s/version" % (API, project), {
        "loaders": json.encode(loaders_for(s, kind)),
        "game_versions": json.encode([game]),
        "include_changelog": False,
    }, default = [])
    return best(s, versions, kind, game)

def newest(s, items, game):
    """The best version of each (project, kind), or None. Many projects are asked together."""
    if len(items) <= SINGLE:
        return {p: ask_one(s, p, kind, game) for p, kind in items}
    found = {p: None for p, _ in items}
    for kind in ("mod", "datapack"):
        for part in chunks([p for p, k in items if k == kind], 100):
            found.update(ask_many(s, part, kind, game))
    # The search knows the latest version only. When that one is a test version, there may be a release before it.
    unsure = [(p, kind) for p, kind in items if found[p] and found[p]["version_type"] != "release"]
    for p, kind in unsure[:8]:
        found[p] = ask_one(s, p, kind, game) or found[p]
    return found

def ask_many(s, projects, kind, game):
    """One search with these projects tells the latest version that fits for each of them."""
    hits = http_get(API + "/search", {"limit": 100, "facets": json.encode([
        ["project_id:" + p for p in projects],
        ["categories:" + l for l in loaders_for(s, kind)],
        ["versions:" + game],
    ])})["hits"]
    versions = get_versions([hit["latest_version"] for hit in hits if hit.get("latest_version")])
    return {v["project_id"]: v for v in versions if fits(s, v, kind, game)}

def entry(version, title, kind, auto):
    needs, avoid, elsewhere = [], [], []
    for d in version["dependencies"]:
        project = d.get("project_id")
        if d["dependency_type"] == "required" and project:
            needs.append(project)
        elif d["dependency_type"] == "required":
            elsewhere.append(short(d.get("file_name") or d.get("version_id") or "?"))
        elif d["dependency_type"] == "incompatible" and (d.get("version_id") or project):
            avoid.append(d.get("version_id") or project)
    mod = {
        "p": version["project_id"], "v": version["id"], "n": short(version["version_number"], 40), "t": title, "k": kind,
        "c": version["version_type"], "w": version["date_published"], "a": auto, "d": needs, "x": avoid,
    }
    return mod, elsewhere

# Working out a change

def new_plan(s):
    return {"mods": by_project(s["mods"]), "game": s["game"], "warnings": []}

def put(s, plan, version, title, kind, auto):
    mod, elsewhere = entry(version, title, kind, auto)
    plan["mods"][mod["p"]] = mod
    for need in elsewhere:
        plan["warnings"].append(say(s, "warn_elsewhere", name = title, need = need))

def add_needed(s, plan, roots):
    """Adds what the roots need, and what that needs. Returns what has no fitting version, as (name, needed by)."""
    mods, unmet, checked = plan["mods"], [], {}
    for _ in range(10):
        missing = {}
        for p in roots:
            for need in mods[p]["d"]:
                if need not in mods and need not in checked:
                    missing[need] = mods[p]
        if not missing:
            return unmet
        titles = get_titles(list(missing))
        versions = newest(s, [(p, m["k"]) for p, m in missing.items()], plan["game"])
        roots = []
        for p, parent in missing.items():
            checked[p] = True
            title = titles.get(p, p)
            if versions[p]:
                put(s, plan, versions[p], title, parent["k"], True)
                roots.append(p)
            else:
                unmet.append((parent["t"], title))
    return unmet

def drop_unneeded(mods):
    """Removes what came along with others and has no use any more."""
    for _ in range(len(mods)):
        needed = {need: True for m in mods.values() for need in m["d"]}
        orphans = [p for p, m in mods.items() if m["a"] and p not in needed]
        if not orphans:
            return
        for p in orphans:
            mods.pop(p)

def conflicts(mods):
    found = []
    for a in mods.values():
        for b in mods.values():
            if (b["p"] in a["x"] or b["v"] in a["x"]) and (b, a) not in found and a["p"] != b["p"]:
                found.append((a, b))
    return found

def needing(mods, project):
    return [m for m in mods if project in m["d"]]

def lines_of(s, before, after, removed):
    lines, same = [], 0
    for p, m in after.items():
        old = before.get(p)
        if not old and m["a"]:
            lines.append(say(s, "line_add_for", name = m["t"], version = m["n"], names = names(needing(after.values(), p))))
        elif not old:
            lines.append(say(s, "line_add", name = m["t"], version = m["n"]))
        elif old["v"] != m["v"]:
            lines.append(say(s, "line_update", name = m["t"], old = old["n"], new = m["n"]))
        else:
            same += 1
    for p, m in before.items():
        if p not in after:
            lines.append(say(s, "line_remove" if p in removed else "line_orphan", name = m["t"]))
    if same:
        lines.append(say(s, "line_same", n = same))
    return lines

def propose(s, plan, title, removed = [], seen = None):
    """Turns a plan into the change that the panel shows."""
    before, after, game = by_project(s["mods"]), plan["mods"], plan["game"]
    drop_unneeded(after)
    warnings = list(plan["warnings"])
    for p, m in after.items():
        if m["c"] != "release" and (p not in before or before[p]["v"] != m["v"]):
            warnings.append(say(s, "warn_channel", name = m["t"], version = m["n"], channel = m["c"]))
    known = [(a["v"], b["v"]) for a, b in conflicts(before)]
    for a, b in conflicts(after):
        if (a["v"], b["v"]) not in known:
            warnings.append(say(s, "warn_conflict", a = a["t"], b = b["t"]))
    lines = lines_of(s, before, after, removed)
    fields = {}
    if game != s["game"]:
        fields["version"] = game
        lines.insert(0, say(s, "line_version", old = s["game"], new = game))
    env = {}
    if s["used"] or after:  # an empty list has to be there, or the image keeps the files
        env["MODRINTH_PROJECTS"] = ",".join([("datapack:" if m["k"] == "datapack" else "") + m["p"] + ":" + m["v"] for m in after.values()])
        env["MODRINTH_DOWNLOAD_DEPENDENCIES"] = "none"
    notes = {"mods": after.values(), "type": s["type"], "game": game, "seen": seen or s["seen"] or game}
    return change(title, lines = lines, warnings = warnings, fields = fields, env = env, notes = json.encode(notes))

# Pages

def back(s):
    return button(say(s, "back"), "home")

def link(project):
    return "https://modrinth.com/project/" + project

def kinds(s):
    return ["mod", "datapack"] if s["loaders"] else ["datapack"]

def search_form(s, query = "", kind = None):
    fields = [field("q", say(s, "find"), type = "search", value = query)]
    options = [(k, things(s, k)) for k in kinds(s)]
    if len(options) > 1:
        fields.append(field("kind", say(s, "kind"), type = "select", value = kind or options[0][0], options = options))
    return form(fields, button(say(s, "search"), "search", primary = True))

def state_notices(s):
    blocks = []
    if s["type"] == "VANILLA":
        blocks.append(notice(say(s, "vanilla")))
    if not s["fixed"]:
        blocks.append(notice(say(s, "latest", version = s["game"]), tone = "warning"))
    foreign = [m for m in s["mods"] if m["k"] == "mod"]
    if foreign and family(s["old_type"]) != family(s["type"]):
        old, new = NAMES.get(s["old_type"], s["old_type"]), NAMES.get(s["type"], s["type"])
        blocks.append(notice(say(s, "other_type", old = old, new = new), tone = "danger"))
        blocks.append(buttons([button(say(s, "remove_all", things = things(s, "mod", s["old_type"])), "clear", danger = True)]))
    elif s["mods"] and s["fixed"] and s["old_game"] != s["game"]:
        blocks.append(notice(say(s, "other_version", old = s["old_game"], new = s["game"]), tone = "warning"))
        blocks.append(buttons([button(say(s, "check_version", version = s["game"]), "version", args = {"version": s["game"]}, primary = True)]))
    return blocks

def installed_table(s):
    rows = []
    for m in sorted(s["mods"], key = lambda m: m["t"].lower()):
        users = needing(s["mods"], m["p"])
        note = say(s, "needed_by", names = short(names(users), 200)) if users else ""
        rows.append(row(
            [cell(m["t"], note = note, url = link(m["p"])), cell(m["n"], note = "" if m["c"] == "release" else m["c"])],
            [button(say(s, "remove"), "remove", args = {"project": m["p"]}, danger = True)],
        ))
    return table(say(s, "installed"), [say(s, "name"), say(s, "version")], rows, empty = say(s, "nothing"))

def page(ctx):
    """Needs no network, so it also works when Modrinth doesn't."""
    s = server_of(ctx)
    blocks = state_notices(s)
    if not s["fixed"]:
        blocks.append(buttons([button(say(s, "fix_version"), "versions", primary = True)]))
        return blocks + ([installed_table(s)] if s["mods"] else [])
    blocks.append(installed_table(s))
    actions = [button(say(s, "check_updates"), "updates")] if s["mods"] else []
    blocks.append(buttons(actions + [button(say(s, "change_version"), "versions")]))
    blocks.append(search_form(s))
    return blocks

def show_search(s, args):
    need_fixed(s)
    query = short(args.get("q", "").strip(), 100)
    kind = args.get("kind", kinds(s)[0])
    if kind not in kinds(s):
        kind = kinds(s)[0]
    digits = args.get("offset", "0")
    offset = min(int(digits), 1000) if digits.isdigit() and len(digits) < 6 else 0
    wanted = "datapack" if kind == "datapack" else ("plugin" if s["type"] in PLUGINS else "mod")
    result = http_get(API + "/search", {
        "query": query,
        "index": "relevance" if query else "downloads",
        "limit": PAGE,
        "offset": offset,
        "facets": json.encode([
            ["categories:" + l for l in loaders_for(s, kind)],
            ["versions:" + s["game"]],
            ["all_project_types:" + wanted],
            ["server_side:required", "server_side:optional", "environment:server_only", "environment:dedicated_server_only"],
        ]),
    })
    there = by_project(s["mods"])
    rows = []
    for hit in result["hits"]:
        p = hit["project_id"]
        note = say(s, "is_installed") if p in there else say(s, "downloads", n = grouped(s, hit["downloads"]))
        rows.append(row(
            [cell(short(hit["title"]), note = note, url = link(p)), short(hit["description"], 250)],
            [] if p in there else [button(say(s, "add"), "add", args = {"project": p, "kind": kind})],
        ))
    caption = say(s, "results", things = things(s, kind), server = NAMES.get(s["type"], s["type"]), version = s["game"])
    actions = []
    if result["total_hits"] > offset + PAGE and offset < 1000:
        actions.append(button(say(s, "more"), "search", args = {"q": query, "kind": kind, "offset": str(offset + PAGE)}))
    return [
        search_form(s, query, kind),
        table(caption, [say(s, "name"), say(s, "description")], rows, empty = say(s, "no_results")),
        buttons(actions + [back(s)]),
    ]

def need_fixed(s):
    if not s["fixed"]:
        refuse(say(s, "set_first"))

def add(s, args):
    need_fixed(s)
    project, kind = args.get("project", ""), args.get("kind", "mod")
    if not is_id(project) or kind not in kinds(s):
        refuse(say(s, "no_project"))
    if len(s["mods"]) >= MAX_MODS:
        refuse(say(s, "too_many", n = MAX_MODS))
    if project in by_project(s["mods"]):
        refuse(say(s, "is_there", name = by_project(s["mods"])[project]["t"]))
    title = get_titles([project]).get(project)
    if not title:
        refuse(say(s, "no_project"))
    version = ask_one(s, project, kind, s["game"])
    if not version:
        refuse(say(s, "no_version", name = title, server = NAMES.get(s["type"], s["type"]), version = s["game"]))
    plan = new_plan(s)
    put(s, plan, version, title, kind, False)
    unmet = add_needed(s, plan, [project])
    if len(plan["mods"]) > MAX_MODS:
        refuse(say(s, "too_many", n = MAX_MODS))
    if unmet:
        refuse(say(s, "warn_needs", name = unmet[0][0], need = unmet[0][1]))
    known = [(a["p"], b["p"]) for a, b in conflicts(by_project(s["mods"]))]
    for a, b in conflicts(plan["mods"]):
        if (a["p"], b["p"]) not in known:
            refuse(say(s, "warn_conflict", a = a["t"], b = b["t"]))
    return propose(s, plan, say(s, "add_title", name = title))

def remove(s, args):
    mod = find(s, args.get("project", ""))
    plan = new_plan(s)
    plan["mods"].pop(mod["p"])
    users = needing(plan["mods"].values(), mod["p"])
    if users:
        plan["warnings"].append(say(s, "warn_still_needed", names = names(users), name = mod["t"]))
    if s["type"] not in PLUGINS and mod["k"] == "mod":
        plan["warnings"].append(say(s, "warn_world"))
    return propose(s, plan, say(s, "remove_title", name = mod["t"]), removed = [mod["p"]])

def clear(s, args):
    """Everything that belongs to a server type. Data packs work with all of them."""
    gone = [m["p"] for m in s["mods"] if m["k"] == "mod"]
    if not gone:
        refuse(say(s, "not_there"))
    plan = new_plan(s)
    for p in gone:
        plan["mods"].pop(p)
    title = say(s, "remove_all", things = things(s, "mod", s["old_type"]))
    return propose(s, plan, title, removed = gone)

def updates_of(s, mods):
    found = newest(s, [(m["p"], m["k"]) for m in mods], s["game"])
    fresh = [(m, found[m["p"]]) for m in mods if found[m["p"]] and found[m["p"]]["id"] != m["v"]]
    # A test version that somebody has is not replaced by an older release.
    fresh = [(m, v) for m, v in fresh if CHANNELS.get(v["version_type"], 0) <= CHANNELS.get(m["c"], 0) or v["date_published"] > m["w"]]
    return fresh, [m for m in mods if not found[m["p"]]]

def show_updates(s, args):
    need_fixed(s)
    fresh, lost = updates_of(s, s["mods"])
    blocks = []
    if lost:
        blocks.append(notice(say(s, "not_found", names = short(names(lost), 1000), version = s["game"]), tone = "warning"))
    if not fresh:
        return blocks + ([] if lost else [notice(say(s, "up_to_date"), tone = "success")]) + [buttons([back(s)])]
    rows = [row(
        [cell(m["t"], url = link(m["p"])), m["n"], cell(short(v["version_number"], 40), note = "" if v["version_type"] == "release" else v["version_type"])],
        [button(say(s, "update"), "update", args = {"project": m["p"]})],
    ) for m, v in fresh]
    blocks.append(table(say(s, "check_updates"), [say(s, "name"), say(s, "version"), say(s, "newest")], rows))
    return blocks + [buttons([button(say(s, "update_all"), "update", primary = True), back(s)])]

def update(s, args):
    need_fixed(s)
    mods = [find(s, args["project"])] if args.get("project") else s["mods"]
    fresh, _ = updates_of(s, mods)
    if not fresh:
        refuse(say(s, "up_to_date"))
    plan = new_plan(s)
    for m, v in fresh:
        put(s, plan, v, m["t"], m["k"], m["a"])
    warn_unmet(s, plan, add_needed(s, plan, [m["p"] for m, _ in fresh]))
    title = say(s, "update_title", name = fresh[0][0]["t"]) if len(fresh) == 1 else say(s, "update_all_title", n = len(fresh))
    return propose(s, plan, title)

def warn_unmet(s, plan, unmet):
    for name, need in unmet:
        plan["warnings"].append(say(s, "warn_needs", name = name, need = need))

def show_versions(s, args):
    releases = get_releases()[:60]
    options = []
    for v in releases:
        label = v
        if v == s["game"]:
            label = say(s, "now", version = v)
        elif v == releases[0]:
            label = say(s, "is_newest", version = v)
        options.append((v, label))
    blocks = [] if s["fixed"] else [notice(say(s, "latest", version = s["game"]), tone = "warning")]
    return blocks + [
        form([field("version", say(s, "minecraft_version"), type = "select", value = releases[0], options = options)], button(say(s, "continue"), "version", primary = True)),
        buttons([back(s)]),
    ]

def set_version(s, args):
    """Shows what fits first, unless everything does."""
    game, missing = args.get("version", ""), args.get("missing", "")
    releases = get_releases()
    if game not in releases:
        refuse(say(s, "bad_version", version = short(game, 30)))
    found = newest(s, [(m["p"], m["k"]) for m in s["mods"]], game)
    lost = [m for m in s["mods"] if not found[m["p"]]]
    if lost and missing not in ("drop", "keep"):
        return preview(s, game, found, lost)
    plan = new_plan(s)
    plan["game"] = game
    for m in s["mods"]:
        if found[m["p"]]:
            put(s, plan, found[m["p"]], m["t"], m["k"], m["a"])
        elif missing == "drop":
            plan["mods"].pop(m["p"])
    if lost:
        plan["warnings"].append(say(s, "warn_dropped" if missing == "drop" else "warn_kept", version = game, names = names(lost)))
    warn_unmet(s, plan, add_needed(s, plan, [p for p in plan["mods"] if found.get(p)]))
    same = game == s["game"] and game == s["old_game"]
    if same and all([m["v"] == plan["mods"].get(m["p"], {}).get("v") for m in s["mods"]]):
        refuse(say(s, "same_version"))
    seen = warn_world(s, plan, game, releases)
    return propose(s, plan, say(s, "version_title", version = game), removed = [m["p"] for m in lost], seen = seen)

def warn_world(s, plan, game, releases):
    """Returns the newest version that the world may have used. With LATEST that can be the newest of all."""
    age = {v: i for i, v in enumerate(releases)}  # 0 is the newest
    past = [v for v in (s["seen"], s["old_game"], s["game"]) if v]
    if not s["fixed"]:
        past = [releases[0]]
    newest_past = min(past, key = lambda v: age.get(v, 0))  # an unknown one, such as a snapshot, counts as the newest
    if age.get(newest_past, 0) < age[game]:
        plan["warnings"].insert(0, say(s, "warn_downgrade"))
        return newest_past
    if game != s["game"]:
        plan["warnings"].append(say(s, "warn_upgrade"))
        if s["type"] != "VANILLA":
            plan["warnings"].append(say(s, "warn_server", server = NAMES.get(s["type"], s["type"])))
    return game

def preview(s, game, found, lost):
    rows = []
    for m in sorted(s["mods"], key = lambda m: (bool(found[m["p"]]), m["t"].lower())):
        v = found[m["p"]]
        if not v:
            result = cell(say(s, "no_fit"), tone = "danger")
        elif v["id"] == m["v"]:
            result = cell(say(s, "stays"), tone = "success")
        else:
            result = cell(short(v["version_number"], 40), tone = "success")
        rows.append(row([cell(m["t"], url = link(m["p"])), m["n"], result]))
    return [
        notice(say(s, "some_missing", version = game), tone = "warning"),
        table(say(s, "preview", version = game), [say(s, "name"), say(s, "version"), say(s, "newest")], rows),
        buttons([
            back(s),
            button(say(s, "go_without"), "version", args = {"version": game, "missing": "drop"}, danger = True),
            button(say(s, "go_with"), "version", args = {"version": game, "missing": "keep"}, danger = True),
        ]),
    ]

ACTIONS = {
    "search": show_search,
    "add": add,
    "remove": remove,
    "clear": clear,
    "updates": show_updates,
    "update": update,
    "versions": show_versions,
    "version": set_version,
}

def action(ctx, name, args):
    if name in ACTIONS:
        return ACTIONS[name](server_of(ctx), args)
    return page(ctx)
