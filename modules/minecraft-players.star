# bulwarkcp-module: 1
# name: minecraft-players
# title: Players and worlds
# summary: Shows who is playing, manages bans, whitelist and operators, limits the playing time per day, and switches between worlds.
# version: 1.0.0
# author: BulwarkCP
# recipes: minecraft-java
# hosts:
# background: yes

# Who is right about whitelist and operators? The running server: its own files keep what is changed here or in the game. The image only
# adds the names from the form of the app again at each start. So a name in the form has to leave the form as well when it is taken
# off, which needs a restart. All other names are changed while the server runs.
#
# Notes: ops operators made here, wl whether the whitelist was switched on here, limits minutes a day by name in small letters
# ([name, minutes]), all minutes for everybody else, free whether operators have no limit from "all", lang language of the messages,
# world folder of the current world, worlds the known ones with the Minecraft version they ran with.
# Memo, only while there is a limit: d date, t time of the last look, on who was playing then, p played today ([seconds, warned]).

LETTERS = "ABCDEFGHIJKLMNOPQRSTUVWXYZabcdefghijklmnopqrstuvwxyz0123456789_"
SLUG = "abcdefghijklmnopqrstuvwxyz0123456789"
MARKS = " .,:;!?()'+-"
PLUGINS = ["PAPER", "PURPUR"]
WARN = 5 * 60  # seconds before the end
GAP = 3 * 60  # longer breaks between two looks don't count
JOINED = 30  # for somebody who came since the last look
MAX_SENT = 20  # commands in one minute
MAX_SEEN = 500  # players counted in one day
MAX_LIMITS = 200
MAX_WORLDS = 50
MAX_ROWS = 300

