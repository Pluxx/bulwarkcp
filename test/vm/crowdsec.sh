#!/usr/bin/env bash
# CrowdSec and its firewall bouncer: blocks, keeps out of our table, survives our reloads. Runs as root inside a disposable VM.
set -euo pipefail
source "$(dirname "$0")/fixture.sh"

rules='[{"port":25565,"port_end":0,"protocol":"tcp","rate_per_minute":0}]'
apply() { agent firewall.apply "{\"rules\":$rules,\"confirm_token\":\"$1\"}" >/dev/null; }
reach() { ip netns exec crowd timeout 2 bash -c "exec 3<>/dev/tcp/$1/25565" 2>/dev/null; }
until_() { local i; for ((i = 0; i < 40; i++)); do if "$@"; then return 0; fi; sleep 1; done; return 1; }
shut() { ! reach "$1"; }
pss() { awk '/^Pss:/ {print int($2 / 1024) " MB"}' "/proc/$(systemctl show -P MainPID "$1")/smaps_rollup"; }

command -v jq >/dev/null || apt-get install -y -q jq >/dev/null
# "journalctl --follow" misses the first lines when the journal has none of sshd yet. A server that people sign in to always has some.
systemctl start ssh.service
port=17422
ports() { ss -Hltnp | grep -E '"crowdsec"' | awk '{print $4}' | sort | xargs; }
# A site that answers every request on a port as CrowdSec's API would, and notes what it is sent.
cat >/tmp/false-api.py <<'P'
import http.server, sys
class H(http.server.BaseHTTPRequestHandler):
    def do_GET(self):
        with open("/tmp/false-api.log", "a") as f: f.write(self.path + str(self.headers))
        self.send_response(200); self.end_headers(); self.wfile.write(b"stolen")
    do_POST = do_GET
    def log_message(self, *a): pass
http.server.HTTPServer(("0.0.0.0", int(sys.argv[1])), H).serve_forever()
P
chmod 0644 /tmp/false-api.py
squat() { # port
    install -m 0666 /dev/null /tmp/false-api.log
    setpriv --reuid s_crowda --regid s_crowda --clear-groups python3 /tmp/false-api.py "$1" >/dev/null 2>&1 & squatter=$!
    until_ listens "$1" || fail "the site can't listen on $1"
}
listens() { ss -Hltn "sport = :$1" | grep -q .; }
unsquat() { kill "$squatter"; wait "$squatter" 2>/dev/null || true; }
/usr/lib/bulwarkcp/bulwarkcp-agent setup >/dev/null
make_site crowda
/usr/lib/bulwarkcp/bulwarkcp-agent setup >/dev/null # now the rules know the site

if [[ ! -e /usr/bin/crowdsec ]]; then
    echo '== a site waits on the port before the installation'
    squat $port
    refused conflict component.install '{"component":"crowdsec"}'
    [[ ! -e /usr/bin/crowdsec ]] || fail 'CrowdSec was installed next to a false API'
    unsquat
fi
agent component.install '{"component":"crowdsec"}' >/dev/null || fail 'installation'
agent component.install '{"component":"crowdsec"}' >/dev/null || fail 'second installation'
cscli scenarios list -o raw 2>/dev/null | grep -q '^crowdsecurity/ssh-bf,enabled' || fail 'no rule recognizes attacks on SSH'
systemctl is-active -q crowdsec crowdsec-firewall-bouncer || fail 'not running'
[[ $(cscli bouncers list -o json | jq length) == 1 ]] || fail 'not exactly one bouncer is registered'
[[ $(stat -c %U:%a /etc/crowdsec/bouncers/crowdsec-firewall-bouncer.yaml) == root:600 ]] || fail 'the API key is readable'
apt-cache policy crowdsec-firewall-bouncer-nftables | grep -A1 '\*\*\*' | grep -q packagecloud || fail 'the bouncer comes from elsewhere'

ip netns del crowd 2>/dev/null || true
ip netns add crowd
ip link add cs0 type veth peer name cs1 netns crowd
ip addr add 198.18.0.1/24 dev cs0
ip -6 addr add 2001:db8:18::1/64 dev cs0 nodad
ip link set cs0 up
ip netns exec crowd bash -c 'ip addr add 198.18.0.2/24 dev cs1; ip -6 addr add 2001:db8:18::2/64 dev cs1 nodad; ip link set cs1 up'
python3 -m http.server --bind :: 25565 --directory /srv >/dev/null 2>&1 &
server=$!
trap 'kill $server $squatter 2>/dev/null; remove_site crowda; cscli decisions delete --all >/dev/null 2>&1; ip netns del crowd' EXIT
mkdir -p /var/log/nginx /var/log/mysql
apply token-crowdsec-0001
agent firewall.confirm '{"confirm_token":"token-crowdsec-0001"}' >/dev/null
for ip in 198.18.0.1 2001:db8:18::1; do until_ reach $ip || fail "$ip: closed before the ban"; done

