#!/usr/bin/env bash
# The part of packs.sh that runs inside the VM.
set -euo pipefail
cd /root
source ./fixture.sh

socket=/run/bulwarkcp/pack-llm.sock
folder=/usr/lib/bulwarkcp/packs/llm
units=/etc/systemd/system
ok() { echo "ok    $*"; }
version() { dpkg-query -W -f '${db:Status-Status} ${Version}' bulwarkcp-pack-llm 2>/dev/null || true; }
# ask <user> <socket>: sends stdin and prints the answer.
ask() {
    setpriv --reuid "$1" --regid "$1" --clear-groups python3 -c 'import socket, sys
s = socket.socket(socket.AF_UNIX); s.settimeout(40); s.connect(sys.argv[1]); s.sendall(sys.stdin.buffer.read())
s.shutdown(socket.SHUT_WR)
while data := s.recv(65536): sys.stdout.buffer.write(data); sys.stdout.flush()' "$2"
}
hello='{"protocol":1,"type":"hello"}'
answers() { ask bulwarkcp $socket <<<"$hello" | grep -q "\"version\":\"$1\"" || fail "no answer of version $1"; }
# As the services see it, in their own view of the file system.
services_reach_the_agent() {
    for service in api worker; do
        nsenter -t "$(systemctl show -P MainPID bulwarkcp-$service)" -m setpriv --reuid bulwarkcp --regid bulwarkcp --clear-groups python3 -c '
import socket
for path in "agent", "pack-llm": socket.socket(socket.AF_UNIX).connect("/run/bulwarkcp/" + path + ".sock")' || fail "bulwarkcp-$service does not reach the agent or the pack"
    done
}
# The units of the pack with a shell instead of its program.
probe_units() {
    install -m 0755 /usr/bin/busybox $folder/busybox
    sed "s|^ExecStart=.*|ExecStart=$folder/busybox sh|; s|^StandardError=.*|StandardError=socket|" $units/bulwarkcp-pack-llm@.service >$units/probe@.service
    sed 's|pack-llm.sock|probe.sock|' $units/bulwarkcp-pack-llm.socket >$units/probe.socket
    systemctl daemon-reload
    systemctl restart probe.socket
}
probe() { { echo "alias b=$folder/busybox"; echo "$1"; } | sed "s|\\bb |$folder/busybox |g; s|^alias .*||" | ask bulwarkcp /run/bulwarkcp/probe.sock 2>&1; }
# What nc starts after it has connected ends well, so the status tells whether it did.
opens() {
    local out
    out=$(probe "b nc -w 3 $1 $2 -e b true; echo status \$?")
    [[ $out == *'status '[01] && $out != *'invalid option'* ]] || fail "the probe itself is broken: $out"
    [[ $out == *'status 0' ]]
}
closed() { ! opens "$1" "$2" || fail "the pack reaches $1 port $2"; timeout 3 bash -c "exec 3<>/dev/tcp/$1/$2" || fail "nobody listens on $1 port $2, so this proves nothing"; }

remove_probe() {
    systemctl reset-failed "probe*" 2>/dev/null || true
    systemctl stop probe.socket packs-listener packs-dns 2>/dev/null || true
    ip netns del lan 2>/dev/null || true
    rm -f $units/probe* $folder/busybox
    systemctl daemon-reload
}
trap remove_probe EXIT