EN = {
    "players": "Players",
    "times": "Playing time",
    "worlds": "Worlds",
    "stopped": "The server isn't running. Start it to see and manage the players.",
    "silent": "The server doesn't answer yet. It may still be starting. Try again in a moment.",
    "reload": "Refresh",
    "online": "Playing now: {n}",
    "nobody": "Nobody is playing",
    "partly": "{n} more can't be shown.",
    "player": "Player",
    "played": "Today",
    "minutes": "{n} min",
    "of_minutes": "{n} of {most} min",
    "operator": "Operator",
    "kick": "Kick",
    "ban": "Ban",
    "whitelist_on": "Whitelist: on",
    "whitelist_off": "Whitelist: off, everybody can join",
    "whitelist_empty": "No names yet",
    "in_form": "Also in the form of the app",
    "remove": "Remove",
    "add_player": "Add a player",
    "turn_on": "Switch the whitelist on",
    "turn_off": "Switch the whitelist off",
    "operators": "Operators",
    "operators_hint": "The server doesn't tell who is an operator. This list has the names from the form of the app and those added here. Somebody who was made an operator inside the game is missing.",
    "operators_empty": "No names known",
    "add_operator": "Add an operator",
    "remove_operator": "Remove an operator by name",
    "banned": "Banned",
    "banned_empty": "Nobody is banned",
    "reason": "Reason",
    "unsure": "The server runs names and reasons together, so this name may be wrong. Unban by name instead.",
    "unban": "Unban",
    "ban_name": "Ban by name",
    "unban_name": "Unban by name",
    "name": "Name of the player",
    "reason_optional": "Reason, shown to the player (optional)",
    "continue": "Continue",
    "back": "Back",
    "bad_name": "A player name has 1 to 16 letters, digits or underscores.",
    "bad_reason": "For the reason, use up to 90 letters, digits, spaces and . , : ; ! ? ( ) ' + - and start with a letter or digit.",
    "kick_title": "Kick {name}",
    "kick_line": "{name} is disconnected, but can join again at once.",
    "ban_title": "Ban {name}",
    "ban_line": "{name} is disconnected and can't join any more.",
    "unban_title": "Unban {name}",
    "unban_line": "{name} can join again.",
    "add_title": "Add {name} to the whitelist",
    "add_line": "{name} can join while the whitelist is on.",
    "add_no_effect": "The whitelist is off, so everybody can join. The name only counts once it is on.",
    "remove_title": "Take {name} off the whitelist",
    "remove_line": "{name} can't join any more while the whitelist is on.",
    "form_line": "The form of the app names {name}, too, and the server would add the name again at its next start. So the name also leaves the form, and the server restarts.",
    "on_title": "Switch the whitelist on",
    "on_line": "Only players on the whitelist and operators can join.",
    "off_title": "Switch the whitelist off",
    "off_line": "Everybody can join. The names stay on the list.",
    "off_form": "The names in the form of the app would switch it on again at the next start. So they leave the form, and the server restarts. They stay on the whitelist.",
    "op_title": "Make {name} an operator",
    "op_line": "{name} may use every command in the game, also stop the server or make others operators.",
    "deop_title": "{name} is no longer an operator",
    "deop_line": "{name} becomes an ordinary player.",
    "times_hint": "Every minute the panel looks who is playing. 5 minutes before the end a player gets a message, then is disconnected, and again when coming back the same day. The day changes at midnight in the time zone of the server. Only the minutes of today are kept.",
    "times_off": "The playing time isn't counted at the moment, so the limits have no effect.",
    "resume": "Count again",
    "limits": "Limits",
    "limits_empty": "No limits",
    "everybody": "Everybody else",
    "everybody_free": "Everybody else, without operators",
    "minutes_day": "Minutes a day",
    "limit_name": "Player (empty: everybody without a limit of their own)",
    "limit_ops": "Operators without a limit of their own",
    "ops_free": "may play without a limit",
    "ops_same": "have the limit for everybody else",
    "set_limit": "Set limit",
    "bad_minutes": "Enter 1 to 1440 minutes a day. 1440 is the whole day.",
    "too_many_limits": "There can be up to {n} limits.",
    "limit_title": "{name}: {n} minutes a day",
    "limit_line": "{name} can play {n} minutes a day.",
    "limit_names": "Names count, not accounts: whoever changes their name in Minecraft also changes their limit.",
    "unlimit_title": "Remove the limit: {name}",
    "unlimit_line": "{name} can play as long as they like. What was counted is deleted.",
    "resume_title": "Count the playing time again",
    "resume_line": "The limits count again from now on.",
    "warn_message": "Your playing time for today ends in {n} min.",
    "kick_message": "Your playing time for today is over. See you tomorrow!",
    "worlds_hint": "The server uses one world at a time. The others stay on the server as they are.",
    "world": "World",
    "used_with": "Last used with",
    "current": "Now",
    "switch": "Switch",
    "new_world": "Create or open a world",
    "world_name": "Name (letters, digits and spaces)",
    "seed": "Seed (empty: the name of the world)",
    "bad_world": "The name of a world has up to 30 letters from a to z, digits, spaces or hyphens, in up to 3 words.",
    "bad_seed": "The seed is too long.",
    "too_many_worlds": "This page can manage up to {n} worlds.",
    "is_current": "This world is in use already.",
    "is_known": "This world is in the list already. Switch to it there.",
    "not_there": "This entry is not in the list any more. Go back and look again.",
    "switch_title": "Switch to the world {name}",
    "create_title": "New world {name}",
    "switch_line": "World: {old} → {new}",
    "create_line": "If there is a folder {folder} already, its world is opened. Otherwise a new one is made with the seed {seed}.",
    "keep_line": "{name} stays on the server and can be chosen again.",
    "world_players": "Inventories, positions and achievements of the players belong to a world. In another one they have their own.",
    "world_version": "This world last ran with Minecraft {old}, and the server is set to {new}. A newer version converts it, and an older one can damage it.",
}

