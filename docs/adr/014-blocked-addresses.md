# 014: Blocked addresses, networks and countries

Status: accepted and built 2026-12-24.

**fail2ban and CrowdSec** are both optional. fail2ban takes about 21 MB and only watches SSH; CrowdSec takes far more (60 MB idle, 146 MB measured after a
test with many attacks) and also knows attackers from elsewhere. Since 2026-12-26 the setup of a new server installs fail2ban unless told otherwise or CrowdSec is
chosen, because bots try every server on the internet within hours; a later setup leaves the choice alone. The page Firewall shows the bans of both and lifts them; the report counts them. Both
read only what the root part of sshd wrote to the journal, because every local user can forge lines in syslog.

**Countries** are blocked with nftables sets built from the list that the five address registries publish together. Alternatives need an account
(MaxMind) or ask a foreign server about each visitor; this list needs neither, and no visitor's address leaves the server.
- Cost: no process. Four large countries take about 5 MB of kernel memory, nearly all countries 11 MB. The list (57 MB) is read while it
  arrives, never stored, and loaded again every week.
- The list has no signature. It comes over HTTPS, and its own counts must match. If a refresh fails, the old networks stay.
- Table of its own (`bulwarkcp_blocks`), before our rules, active also without the firewall, loaded at boot. Replies to the server's own requests always pass.
- By default websites and the panel stay open. Blocking them, too, can stop certificates from renewing, because Let's Encrypt checks from several
  countries; the dialog says so.
- A change that would block the person making it is refused. Way back on the server's console: `bulwarkcp clear-blocks`.
- It says where a network is registered, not where a person is. A VPN gets around it.

**The firewall** is on after the setup of a new server since 2026-12-26 (`--firewall=false` leaves it off). In the panel new rules go back unless a person
confirms them; during the setup nobody may be there, so it stays off with a message if a rule limits SSH or somebody is connected through a port that
it would close, such as a second SSH server. The setup names every other port that is no longer reachable from outside.