case $1 in
first)
    echo '== files that are no good'
    for bad in script setuid outside link; do
        if out=$(bulwarkcp pack install ./packs/$bad.deb 2>&1); then fail "$bad was installed"; fi
        echo "      $bad: $(tail -n 2 <<<"$out" | head -n 1)"
    done
    if bulwarkcp pack install ./packs/llm-0.4.0.deb >/dev/null 2>&1; then fail 'protocol 99 was installed'; fi
    if bulwarkcp pack install /dev/zero >/dev/null 2>&1; then fail 'a device was installed'; fi
    if setpriv --reuid bulwarkcp --regid bulwarkcp --clear-groups bulwarkcp pack install ./packs/llm-0.1.0.deb >/dev/null 2>&1; then fail 'the panel user chose a file'; fi
    [[ ! -e /root/script-ran && -z $(version) && -z $(compgen -G "$units/*pack*" || true) ]] || fail 'something was left'
    [[ $(agent pack.list '{}' | jq -c .packs) == '[]' ]] || fail 'a pack is listed'
    ok 'refused, and nothing is left'

    echo '== the first installation fails'
    if bulwarkcp pack install ./packs/llm-0.2.0.deb >/tmp/out 2>&1; then fail 'a pack without answer was installed'; fi
    grep -q 'was removed again' /tmp/out || fail "$(cat /tmp/out)"
    [[ -z $(version) && ! -e $socket && ! -e $folder && -z $(compgen -G "$units/*pack*" || true) ]] || fail 'something was left'
    ok 'removed again'

    echo '== from a file'
    bulwarkcp pack install ./packs/llm-0.1.0.deb >/tmp/out 2>&1 || fail "$(cat /tmp/out)"
    [[ $(bulwarkcp pack list) == *0.1.0*works* ]] || fail "$(bulwarkcp pack list)"
    answers 0.1.0
    for user in nobody www-data root; do
        [[ $user == root ]] || ! ask $user $socket <<<"$hello" >/dev/null 2>&1 || fail "$user can ask the pack"
    done
    make_site alpha
    ! ask s_alpha $socket <<<"$hello" >/dev/null 2>&1 || fail 'a site can ask the pack'
    [[ $(stat -c '%a %U' /run/bulwarkcp $socket | xargs) == '750 root 600 bulwarkcp' ]] || fail "$(stat -c '%a %U %n' /run/bulwarkcp $socket)"
    before=$(stat -c %i $socket)
    systemctl restart bulwarkcp-agent && sleep 2
    [[ $(stat -c %i $socket) == "$before" && $(stat -c '%a %U' $socket) == '600 bulwarkcp' ]] || fail 'the socket of the pack did not outlive the agent'
    answers 0.1.0
    services_reach_the_agent
    ok 'only the panel can ask it, also after the agent has started anew'

    echo '== the sandbox'
    install -o s_alpha -g s_alpha -m 0644 /dev/stdin /srv/sites/alpha/app/secret <<<secret
    # Addresses that would be there without the sandbox; the last ones are an address of this server that the internet knows.
    for a in 169.254.169.254/32 10.9.9.9/32 192.168.77.1/32 172.20.0.9/32 100.64.0.9/32 fd00:9::9/128 11.22.33.44/32 2a00:9::9/128; do ip addr add $a dev lo nodad 2>/dev/null || ip addr add $a dev lo; done
    systemctl restart bulwarkcp-agent && sleep 5 # it learns the addresses of this server at its start
    systemd-run -q --unit=packs-listener --collect python3 -c 'import socket, time