DE = {
    "players": "Spieler",
    "times": "Spielzeit",
    "worlds": "Welten",
    "stopped": "Der Server läuft nicht. Starten Sie ihn, um die Spieler zu sehen und zu verwalten.",
    "silent": "Der Server antwortet noch nicht. Vielleicht startet er gerade. Versuch es gleich noch einmal.",
    "reload": "Aktualisieren",
    "online": "Gerade im Spiel: {n}",
    "nobody": "Niemand spielt gerade",
    "partly": "{n} weitere können nicht angezeigt werden.",
    "player": "Spieler",
    "played": "Heute",
    "minutes": "{n} Min.",
    "of_minutes": "{n} von {most} Min.",
    "operator": "Operator",
    "kick": "Hinauswerfen",
    "ban": "Sperren",
    "whitelist_on": "Whitelist: an",
    "whitelist_off": "Whitelist: aus, alle können mitspielen",
    "whitelist_empty": "Noch keine Namen",
    "in_form": "Steht auch im Formular der App",
    "remove": "Entfernen",
    "add_player": "Spieler hinzufügen",
    "turn_on": "Whitelist einschalten",
    "turn_off": "Whitelist ausschalten",
    "operators": "Operatoren",
    "operators_hint": "Der Server verrät nicht, wer Operator ist. Hier stehen die Namen aus dem Formular der App und die hier hinzugefügten. Wer im Spiel zum Operator gemacht wurde, fehlt.",
    "operators_empty": "Keine Namen bekannt",
    "add_operator": "Operator hinzufügen",
    "remove_operator": "Operator nach Namen entfernen",
    "banned": "Gesperrt",
    "banned_empty": "Niemand ist gesperrt",
    "reason": "Grund",
    "unsure": "Der Server schreibt Namen und Gründe ohne Trennung hintereinander, deshalb kann dieser Name falsch sein. Entsperre ihn nach Namen.",
    "unban": "Entsperren",
    "ban_name": "Nach Namen sperren",
    "unban_name": "Nach Namen entsperren",
    "name": "Name des Spielers",
    "reason_optional": "Grund, den der Spieler sieht (freiwillig)",
    "continue": "Weiter",
    "back": "Zurück",
    "bad_name": "Ein Spielername hat 1 bis 16 Buchstaben (ohne Umlaute), Ziffern oder Unterstriche.",
    "bad_reason": "Der Grund darf bis zu 90 Buchstaben, Ziffern, Leerzeichen und . , : ; ! ? ( ) ' + - haben und muss mit einem Buchstaben oder einer Ziffer beginnen.",
    "kick_title": "{name} hinauswerfen",
    "kick_line": "Die Verbindung von {name} wird getrennt. Wieder mitspielen geht sofort.",
    "ban_title": "{name} sperren",
    "ban_line": "Die Verbindung von {name} wird getrennt, und Mitspielen geht nicht mehr.",
    "unban_title": "{name} entsperren",
    "unban_line": "{name} kann wieder mitspielen.",
    "add_title": "{name} auf die Whitelist setzen",
    "add_line": "{name} kann mitspielen, solange die Whitelist an ist.",
    "add_no_effect": "Die Whitelist ist aus, deshalb können alle mitspielen. Der Name zählt erst, wenn sie an ist.",
    "remove_title": "{name} von der Whitelist nehmen",
    "remove_line": "{name} kann nicht mehr mitspielen, solange die Whitelist an ist.",
    "form_line": "Auch das Formular der App nennt {name}, und der Server würde den Namen beim nächsten Start wieder eintragen. Deshalb verschwindet er auch aus dem Formular, und der Server startet neu.",
    "on_title": "Whitelist einschalten",
    "on_line": "Nur noch Spieler auf der Whitelist und Operatoren können mitspielen.",
    "off_title": "Whitelist ausschalten",
    "off_line": "Alle können mitspielen. Die Namen bleiben auf der Liste.",
    "off_form": "Die Namen im Formular der App würden sie beim nächsten Start wieder einschalten. Deshalb verschwinden sie aus dem Formular, und der Server startet neu. Auf der Whitelist bleiben sie.",
    "op_title": "{name} zum Operator machen",
    "op_line": "{name} darf im Spiel jeden Befehl benutzen, auch den Server beenden oder andere zu Operatoren machen.",
    "deop_title": "{name} ist kein Operator mehr",
    "deop_line": "{name} spielt wieder ohne besondere Rechte.",
    "times_hint": "Jede Minute sieht das Panel nach, wer spielt. 5 Minuten vor Schluss bekommt ein Spieler eine Nachricht, dann wird die Verbindung getrennt, und beim Wiederkommen am selben Tag noch einmal. Der Tag wechselt um Mitternacht in der Zeitzone des Servers. Gespeichert werden nur die Minuten von heute.",
    "times_off": "Die Spielzeit wird gerade nicht gezählt, die Grenzen wirken also nicht.",
    "resume": "Wieder zählen",
    "limits": "Grenzen",
    "limits_empty": "Keine Grenzen",
    "everybody": "Alle anderen",
    "everybody_free": "Alle anderen, ohne Operatoren",
    "minutes_day": "Minuten am Tag",
    "limit_name": "Spieler (leer: alle ohne eigene Grenze)",
    "limit_ops": "Operatoren ohne eigene Grenze",
    "ops_free": "dürfen unbegrenzt spielen",
    "ops_same": "haben die Grenze für alle anderen",
    "set_limit": "Grenze setzen",
    "bad_minutes": "Geben Sie 1 bis 1440 Minuten am Tag ein. 1440 ist der ganze Tag.",
    "too_many_limits": "Es kann bis zu {n} Grenzen geben.",
    "limit_title": "{name}: {n} Minuten am Tag",
    "limit_line": "Spielzeit für {name}: {n} Minuten am Tag.",
    "limit_names": "Es zählt der Name, nicht das Konto: Mit einem neuen Namen in Minecraft gilt auch eine andere Grenze.",
    "unlimit_title": "Grenze entfernen: {name}",
    "unlimit_line": "{name}: Spielen geht wieder unbegrenzt. Was gezählt wurde, wird gelöscht.",
    "resume_title": "Spielzeit wieder zählen",
    "resume_line": "Die Grenzen gelten ab jetzt wieder.",
    "warn_message": "Deine Spielzeit für heute endet in {n} Min.",
    "kick_message": "Deine Spielzeit für heute ist vorbei. Bis morgen!",
    "worlds_hint": "Der Server benutzt immer nur eine Welt. Die anderen bleiben unverändert auf dem Server.",
    "world": "Welt",
    "used_with": "Zuletzt benutzt mit",
    "current": "Jetzt",
    "switch": "Wechseln",
    "new_world": "Welt erstellen oder öffnen",
    "world_name": "Name (Buchstaben, Ziffern und Leerzeichen)",
    "seed": "Seed (leer: der Name der Welt)",
    "bad_world": "Der Name einer Welt hat bis zu 30 Buchstaben von a bis z, Ziffern, Leerzeichen oder Bindestriche, in höchstens 3 Wörtern.",
    "bad_seed": "Der Seed ist zu lang.",
    "too_many_worlds": "Diese Seite kann bis zu {n} Welten verwalten.",
    "is_current": "Diese Welt wird schon benutzt.",
    "is_known": "Diese Welt steht schon in der Liste. Wechsle dort zu ihr.",
    "not_there": "Dieser Eintrag ist nicht mehr in der Liste. Geh zurück und sieh noch einmal nach.",
    "switch_title": "Zur Welt {name} wechseln",
    "create_title": "Neue Welt {name}",
    "switch_line": "Welt: {old} → {new}",
    "create_line": "Gibt es schon einen Ordner {folder}, wird dessen Welt geöffnet. Sonst entsteht eine neue mit dem Seed {seed}.",
    "keep_line": "{name} bleibt auf dem Server und kann wieder ausgewählt werden.",
    "world_players": "Inventar, Position und Erfolge der Spieler gehören zu einer Welt. In einer anderen haben sie eigene.",
    "world_version": "Diese Welt lief zuletzt mit Minecraft {old}, eingestellt ist aber {new}. Eine neuere Version wandelt sie um, eine ältere kann sie beschädigen.",
}

