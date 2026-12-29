# 45. Automatic DNS

**The panel keeps A and AAAA records at the DNS accounts that certificates already use.** An administrator adds each domain; sites don't bring theirs by themselves. The worker talks to the providers, the root agent isn't involved.

**It only changes what it knows.** A record is created where none is. One that leads to this server is taken over. One that leads elsewhere, an alias or a routing policy is refused with a message. When the address changes, the panel replaces only the value that it wrote
or took over; other values of the same name stay. If somebody changed that record meanwhile, the panel stops and raises an alert. Both kinds are looked at before the first change, so a conflict changes nothing.

**When.** The stored state is compared with the addresses of the server every 5 minutes, without asking the provider. Only a difference makes a job. A failure is repeated every hour.

**The lookup from outside is off by default**, because it tells a third party the address of the server. It asks Cloudflare by number (`1.1.1.1`), so it needs no DNS and always goes over IPv4. The answer is stored apart from the addresses that an owner enters; entered ones win.
A server at home gets no new AAAA record: most routers block incoming IPv6, and browsers would try it first.

**After a restore on another server the list is empty.** Otherwise the new server would pull the domains away from the old one, which may still run.

**Own small clients** for Cloudflare, Hetzner, DigitalOcean and Gandi: four requests each. The clients of lego only know the TXT records for certificates. Route 53 and OVH sign their requests, so their own libraries do it; lego brings both along anyway.
