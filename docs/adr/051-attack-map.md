# 51. An attack map, and country flags in the audit log (decided on 31 December 2026, being built)

**Goal:** see at a glance from which countries strangers try to get in. Mock: `docs/mock/attack-map.html`.

## Decision
1. **The tab "Attack map" under Security is always there** for administrators. The feature `attackmap` is off by default; the tab then shows only what it does and the switch. Off means: no file, no process, no request.
2. **Counted when somebody opens the page,** for the last hour, day or week, from what the server writes anyway. Nothing runs in the background and no attempt is stored. The panel keeps the last answer for each of the three periods for a minute.
3. **What counts,** each from entries whose origin journald has recorded itself, so no local user can forge them:

| Kind | From |
|---|---|
| SSH | failed sign-ins, counted as in the log check (`logcount.SSH`) |
| Panel | `sign-in failed` of `bulwarkcp-api.service` |
| Web | searches for holes that nginx reports while fail2ban blocks them (ADR 14). Without that they aren't counted, and the page says so instead of showing 0 |

4. **Countries come from the list of the five address registries,** as for blocked countries (ADR 14). Here a compact copy is kept, `/var/lib/bulwarkcp-countries`, written by the agent, because a lookup must not load 57 MB. It is loaded when the feature is switched on, again after 30 days, and deleted when it is switched off. No address of a visitor leaves the server.
   A failed refresh keeps the old copy. The country says where a network is registered, not where a person is; the page says that too.
5. **The process that reads the logs** is that of the log check: no root, no network, sees only the journal and the list, can write nothing. It answers with country codes, numbers and the 10 busiest addresses. The agent checks each code, number and address again.
6. **The place of the server** is the middle of the country of its public address until somebody sets it: a click on the map or coordinates. It is stored in the settings of the panel and goes nowhere.
7. **The picture is a replay, not live,** and says so: curves run in proportion to the counts. Canvas without a library, one bitmap of the land drawn once, at most 8 curves and 30 pictures a second. It stops when hidden, out of view or paused, and starts as a still picture if the person prefers less motion. A table holds the same numbers.
8. **Flags** are files of the panel, loaded one by one when shown, always with the name of the country. In the audit log they appear while the feature is on.

**Operations of the agent:** `countries.load`, `countries.forget`, `countries.find` (addresses to codes) and `logs.attacks`.

## Not done
Live updates (a process that follows the logs all the time), cities (they need a list of a company with an account or a licence), and a history beyond what the journal holds.