# What is known

def server_of(ctx):
    """Everything that the functions below need to know, in one dict."""
    notes = json.decode(ctx.notes) if ctx.notes else {}
    memo = json.decode(ctx.memo) if ctx.memo else {}
    german = ctx.language.split("-")[0] == "de"
    form_ops = split_names(ctx.fields.get("ops", ""))
    return {
        "ctx": ctx,
        "texts": DE if german else EN,
        "language": "de" if german else "en",
        "game": ctx.fields.get("version", "LATEST"),
        "plugins": ctx.fields.get("type", "") in PLUGINS,
        "form_ops": form_ops,
        "form_whitelist": split_names(ctx.fields.get("whitelist", "")),
        "ops": unique(form_ops + notes.get("ops", [])),
        "notes": notes,
        "played": memo.get("p", {}),
    }

def say(s, key, **values):
    return s["texts"].get(key, EN[key]).format(**values)

def split_names(text):
    return [n.strip() for n in text.split(",") if is_name(n.strip())]

def is_name(text):
    return 1 <= len(text) and len(text) <= 16 and all([c in LETTERS for c in text.elems()])

def has(names, name):
    return name.lower() in [n.lower() for n in names]

def without(names, name):
    return [n for n in names if n.lower() != name.lower()]

def unique(names):
    return {n.lower(): n for n in reversed(names)}.values()

def whitelist_on(s):
    return bool(s["form_whitelist"]) or s["notes"].get("wl", False)

# The console. All that it says comes from strangers: names count only if they look like one, everything else is text to show.

def command(s, text):
    """On Paper, a plugin may have taken over the short name."""
    return ("minecraft:" if s["plugins"] else "") + text

def heard(s, text):
    for a in s["ctx"].console:
        if a.ok and a.command == command(s, text):
            return " ".join(a.lines).strip().removeprefix(">").strip()
    return None

def after(text, mark):
    return text.partition(mark)[2].strip()

def first_number(text):
    for word in text.replace("/", " ").split():
        if word.isdigit():
            return int(word)
    return 0

def online(s):
    """Returns the names and how many more there are."""
    text = heard(s, "list uuids")
    found = [part.strip().split(" ")[0] for part in after(text, "online:").split(",")]
    names = [n for n in found if is_name(n)]
    return names, max(0, first_number(text) - len(names))

def whitelisted(s):
    return split_names(after(heard(s, "whitelist list"), ":").removesuffix(">"))