s = socket.create_server(("::", 7777), family=socket.AF_INET6, dualstack_ipv6=True); time.sleep(9999)'
    sleep 1
    probe_units
    out=$(probe 'b id -u; b ls -A /; b ls /srv /var/lib/bulwarkcp /etc/bulwarkcp; b cat /srv/sites/alpha/app/secret /etc/passwd /etc/shadow; b tr "\0" "\n" </proc/$$/environ; b touch /tmp/x; b touch /x; b echo END')
    grep -q '^END' <<<"$out" || fail "the probe doesn't run: $out"
    ! grep -Eq '^secret|^root:|panel\.db|^sites' <<<"$out" || fail "the pack sees too much: $out"
    ! grep -Eq '^[A-Z_]+=' <<<"$out" || fail "an environment: $out"
    out=$(probe 'for d in /boot /etc /media /mnt /opt /run /srv /sys /usr /usr/lib /var /home /root; do b ls -A $d; done' | sort -u | tr '\n' ' ')
    echo "      it sees: $out"
    ! grep -Eq 'passwd|alpha|python|cgroup|block' <<<"$out" || fail 'that is too much'
    [[ $(probe 'b head -c 11 /etc/ssl/certs/ca-certificates.crt') == '-----BEGIN ' ]] || fail 'the pack has no certificates'
    opens "$(getent ahostsv4 deb.debian.org | awk '{ print $1; exit }')" 443 || fail 'the pack has no internet'
    for a in 127.0.0.1 127.0.0.2 169.254.169.254 10.9.9.9 192.168.77.1 172.20.0.9 100.64.0.9 11.22.33.44 ::1 fd00:9::9 2a00:9::9 ::ffff:127.0.0.1; do closed $a 7777; done
    closed 127.0.0.1 8443
    ok 'neither this server nor private networks'
    probe 'b nslookup deb.debian.org' | grep -q '^Name:' || fail "no DNS: $(probe 'b nslookup deb.debian.org')"
    ok 'DNS and the internet'
    for _ in 1 2; do probe 'b id -u; b sleep 4; b ps' >/tmp/probe.$_ & done
    sleep 2
    [[ $(systemctl list-units --plain --no-legend 'probe@*' | wc -l) == 2 ]] || fail 'no two at a time'
    systemctl list-units --plain --no-legend 'probe@*' | awk '{ print "      " $1 }'
    wait
    [[ $(head -n 1 /tmp/probe.1) != "$(head -n 1 /tmp/probe.2)" ]] || fail 'two requests run as the same user'
    [[ $(grep -c 'busybox sh' /tmp/probe.1) -le 1 ]] || fail "one request sees the other: $(cat /tmp/probe.1)"
    ok 'each request has a user of its own and sees no other'
    probe 'x=x; while :; do x=$x$x$x$x; done' >/dev/null 2>&1 || true
    killed() { journalctl --sync; journalctl _PID=1 --since -1min -o cat --no-pager | grep "^probe@.*result 'oom-kill'" >/dev/null; }
    for _ in {1..20}; do ! killed || break; sleep 0.5; done # the answer ends before systemd writes it down
    killed || fail 'the limit of memory does nothing'
    ok 'the limit of memory'

    echo '== a server of the owner'
    agent pack.configure '{"name":"llm","own_server":{"host_ip":["127.0.0.1"],"port":7777}}' >/dev/null
    probe_units
    opens 127.0.0.1 7777 || fail 'the server of the owner is closed'
    for a in 127.0.0.2 169.254.169.254 10.9.9.9 11.22.33.44; do closed $a 7777; done
    agent pack.configure '{"name":"llm","own_server":{"host_ip":["10.9.9.9"],"port":7777}}' >/dev/null
    probe_units
    opens 10.9.9.9 7777 || fail 'the server of the owner is closed'
    closed 127.0.0.1 7777
    for bad in '["169.254.169.254"],"port":80' '["127.0.0.1"],"port":8443' '["11.22.33.44"],"port":8443' '["0.0.0.0"],"port":80' '["127.0.0.1\nIPAddressAllow=any"],"port":80' '["%i"],"port":80' '["127.0.0.1/8"],"port":80' '[],"port":80'; do
        refused invalid pack.configure "{\"name\":\"llm\",\"own_server\":{\"host_ip\":$bad}}"
    done
    agent pack.configure '{"name":"llm","own_server":{"host_ip":[],"port":0}}' >/dev/null
    [[ ! -e /etc/bulwarkcp/packs/llm.json ]] || fail 'the address is still saved'
    probe_units
    closed 10.9.9.9 7777
    ok 'one address, and only while it is wanted'

    echo '== a DNS server in a private network'
    upstream=10.77.0.2 # another computer of the network, which answers every question with 192.0.2.1
    ip netns del lan 2>/dev/null || true
    ip netns add lan
    ip link add lan0 type veth peer name lan1 netns lan
    ip addr add 10.77.0.1/24 dev lan0
    ip link set lan0 up
    ip netns exec lan sh -c "ip addr add $upstream/24 dev lan1; ip link set lan1 up"
    systemd-run -q --unit=packs-dns --collect -p NetworkNamespacePath=/run/netns/lan python3 -c 'import socket
