# 8. An nftables table keeps sites and stacks apart on the loopback interface
Apps and stacks listen on TCP ports of 127.0.0.1, because Next.js and many others can't use Unix sockets. Without more, every site could
connect to them directly (past basic auth and IP rules, with a forged `X-Forwarded-For`) or listen on the port of a stopped app and get its
visitors' cookies. The table `inet bulwarkcp_local` filters what the users of sites (`s_*`) and stacks (`c_*` and their sub-UIDs) send. nginx, root
and people's SSH logins are not affected. The rules, on every address of the server, IPv4 and IPv6, TCP and UDP:
- Nobody connects to a port that another site or stack owns, nor to the panel (8443, 844), CrowdSec (17422), the reviewer (17423, ADR 049) or SSH: bans leave out the server itself, so a site could guess passwords there without end. A site may use the server's other services, such as a
  database. A stack may use only DNS and its own ports.
- Nobody answers from a port that another site or stack, the panel, a database or CrowdSec owns. The list of these ports is
  `validate.ServicePorts`, installed or not. So taking a port gains no visitors.
- Broadcast, multicast and anycast packets are refused, because they reach programs of the server past the port rules.
- The metadata addresses of cloud servers are closed, except for DNS: 169.254.0.0/16 and fe80::/10, and the ones outside these networks:
  100.100.100.200 (Alibaba), 168.63.129.16 (Azure), fd00:ec2::254 (AWS), fd20:ce::254 (Google), fd00:42::42 (Scaleway) and
  fd00:a9fe:a9fe::1 (Akamai, once Linode).
- Backups run as root with the group `bulwarkcp`. systemd keeps them away from this server, link-local addresses and metadata, but must open the address
  of the DNS server on every port. Where that is one of these addresses, as on Google Cloud, the table leaves only port 53 open.
- Git and the benchmark connect to addresses that others choose. They run with the group `nogroup`, which marks them for the table: private networks are closed
  except for DNS, and of this server they reach only the ports 22, 80 and 443, so nobody can find out through them which other ports are open.

Private networks stay open for sites and containers: a database in the LAN is a normal setup.

The agent renders the table from all sites and stacks, in the transaction of the change, and loads it before anything new starts. It is separate
from the user's firewall, whose revert must not open it, and has its own unit before the network is up. nftables.service clears every table when it
starts, reloads or stops; a drop-in loads ours again.

systemd holds the panel's port 8443 from the boot on (`bulwarkcp-api.socket`), so no site can take it while the panel restarts and so
stop its updates. The socket never starts the panel: a connection would otherwise bring it up while the updater restores the database.

Costs: two sites of one owner talk to each other over their public names, not over ports. A site can't query a stack's port directly either, not even a
public one such as that of a game server; a proxy site can publish it. A container can't open the sites of its own server.

Still open:
- A tenant can occupy a free port, TCP or UDP, and so keep an app or a database from starting. The error then names the site or stack, so that an admin
  can suspend it. systemd's `SocketBindDeny=` would prevent it, but Ubuntu 24.04 builds systemd without BPF_FRAMEWORK and ignores it silently (tested).
  The possible next step is Landlock (ABI 4, kernel 6.7), applied by a small start helper.
- For SSH there is a guard, because whoever takes its port locks the admin out. New ports must be below 1024. If the server uses a higher one, the agent attaches a small eBPF program
  to the top of the cgroups (`bind4`, `bind6`): in the network of the server only root may listen there over TCP. It is a BPF link, which ends with its pin in `/sys/fs/bpf`. The agent also reserves the port, so that nobody gets it as a free one. The ports of SSH, with
  those of a waiting change, are in `/etc/bulwarkcp/firewall/ssh-ports` and among the services of the table. With a port below 1024 nothing is loaded.
- LDB listens on 844: nginx can't take a socket from systemd, and a site that holds one of nginx's ports during a restart would keep all sites down.
  Sites can't open ports below 1024. The near end of an SSH tunnel stays 8444.
- A proxy site may point at any local port, so whoever can change a site can publish a service of the server or another site's app.
- Services that an admin runs outside the panel, also behind a proxy site, and ports that Docker picks itself have no owner in the table: sites reach them.

Alternatives: Unix sockets (see above), a network namespace per site (every site would need its own address, NAT and DNS).