def bans(s):
    """The server writes "A was banned by X: reasonB was banned by Y: reason". A reason that ends with a mark, as all do that come from
    here, shows where the next name starts."""
    text = after(heard(s, "banlist players"), ":").removesuffix(">").strip()
    parts = text.split(" was banned by ")
    found, name, sure = [], parts[0].strip(), True
    for i, part in enumerate(parts[1:]):
        reason, following, clear = part.partition(": ")[2], "", True
        if i < len(parts) - 2:
            start = len(reason)
            for at in range(len(reason) - 1, -1, -1):
                if reason[at] not in LETTERS:
                    break
                start = at
            following = reason[start:]
            clear = start > 0 and reason[start - 1] not in MARKS[:1]
            reason = reason[:start]
        found.append((name, reason.strip(), sure and is_name(name)))
        name, sure = following, clear
    return found

# Changes

def need_name(s, args, key = "player"):
    name = args.get(key, "").strip()
    if not is_name(name):
        refuse(say(s, "bad_name"))
    return name

def reason_of(s, args):
    """Always ends with a mark, see bans."""
    text = " ".join(args.get("reason", "").split())
    if not text:
        return ""
    good = all([c.isalpha() or c.isdigit() or c in MARKS for c in text.codepoints()])
    letters = list(text.codepoints())
    if not good or len(letters) > 90 or not (letters[0].isalpha() or letters[0].isdigit()):
        refuse(say(s, "bad_reason"))
    return " " + text + ("" if letters[-1] in ".!?)" else ".")

def propose(s, title, lines, warnings = [], commands = [], fields = {}, env = {}, background = None):
    return change(
        title,
        lines = lines,
        warnings = warnings,
        fields = fields,
        env = env,
        notes = json.encode(s["notes"]),
        commands = [command(s, c) for c in commands],
        background = background,
    )

def kick(s, args):
    name = need_name(s, args)
    if "reason" not in args:
        return ask_reason(s, "kick", name)
    return propose(s, say(s, "kick_title", name = name), [say(s, "kick_line", name = name)], commands = ["kick " + name + reason_of(s, args)])

def ban(s, args):
    if "reason" not in args:
        return ask_reason(s, "ban", args.get("player", ""))
    name = need_name(s, args)
    return propose(s, say(s, "ban_title", name = name), [say(s, "ban_line", name = name)], commands = ["ban " + name + reason_of(s, args)])

def unban(s, args):
    if "player" not in args:
        return ask_name(s, "unban", "unban_name")
    name = need_name(s, args)
    return propose(s, say(s, "unban_title", name = name), [say(s, "unban_line", name = name)], commands = ["pardon " + name])

def whitelist_add(s, args):
    if "player" not in args:
        return ask_name(s, "whitelist_add", "add_player")
    name = need_name(s, args)
    warnings = [] if whitelist_on(s) else [say(s, "add_no_effect")]
    return propose(s, say(s, "add_title", name = name), [say(s, "add_line", name = name)], warnings, commands = ["whitelist add " + name])

def leave_form(s, field_name, names, name, lines):
    if not has(names, name):
        return {}
    lines.append(say(s, "form_line", name = name))
    return {field_name: ",".join(without(names, name))}

def whitelist_remove(s, args):
    name = need_name(s, args)
    lines = [say(s, "remove_line", name = name)]
    fields = leave_form(s, "whitelist", s["form_whitelist"], name, lines)
    if fields:
        s["notes"]["wl"] = whitelist_on(s)  # it stays on, also when this was the last name in the form
    return propose(s, say(s, "remove_title", name = name), lines, commands = ["whitelist remove " + name], fields = fields)

def whitelist_switch(s, args):
    on = args.get("on") == "yes"
    s["notes"]["wl"] = on
    if on:
        return propose(s, say(s, "on_title"), [say(s, "on_line")], commands = ["whitelist on"])
    lines, fields = [say(s, "off_line")], {}
    if s["form_whitelist"]:
        lines.append(say(s, "off_form"))
        fields["whitelist"] = ""
    return propose(s, say(s, "off_title"), lines, commands = ["whitelist off"], fields = fields)

def op_add(s, args):
    if "player" not in args:
        return ask_name(s, "op_add", "add_operator")
    name = need_name(s, args)
    if not has(s["ops"], name):
        s["notes"]["ops"] = (s["notes"].get("ops", []) + [name])[-100:]
    return propose(s, say(s, "op_title", name = name), [], [say(s, "op_line", name = name)], commands = ["op " + name])

