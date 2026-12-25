#!/usr/bin/env bash
# Broadcast, multicast and anycast packets of a site must not reach the programs of others. sites.sh has the rest of the rules
# for local ports. Runs as root inside a disposable VM.
set -euo pipefail
source "$(dirname "$0")/fixture.sh"

log=/tmp/local_ports.log
cat >/tmp/listen.py <<'P'
import select, socket, sys
log = open("/tmp/local_ports.log", "a", buffering=1)
sockets = []
for family, kind, address in (socket.AF_INET, socket.SOCK_DGRAM, "0.0.0.0"), (socket.AF_INET6, socket.SOCK_DGRAM, "::"), (socket.AF_INET6, socket.SOCK_STREAM, "::"):
    s = socket.socket(family, kind)
    if family == socket.AF_INET6: s.setsockopt(socket.IPPROTO_IPV6, socket.IPV6_V6ONLY, 1)
    s.bind((address, 18091))
    if kind == socket.SOCK_STREAM: s.listen()
    sockets.append(s)
log.write("ready\n")
while True:
    for s in select.select(sockets, [], [])[0]:
        if s.type == socket.SOCK_STREAM:
            c, _ = s.accept(); log.write(c.recv(99).decode() + "\n"); c.close()
        else: log.write(s.recv(99).decode() + "\n")
P
cat >/tmp/send.py <<'P'
import socket, sys
label, address, interface = sys.argv[1:4]
family = socket.AF_INET6 if ":" in address else socket.AF_INET
index = socket.if_nametoindex(interface)
try:
    if label.startswith("tcp"):
        s = socket.create_connection((address, 18091), 2)
        s.send(label.encode())
    else:
        s = socket.socket(family, socket.SOCK_DGRAM)
        if family == socket.AF_INET:
            s.setsockopt(socket.SOL_SOCKET, socket.SO_BROADCAST, 1)
            s.setsockopt(socket.IPPROTO_IP, socket.IP_MULTICAST_IF, socket.inet_aton("0.0.0.0") + socket.inet_aton("0.0.0.0") + index.to_bytes(4, "little"))
            s.sendto(label.encode(), (address, 18091))
        else:
            s.setsockopt(socket.IPPROTO_IPV6, socket.IPV6_MULTICAST_IF, index)
            s.sendto(label.encode(), (address, 18091, 0, index))
except OSError as e: print(label, e)
P
chmod 0644 /tmp/listen.py /tmp/send.py
as() { setpriv --reuid "$1" --regid "$1" --clear-groups "${@:2}"; }

make_site evil
id c_game >/dev/null 2>&1 || useradd --user-group --no-create-home --home-dir /srv/stacks/game --shell /usr/sbin/nologin c_game
install -d -m 0755 /etc/bulwarkcp/firewall/stacks
echo '{"current":[{"protocol":"tcp","port":18091},{"protocol":"udp","port":18091}]}' >/etc/bulwarkcp/firewall/stacks/c_game.json
ip link add anyc type dummy
ip addr add 2001:db8:77::1/64 dev anyc nodad
ip link set anyc up
forwarding=$(sysctl -n net.ipv6.conf.anyc.forwarding)
sysctl -qw net.ipv6.conf.anyc.forwarding=1 # the kernel then also answers to the first address of the network
trap 'kill $listener 2>/dev/null; [[ -z $opened ]] || systemctl restart bulwarkcp-firewall.service; sysctl -qw net.ipv6.conf.anyc.forwarding=$forwarding; ip link del anyc; userdel c_game
    rm -f /etc/bulwarkcp/firewall/stacks/c_game.json; remove_site evil; /usr/lib/bulwarkcp/bulwarkcp-agent setup >/dev/null' EXIT
listener='' opened=''
/usr/lib/bulwarkcp/bulwarkcp-agent setup >/dev/null

# Like the port of a game server that the user's firewall lets in.
if nft list chain inet bulwarkcp input >/dev/null 2>&1; then nft insert rule inet bulwarkcp input th dport 18091 accept; opened=1; fi
rm -f $log; install -m 0666 /dev/null $log
setpriv --reuid c_game --regid c_game --clear-groups python3 /tmp/listen.py >/dev/null 2>&1 & listener=$!
for _ in $(seq 50); do ! grep -q ready $log || break; sleep 0.1; done
read -r nic lan < <(ip -4 -o addr show scope global | awk '$0 ~ / brd / {for (i = 1; i < NF; i++) if ($i == "brd") print $2, $(i + 1); exit}')
send() { # user
    as "$1" python3 /tmp/send.py "udp-loopback-broadcast-$1" 127.255.255.255 lo
    as "$1" python3 /tmp/send.py "udp-lan-broadcast-$1" "$lan" "$nic"
    as "$1" python3 /tmp/send.py "udp-everywhere-$1" 255.255.255.255 "$nic"
    as "$1" python3 /tmp/send.py "udp-all-hosts-$1" 224.0.0.1 "$nic"
    as "$1" python3 /tmp/send.py "udp6-all-nodes-$1" ff02::1 "$nic"
    as "$1" python3 /tmp/send.py "udp6-node-local-$1" ff01::1 lo
    as "$1" python3 /tmp/send.py "udp6-anycast-$1" 2001:db8:77:: anyc
    as "$1" python3 /tmp/send.py "tcp6-anycast-$1" 2001:db8:77:: anyc
}
echo '== what root can reach, so that the attack proves something'
send root >/dev/null
sleep 1
grep -- -root $log || true
[[ $(grep -c -- -root $log) -ge 5 ]] || fail 'the test packets do not arrive at all'

echo '== a site'
send s_evil >/dev/null
sleep 1
if grep -- -s_evil $log; then echo '-- these arrived'; fail 'packets of a site reached the stack'; fi

echo '== normal traffic of a site and a stack'
for user in s_evil c_game; do
    [[ $(as $user getent ahostsv4 archive.ubuntu.com) == *STREAM* ]] || fail "$user: names"
    as $user curl -s -m 15 -o /dev/null http://archive.ubuntu.com/ubuntu/ || fail "$user: internet"
done
gateway=$(ip -4 route show default | awk '{print $3; exit}')
as s_evil python3 -c 'import socket, sys; socket.socket(socket.AF_INET, socket.SOCK_DGRAM).sendto(b"x", (sys.argv[1], 9))' "$gateway" || fail 'private network'

# Users that systemd makes up, as for packs, may ask the DNS server at the address of a cloud's metadata, but nothing else there.
ip addr add 169.254.169.254/32 dev lo
for port in 53 80; do systemd-run --quiet --unit="metadata-$port" --property=RuntimeMaxSec=60 python3 -m http.server --bind 169.254.169.254 "$port"; done
for _ in {1..50}; do curl -s -o /dev/null http://169.254.169.254:80/ && curl -s -o /dev/null http://169.254.169.254:53/ && break; sleep 0.1; done
dynamic() { systemd-run --quiet --wait --collect --property=DynamicUser=yes curl -s -o /dev/null --max-time 4 "http://169.254.169.254:$1/"; }
dynamic 53 || { echo 'FAIL  a dynamic user must reach the DNS server'; exit 1; }
if dynamic 80; then echo 'FAIL  a dynamic user reaches the metadata of the cloud'; exit 1; fi
systemctl stop metadata-53 metadata-80
ip addr del 169.254.169.254/32 dev lo
echo 'ok    the metadata of a cloud is closed to dynamic users'
echo 'local_ports: OK'