s = socket.socket(socket.AF_INET, socket.SOCK_DGRAM); s.bind(("10.77.0.2", 53))
while True:
    q, who = s.recvfrom(512)
    end = q.index(0, 12) + 5
    a = q[end - 4:end - 2] == bytes([0, 1])
    s.sendto(q[:2] + bytes([0x81, 0x80, 0, 1, 0, a, 0, 0, 0, 0]) + q[12:end] + (bytes([0xc0, 12, 0, 1, 0, 1, 0, 0, 0, 9, 0, 4, 192, 0, 2, 1]) if a else b""), who)'
    sleep 1
    [[ $(busybox nslookup example.com $upstream) == *192.0.2.1* ]] || fail 'the test has no DNS server'
    [[ $(probe "b nslookup example.com $upstream") != *192.0.2.1* ]] || fail 'the private DNS server was open before'
    original=$(readlink /etc/resolv.conf || true)
    cp -L /etc/resolv.conf /tmp/resolv.conf
    rm /etc/resolv.conf && echo "nameserver $upstream" >/etc/resolv.conf
    systemctl restart bulwarkcp-agent && sleep 5
    probe_units
    grep -q "^IPAddressAllow=.*$upstream" $units/bulwarkcp-pack-llm@.service || fail "$upstream is not allowed"
    [[ $(probe 'b nslookup example.com') == *192.0.2.1* ]] || fail "no DNS by $upstream"
    ok "$upstream"
    rm /etc/resolv.conf
    if [[ $original ]]; then ln -s "$original" /etc/resolv.conf; else mv /tmp/resolv.conf /etc/resolv.conf; fi
    systemctl restart bulwarkcp-agent && sleep 3
    remove_probe
    agent pack.remove '{"name":"llm"}' >/dev/null
    ;;
updates)
    echo '== from the repository'
    refused not_found pack.install '{"name":"llm","version":"0.4.0"}' # another protocol
    refused invalid pack.install '{"name":"other","version":""}'
    [[ $(agent pack.install '{"name":"llm","version":"0.1.0"}' | jq -r .version) == 0.1.0 ]] || fail 'installation'
    [[ $(agent pack.list '{}' | jq -r '.packs[0] | .state + " " + .available_version') == 'ready 0.1.1' ]] || fail "$(agent pack.list '{}')"
    ! apt-get -s dist-upgrade | grep '^Inst bulwarkcp-pack' || fail 'apt would update the pack without a look into it'
    [[ $(agent pack.install '{"name":"llm","version":""}' | jq -c '[.version, .previous]') == '["0.1.1","0.1.0"]' ]] || fail 'update'
    answers 0.1.1
    [[ $(agent pack.install '{"name":"llm","version":""}' | jq -c '[.version, .previous]') == '["0.1.1","0.1.1"]' ]] || fail 'the same again'
    refused conflict pack.install '{"name":"llm","version":"0.1.0"}'
    if bulwarkcp pack install packs/llm-0.1.0.deb >/dev/null 2>&1; then fail 'a file went back to an older version'; fi
    answers 0.1.1
    ok 'installed, updated, and not back to an older version'
    ;;