def op_remove(s, args):
    if "player" not in args:
        return ask_name(s, "op_remove", "remove_operator")
    name = need_name(s, args)
    lines = [say(s, "deop_line", name = name)]
    fields = leave_form(s, "ops", s["form_ops"], name, lines)
    s["notes"]["ops"] = without(s["notes"].get("ops", []), name)
    return propose(s, say(s, "deop_title", name = name), lines, commands = ["deop " + name], fields = fields)

# Pages

def tabs(s, here):
    entries = [("home", "players"), ("times", "times"), ("worlds", "worlds")]
    return buttons([button(say(s, key), name, primary = name == here) for name, key in entries])

def back(s, action = "home"):
    return button(say(s, "back"), action)

def ask_name(s, action, title):
    return [
        heading(say(s, title)),
        form([field("player", say(s, "name"))], button(say(s, "continue"), action, primary = True)),
        buttons([back(s)]),
    ]

def ask_reason(s, action, name):
    fields = [field("reason", say(s, "reason_optional"))]
    if not name:
        fields.insert(0, field("player", say(s, "name")))
    submit = button(say(s, "continue"), action, args = {"player": name} if name else {}, primary = True)
    title = say(s, action + "_title", name = name) if name else say(s, "ban_name")
    return [heading(title), form(fields, submit), buttons([back(s)])]