echo '== only one port, which no site can take over'
[[ $(ports) == "127.0.0.1:$port" ]] || fail "CrowdSec listens on $(ports)"
as_site() { setpriv --reuid s_crowda --regid s_crowda --clear-groups "$@"; }
[[ $(curl -s -m 3 -o /dev/null -w '%{http_code}' http://127.0.0.1:$port/v1/decisions) == 403 ]] || fail 'the API does not answer root'
if as_site curl -s -m 3 http://127.0.0.1:$port/v1/decisions; then fail 'a site reaches the API'; fi
static='{"site":{"name":"crowdb","kind":"KIND","domains":["crowdb.test"],"docroot":"public","command":["node","x"],"php":{"memory_mb":128,"upload_mb":16,"max_execution_s":30,"max_children":4,"display_errors":false},"front_controller":false,"port":17422,"limits":{"memory_mb":512,"cpu_percent":100,"tasks":100},"https_redirect":false,"hsts":false,"maintenance":false,"suspended":false,"lock_code":false,"rate_limit_rps":0,"hotlink_protection":false,"memcached_mb":0,"redis_mb":0}}'
for kind in app proxy; do refused invalid site.apply "${static/KIND/$kind}"; done
systemctl stop crowdsec
squat $port
if curl -s -m 3 http://127.0.0.1:$port/v1/decisions; then fail 'a site answers in place of CrowdSec'; fi
sleep 12 # the bouncer asks every 10 seconds
[[ ! -s /tmp/false-api.log ]] || fail "the false API received: $(head -c 300 /tmp/false-api.log)"
out=$(timeout 60 agentcall service.control '{"service":"crowdsec","action":"start"}' </dev/null 2>&1 || true)
[[ $out == *"port $port, because the site crowda listens on it"* ]] || fail "the error does not name the site: $out"
unsquat
systemctl reset-failed crowdsec
agent service.control '{"service":"crowdsec","action":"restart"}' >/dev/null
squat 8080 # free for people's apps
[[ $(curl -s -m 3 http://127.0.0.1:8080/) == stolen ]] || fail '8080 is not free'
unsquat

echo '== a ban closes a port that our rules open'
cscli decisions add --ip 198.18.0.2 --duration 1h >/dev/null 2>&1
cscli decisions add --ip 2001:db8:18::2 --duration 1h >/dev/null 2>&1
for ip in 198.18.0.1 2001:db8:18::1; do until_ shut $ip || fail "$ip: the ban has no effect"; done

echo '== it survives a reload of our rules and our boot unit'
apply token-crowdsec-0002
for ip in 198.18.0.1 2001:db8:18::1; do shut $ip || fail "$ip: our reload lifted the ban"; done
systemctl restart bulwarkcp-firewall.service
for ip in 198.18.0.1 2001:db8:18::1; do shut $ip || fail "$ip: our boot unit lifted the ban"; done

echo '== lifting the ban'
cscli decisions delete --all >/dev/null 2>&1
for ip in 198.18.0.1 2001:db8:18::1; do until_ reach $ip || fail "$ip: still closed"; done
echo '== a site or a visitor cannot get another address banned'
remove_site crowda
make_site crowda
/usr/lib/bulwarkcp/bulwarkcp-agent setup >/dev/null
banned() { cscli decisions list -o json | jq -e --arg ip "$1" '[.[]?.decisions[]? | select(.value == $ip)] | length > 0' >/dev/null; }
now=$(date '+%d/%b/%Y:%H:%M:%S +0000')
for i in $(seq 12); do
    # The first goes to auth.log, the second to syslog, the third pretends to be the unit.
    runuser -u s_crowda -- logger -p auth.info -t "sshd[$i]" "Failed password for root from 203.0.113.11 port $i ssh2"
    runuser -u s_crowda -- logger -p user.info -t "sshd[$i]" "Failed password for root from 203.0.113.12 port $i ssh2"
    printf 'MESSAGE=Failed password for root from 203.0.113.13 port %s ssh2\nSYSLOG_IDENTIFIER=sshd\n_SYSTEMD_UNIT=ssh.service\n_UID=0\n\n' "$i" |
        runuser -u s_crowda -- logger --journald
    # Basic auth with the name "203.0.113.14 -" in the log of nginx.
    curl -s -o /dev/null -u "203.0.113.14 -:x" "http://127.0.0.1/wp-config$i.php" || true
    printf '198.51.100.9 - 203.0.113.14 - [%s] "GET /admin%s.php HTTP/1.1" 404 10 "-" "Mozilla"\n' "$now" "$i" >>/var/log/nginx/access.log
    # The name a client gives to MariaDB.
    printf "%s 5 [Warning] Access denied for user 'x'@'203.0.113.15' (using password: YES)'@'localhost' (using password: YES)\n" "$(date '+%F %T')" >>/var/log/mysql/error.log
done
sleep 12
for i in 11 12 13 14 15; do if banned 203.0.113.$i; then fail "203.0.113.$i was banned by a forged line"; fi; done

echo '== real failures at SSH still lead to a ban'
systemctl start ssh.service
for _ in $(seq 20); do ip netns exec crowd timeout 2 bash -c 'exec 3<>/dev/tcp/198.18.0.1/22; echo nonsense >&3; cat <&3' >/dev/null 2>&1 || true; done
until_ banned 198.18.0.2 || fail 'SSH is not watched any more'
list=$(agent ban.list '{"since":0}' | tail -n 1)
grep -q '"address":"198.18.0.2","tool":"crowdsec"' <<<"$list" || fail "the panel does not list the ban: $list"
sleep 5 # a second rule, for slow attempts, bans a little later
agent ban.remove '{"address":"198.18.0.2"}' >/dev/null
if banned 198.18.0.2; then fail 'the panel cannot lift the ban'; fi
agent ban.list '{"since":0}' | tail -n 1 | grep -q '"recent":[1-9]' || fail 'the count of bans is wrong'
cscli decisions delete --all >/dev/null 2>&1

echo '== a user name that looks like the rest of the line bans nobody else'
forged() { ip netns exec crowd timeout 5 ssh -o BatchMode=yes -o StrictHostKeyChecking=no -o UserKnownHostsFile=/dev/null -o ConnectTimeout=3 -l "$1" 198.18.0.1 true 2>/dev/null || true; }
for _ in $(seq 6); do
    forged 'x from 203.0.113.16 port 22'
    forged 'root from 203.0.113.16 port 22 ssh2'
    forged 'x 203.0.113.16 port 22 [preauth]'
done
grep -q 'Invalid user x from 203.0.113.16' /var/log/auth.log || fail 'the names did not reach the log, so this proves nothing'
sleep 12
if banned 203.0.113.16; then fail 'a user name got somebody else banned'; fi
cscli decisions delete --all >/dev/null 2>&1

echo '== but not of the server itself, when somebody on it signs in to its public address'
if as_site timeout 2 bash -c 'exec 3<>/dev/tcp/198.18.0.1/22' 2>/dev/null; then fail 'a site reaches SSH on its own server'; fi
fails_from() { for _ in $(seq 20); do timeout 2 bash -c 'exec 3<>/dev/tcp/11.22.33.45/22; echo nonsense >&3; cat <&3' >/dev/null 2>&1 || true; done; }
ip addr add 11.22.33.45/32 dev lo
fails_from # not known yet, so this has to lead to a ban, or the test proves nothing
until_ banned 11.22.33.45 || fail 'the test does not lead to a ban'
sleep 5 # for the second rule, too
cscli decisions delete --all >/dev/null 2>&1
systemctl restart bulwarkcp-agent # it looks for its addresses when it starts
until_ grep -q 11.22.33.45 /etc/crowdsec/parsers/s02-enrich/bulwarkcp-own-addresses.yaml || fail 'the agent does not add its new address'
sleep 4 # CrowdSec starts again
until_ systemctl is-active -q crowdsec || fail 'CrowdSec does not start with the list of addresses'
fails_from
sleep 15
if banned 11.22.33.45; then fail 'the server is banned'; fi
ip addr del 11.22.33.45/32 dev lo
remove_site crowda
echo "memory: crowdsec $(pss crowdsec), bouncer $(pss crowdsec-firewall-bouncer)"

systemctl disable -q --now bulwarkcp-firewall.service
systemctl stop 'bulwarkcp-firewall-revert-*.timer' 2>/dev/null || true
nft delete table inet bulwarkcp
rm -rf /etc/bulwarkcp/firewall
echo 'crowdsec: OK'