broken)
    echo '== broken updates'
    refused failed pack.install '{"name":"llm","version":""}'
    [[ $(version) == 'installed 0.1.1' ]] || fail "$(version)"
    answers 0.1.1
    if bulwarkcp pack install packs/llm-0.3.0.deb >/tmp/out 2>&1; then fail 'a pack that lies about its version was installed'; fi
    grep -q 'so version 0.1.1 is back' /tmp/out || fail "$(cat /tmp/out)"
    answers 0.1.1
    [[ ! -e /var/lib/bulwarkcp-packs/llm/new.deb && $(dpkg --audit) == '' ]] || fail 'something was left'
    ok 'the previous version is back'

    echo '== the agent is killed while it installs'
    bulwarkcp pack remove llm >/dev/null
    interrupted() { # condition
        agentcall pack.install '{"name":"llm","version":"0.1.0"}' </dev/null >/dev/null 2>&1 & local call=$! i
        for ((i = 0; i < 6000; i++)); do ! eval "$1" 2>/dev/null || break; sleep 0.01; done
        systemctl kill -s KILL bulwarkcp-agent 2>/dev/null || true # it complains when some processes are gone already
        ! wait $call || fail 'it was too fast for this test'
        for ((i = 0; i < 40; i++)); do [[ -e /var/lib/bulwarkcp-packs/llm/new.deb ]] || break; sleep 1; done
        [[ ! -e /var/lib/bulwarkcp-packs/llm/new.deb ]] || fail 'nobody ended the installation'
        echo "      then: $(version), $(agent pack.list '{}' | jq -c .packs)"
    }
    interrupted '[[ -e /var/lib/bulwarkcp-packs/llm/new.deb ]]'
    [[ -z $(version) ]] || fail 'half installed'
    interrupted 'systemctl show -P ExecStart bulwarkcp-packages | grep -q -- "--install"'
    [[ $(agent pack.list '{}' | jq -r '.packs[0].state // "none"') =~ ^(ready|none)$ ]] || fail 'half installed'
    agent pack.install '{"name":"llm","version":"0.1.0"}' >/dev/null
    answers 0.1.0
    ok 'the next agent ends it, and it can be installed again'
    ;;
end)
    echo '== the panel no longer fits, or is updated'
    sed -i 's/"protocol": 1/"protocol": 99/' $folder/manifest.json
    [[ $(agent pack.list '{}' | jq -r '.packs[0].state') == unfit ]] || fail "$(agent pack.list '{}')"
    /usr/lib/bulwarkcp/bulwarkcp-agent setup >/dev/null || fail 'setup fails because of a pack'
    ok 'listed as unfit, and an update of the panel goes on'

    echo '== removal'
    database() { setpriv --reuid bulwarkcp --regid bulwarkcp --clear-groups python3 -c 'import sqlite3, sys
with sqlite3.connect("/var/lib/bulwarkcp/panel.db", timeout=10) as db: print(db.execute(sys.argv[1]).fetchone())' "$1"; }
    database "INSERT INTO settings (key, value) VALUES ('ai.budget', '1') ON CONFLICT (key) DO UPDATE SET value = '1'" >/dev/null
    bulwarkcp pack remove llm
    [[ $(database "SELECT count(*) FROM settings WHERE key LIKE 'ai.%'") == '(0,)' ]] || fail 'the command line leaves settings of the pack'
    left() { find / -xdev \( -path /proc -o -path /root -o -path /srv/repo -o -path /var/log -o -path /usr/share/man -o -path /var/lib/apt \) -prune -o -name '*pack*' -print | grep -E 'bulwarkcp.*(pack-|packs)' | grep -vE '^/var/lib/bulwarkcp-packs(/lock)?$|^/sys/' || true; }
    [[ -z $(left) && -z $(version) && ! -e $socket ]] || fail "left: $(left) $(version)"
    if bulwarkcp pack remove ../x >/dev/null 2>&1; then fail 'a strange name'; fi
    agent pack.remove '{"name":"llm"}' >/dev/null || fail 'removing twice'
    ok 'nothing is left'

    echo '== the panel goes'
    bulwarkcp pack install packs/llm-0.1.0.deb >/dev/null
    DEBIAN_FRONTEND=noninteractive apt-get purge -y -q bulwarkcp >/tmp/out 2>&1 || fail "$(tail /tmp/out)"
    [[ -z $(left) && -z $(version) && ! -e /var/lib/bulwarkcp-packs && ! -e /run/bulwarkcp ]] || fail "left: $(left) $(version)"
    [[ -z $(systemctl list-units --all --plain --no-legend 'bulwarkcp-pack-*') ]] || fail 'a unit is left'
    ok 'and takes the pack along'
    ;;
esac