def minutes(s, name):
    """Minutes played today. The panel only knows them for players with a limit."""
    limit = limit_of(s, name)
    if not limit or not s["ctx"].background:
        return ""
    seconds = s["played"].get(name.lower(), [0, 0])[0]
    return say(s, "of_minutes", n = min(seconds // 60, limit), most = limit)

def online_table(s):
    names, more = online(s)
    rows = []
    for name in names[:MAX_ROWS]:
        note = say(s, "operator") if has(s["ops"], name) else ""
        rows.append(row([cell(name, note = note), minutes(s, name)], [
            button(say(s, "kick"), "kick", args = {"player": name}),
            button(say(s, "ban"), "ban", args = {"player": name}, danger = True),
        ]))
    more += len(names) - len(rows)
    blocks = [table(say(s, "online", n = len(names) + more), [say(s, "player"), say(s, "played")], rows, empty = say(s, "nobody"))]
    return blocks + ([notice(say(s, "partly", n = more))] if more else [])

def named_table(s, caption, empty, names, form_names, action):
    rows = []
    for name in sorted(names, key = lambda n: n.lower())[:MAX_ROWS]:
        note = say(s, "in_form") if has(form_names, name) else ""
        rows.append(row([cell(name, note = note)], [button(say(s, "remove"), action, args = {"player": name}, danger = True)]))
    return table(caption, [say(s, "player")], rows, empty = empty)

def bans_table(s):
    rows = []
    for name, reason, sure in bans(s)[:MAX_ROWS]:
        if sure:
            rows.append(row([name, reason], [button(say(s, "unban"), "unban", args = {"player": name})]))
        else:
            rows.append(row([cell(name or "?", note = say(s, "unsure")), reason]))
    return table(say(s, "banned"), [say(s, "player"), say(s, "reason")], rows, empty = say(s, "banned_empty"))

QUESTIONS = ["list uuids", "whitelist list", "banlist players"]

def page(ctx):
    s = server_of(ctx)
    if not ctx.running:
        return [tabs(s, "home"), notice(say(s, "stopped"))]
    if not ctx.console:
        return ask([command(s, q) for q in QUESTIONS], "home")
    if any([heard(s, q) == None for q in QUESTIONS]):
        return [tabs(s, "home"), notice(say(s, "silent")), buttons([button(say(s, "reload"), "home")])]
    on = whitelist_on(s)
    switch = button(say(s, "turn_off" if on else "turn_on"), "whitelist_switch", args = {"on": "no" if on else "yes"})
    caption = say(s, "whitelist_on" if on else "whitelist_off")
    return [tabs(s, "home")] + online_table(s) + [
        named_table(s, caption, say(s, "whitelist_empty"), whitelisted(s), s["form_whitelist"], "whitelist_remove"),
        buttons([button(say(s, "add_player"), "whitelist_add"), switch]),
        named_table(s, say(s, "operators"), say(s, "operators_empty"), s["ops"], s["form_ops"], "op_remove"),
        text(say(s, "operators_hint")),
        buttons([button(say(s, "add_operator"), "op_add"), button(say(s, "remove_operator"), "op_remove")]),
        bans_table(s),
        buttons([button(say(s, "ban_name"), "ban"), button(say(s, "unban_name"), "unban")]),
    ]

# Playing time

def limit_of(s, name):
    """Minutes a day, or 0 without a limit. An operator may be free of the one for everybody, never of their own."""
    own = s["notes"].get("limits", {}).get(name.lower())
    if own:
        return own[1]
    if s["notes"].get("free", True) and has(s["ops"], name):
        return 0
    return s["notes"].get("all", 0)

def has_limits(s):
    return bool(s["notes"].get("limits") or s["notes"].get("all"))

def show_times(s, args):
    blocks = [tabs(s, "times"), text(say(s, "times_hint"))]
    if has_limits(s) and not s["ctx"].background:
        blocks.append(notice(say(s, "times_off"), tone = "warning"))
        blocks.append(buttons([button(say(s, "resume"), "resume", primary = True)]))
    rows = []
    for key, (name, most) in sorted(s["notes"].get("limits", {}).items()):
        rows.append(row([name, say(s, "minutes", n = most), minutes(s, name)], [button(say(s, "remove"), "unlimit", args = {"player": key}, danger = True)]))
    free = s["notes"].get("free", True)
    if s["notes"].get("all"):
        who = say(s, "everybody_free" if free else "everybody")
        rows.append(row([who, say(s, "minutes", n = s["notes"]["all"]), ""], [button(say(s, "remove"), "unlimit", danger = True)]))
    blocks.append(table(say(s, "limits"), [say(s, "player"), say(s, "minutes_day"), say(s, "played")], rows, empty = say(s, "limits_empty")))
    options = [("free", say(s, "ops_free")), ("same", say(s, "ops_same"))]
    blocks.append(form([
        field("player", say(s, "limit_name")),
        field("minutes", say(s, "minutes_day"), value = "60"),
        field("ops", say(s, "limit_ops"), type = "select", value = "free" if free else "same", options = options),
    ], button(say(s, "set_limit"), "limit", primary = True)))
    return blocks

def set_limit(s, args):
    digits = args.get("minutes", "").strip()
    most = int(digits) if len(digits) < 5 and all([c in "0123456789" for c in digits.elems()]) and digits else 0
    if most < 1 or most > 24 * 60:
        refuse(say(s, "bad_minutes"))
    notes = s["notes"]
    warnings = []
    if args.get("player", "").strip():
        name = need_name(s, args)
        limits = dict(notes.get("limits", {}))
        limits[name.lower()] = [name, most]
        if len(limits) > MAX_LIMITS:
            refuse(say(s, "too_many_limits", n = MAX_LIMITS))
        notes["limits"] = limits
        warnings.append(say(s, "limit_names"))
    else:
        notes["all"], notes["free"] = most, args.get("ops") != "same"
        name = say(s, "everybody_free" if notes["free"] else "everybody")
    notes["lang"] = s["language"]
    lines = [say(s, "limit_line", name = name, n = most), say(s, "times_hint")]
    return propose(s, say(s, "limit_title", name = name, n = most), lines, warnings, background = True)

def remove_limit(s, args):
    notes = s["notes"]
    key = args.get("player", "")
    if key:
        limits = dict(notes.get("limits", {}))
        if key not in limits:
            refuse(say(s, "not_there"))
        name = limits.pop(key)[0]
        notes["limits"] = limits
    else:
        name = say(s, "everybody")
        notes["all"] = 0
    return propose(s, say(s, "unlimit_title", name = name), [say(s, "unlimit_line", name = name)], background = has_limits(s))

def resume(s, args):
    if not has_limits(s):
        refuse(say(s, "not_there"))
    return propose(s, say(s, "resume_title"), [say(s, "resume_line"), say(s, "times_hint")], background = True)

def tick(ctx):
    s = server_of(ctx)
    if not ctx.console:
        return ask([command(s, "list uuids")])
    if not has_limits(s) or heard(s, "list uuids") == None:
        return None
    s["texts"] = DE if s["notes"].get("lang") == "de" else EN  # the panel doesn't know who will read this
    old = json.decode(ctx.memo) if ctx.memo else {}
    same_day = old.get("d") == ctx.today
    players = [(name, limit_of(s, name)) for name in unique(online(s)[0])]
    players = [(name, limit) for name, limit in players if limit]
    lost = [key for key in old.get("p", {}) if not limit_of(s, key)]
    if not players and not old.get("on") and not lost and (same_day or not old):
        return None  # nothing to note, so nothing is written

    # Whoever lost their limit leaves the memo as well. At midnight everybody starts again.
    played = {}
    if same_day:
        played = {key: entry for key, entry in old["p"].items() if limit_of(s, key)}
    passed = min(max(0, ctx.now - old.get("t", ctx.now)), GAP)
    kicks, due, stay = [], [], []
    for name, limit in players:
        key = name.lower()
        if key not in played and len(played) >= MAX_SEEN:
            continue
        seconds, warned = played.get(key, [0, 0])
        seconds = min(seconds + (passed if key in old.get("on", []) else JOINED), limit * 60)
        left = limit * 60 - seconds
        if left <= 0:
            kicks.append("kick " + name + " " + say(s, "kick_message"))
        else:
            stay.append(key)
            if left > WARN:
                warned = 0
            elif not warned:
                due.append((key, "tell " + name + " " + say(s, "warn_message", n = (left + 59) // 60)))
        played[key] = [seconds, warned]
    warnings = due[:max(MAX_SENT - len(kicks), 0)]  # the others get theirs next time
    for key, _ in warnings:
        played[key][1] = 1
    memo = {"d": ctx.today, "t": ctx.now, "on": stay, "p": played} if played else {}
    return keep(memo = json.encode(memo) if memo else "", commands = [command(s, c) for c in (kicks + [text for _, text in warnings])[:MAX_SENT]])

# Worlds

def worlds_of(s):
    known = {"world": s["game"]}
    known.update(s["notes"].get("worlds", {}))
    return known

def current_world(s):
    return s["notes"].get("world", "world")

def world_title(folder):
    return folder.removeprefix("world-")

def show_worlds(s, args):
    current = current_world(s)
    rows = []
    for folder, game in sorted(worlds_of(s).items()):
        if folder == current:
            rows.append(row([cell(world_title(folder), note = folder), cell(say(s, "current"), tone = "success")]))
        else:
            rows.append(row([cell(world_title(folder), note = folder), game], [button(say(s, "switch"), "world", args = {"world": folder})]))
    return [
        tabs(s, "worlds"),
        text(say(s, "worlds_hint")),
        table(say(s, "worlds"), [say(s, "world"), say(s, "used_with")], rows),
        heading(say(s, "new_world")),
        form([field("name", say(s, "world_name")), field("seed", say(s, "seed"))], button(say(s, "continue"), "new_world", primary = True)),
    ]

def use_world(s, folder, title, lines, warnings, fields = {}):
    current, worlds = current_world(s), worlds_of(s)
    worlds[current] = s["game"]
    worlds[folder] = s["game"]
    s["notes"]["world"], s["notes"]["worlds"] = folder, worlds
    lines = [say(s, "switch_line", old = world_title(current), new = world_title(folder))] + lines + [
        say(s, "keep_line", name = world_title(current)),
        say(s, "world_players"),
    ]
    return propose(s, title, lines, warnings, fields = fields, env = {"LEVEL": folder})

def switch_world(s, args):
    folder = args.get("world", "")
    game = worlds_of(s).get(folder)
    if not game:
        refuse(say(s, "not_there"))
    if folder == current_world(s):
        refuse(say(s, "is_current"))
    warnings = [say(s, "world_version", old = game, new = s["game"])] if game != s["game"] else []
    return use_world(s, folder, say(s, "switch_title", name = world_title(folder)), [], warnings)

def new_world(s, args):
    words = args.get("name", "").lower().replace("-", " ").split()
    slug = "-".join(words)
    if not words or len(words) > 3 or len(slug) > 30 or any([len(w) > 20 for w in words]) or not all([c in SLUG for w in words for c in w.elems()]):
        refuse(say(s, "bad_world"))
    folder = "world" if slug == "world" else "world-" + slug
    if folder in worlds_of(s):
        refuse(say(s, "is_known"))
    if len(worlds_of(s)) >= MAX_WORLDS:
        refuse(say(s, "too_many_worlds", n = MAX_WORLDS))
    seed = args.get("seed", "").strip() or slug  # an empty one would keep the seed of the world before
    if len(list(seed.codepoints())) > 100:
        refuse(say(s, "bad_seed"))
    lines = [say(s, "create_line", folder = folder, seed = seed)]
    return use_world(s, folder, say(s, "create_title", name = slug), lines, [], fields = {"seed": seed})

ACTIONS = {
    "kick": kick,
    "ban": ban,
    "unban": unban,
    "whitelist_add": whitelist_add,
    "whitelist_remove": whitelist_remove,
    "whitelist_switch": whitelist_switch,
    "op_add": op_add,
    "op_remove": op_remove,
    "times": show_times,
    "limit": set_limit,
    "unlimit": remove_limit,
    "resume": resume,
    "worlds": show_worlds,
    "world": switch_world,
    "new_world": new_world,
}

def action(ctx, name, args):
    if name in ACTIONS:
        return ACTIONS[name](server_of(ctx), args)
    return page(ctx)
