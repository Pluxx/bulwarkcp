# 28. The log check counts on the server and sends only counts

**What it is:** an optional part of the panel (`logcheck`, off by default) that looks for attacks and faults in the logs once a day or every six
hours. Its result stands in the regular report. A finding that can't wait opens an alert.

**Counting comes first and needs no AI.** The root agent reads the journal and the logs of nginx and returns numbers (`logs.summary`); no line of a
log leaves it. It keeps no addresses from one check to the next, so it can't tell which network is new. The counting runs as a process of its own that
can read everything but change nothing, without network and behind all other work; what it can't find out is missing instead of 0, and very large logs
are counted from the newest end (`truncated`). Only entries whose origin journald has recorded itself count, so a local user can't forge them; a site
can only accuse itself. The panel compares them with the days before and judges by fixed rules. This part is complete by itself.

**"Usual"** is the median of the last 30 days, known from three days on, so one attack doesn't change it. Every rule has a minimum
above what the internet does to any server in a day, which keeps small servers quiet, and a factor, which does the same for large ones. The rules never
say `critical` without a history. That a site answered an attack with success proves little, because start pages and searches do so with every request;
only hidden files that were handed out while most others were refused are reported from the first one on.

**Alerts:** what the rules find and what only the AI finds have alerts of their own (`logcheck:server`, `logcheck:ai`). Other numbers for the same finding
are not sent again, another finding is. Only a planned check closes an alert, counts for the days and asks the AI. One that a person starts would count
twice, use up the questions of the day and look at other hours.

| Source | Numbers |
|---|---|
| SSH | failed and accepted sign-ins, number of sources, share of the busiest source, sign-ins as root |
| sudo, cron, systemd | uses and refusals of sudo, changes of system timers, units that failed or restarted again and again, processes killed for memory |
| Requests, per site | requests, 4xx, 5xx, share of the busiest source, and requests that look like an attack, by kind (path traversal, SQL injection, hidden files, login guessing, scanners) and how many of them were answered with 200 |
| Error log, per site | messages by kind (PHP fatal, upstream timeout, permission, not found) |
| Panel | failed sign-ins, failed jobs, blocked addresses, open alerts |

**An AI is a second, separate choice.** It gets the table of numbers and nothing else: no log line, address, email, name of a person, domain, path or
query. Sites are "site 1", "site 2"; the panel puts the names back. This is a list of what is allowed (typed numbers and fixed words), not a filter
that has to recognize secrets. Even so nothing in it is under an attacker's control but the size of the numbers, so no text can give the model orders.
- It goes through the LLM Module (ADR 29), with a provider, key and consent of its own, because the assistant sees far more.
- The answer has a fixed shape: `ok`, `suspicious` or `critical`, and up to eight findings that refer to rows of the table. The panel shows the numbers
  of these rows itself. What the model says never changes anything on the server, and it can raise the verdict of the rules, but not lower it.
- At most four planned checks a day ask the AI, and they use the same monthly budget as the assistant.
- After three failed tries the report says that the AI didn't answer. The rules have judged by then.

**Google's terms** (effective March 23, 2026, read on December 25, 2026): content of the free tier may be used for training and read by people. In the
EEA, Switzerland and the UK the stricter terms of the paid tier apply to it as well, but there an API client may be offered to users with a paid
project only. The settings say both, and recommend a project with billing. A check costs less than two US cents.

**Not counted:** SSH sign-ins from a network not seen before. Neither the agent nor the panel keeps those addresses, and a list of them would be
personal data.

**Rejected:** sending masked log lines (a mask is a guess, and the free tier must not get personal data), sending them for sites of customers, and
letting the model ask for more data by itself.
