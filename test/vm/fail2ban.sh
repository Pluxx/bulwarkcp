#!/usr/bin/env bash
# fail2ban: failed sign-ins over SSH get an address blocked, forged log lines don't, and the panel can let it in again.
# Runs as root inside a disposable VM.
set -euo pipefail
source "$(dirname "$0")/fixture.sh"
command -v jq >/dev/null || apt-get install -y -q jq >/dev/null
until_() { local i; for ((i = 0; i < 30; i++)); do if "$@"; then return 0; fi; sleep 0.5; done; return 1; }
bans() { agent ban.list '{"since":0}' | tail -n 1; }
blocked() { bans | jq -e --arg a "$1" '.bans[] | select(.address == $a and .tool == "fail2ban")' >/dev/null; }
reach() { ip netns exec f2b timeout 2 bash -c 'exec 3<>/dev/tcp/198.18.9.1/22' 2>/dev/null; }
shut() { ! reach; }
clean_up() { ip netns del f2b 2>/dev/null || true; ip link del fb0 2>/dev/null || true; }
trap clean_up EXIT
clean_up

agent component.install '{"component":"fail2ban"}' >/dev/null || fail 'installation'
agent component.install '{"component":"fail2ban"}' >/dev/null || fail 'second installation'
systemctl is-active -q fail2ban || fail 'not running'
[[ $(fail2ban-client status | grep -o 'Jail list:.*' | xargs) == 'Jail list: bulwarkcp-panel, bulwarkcp-probes, sshd' ]] || fail "jails: $(fail2ban-client status)"
bans | jq -e '.tools | index("fail2ban") != null' >/dev/null || fail 'the panel does not see it'

agent ban.remove '{"address":"198.18.9.2"}' >/dev/null # of an earlier run

echo '== lines that a local user forges have no effect'
for _ in {1..10}; do
    setpriv --reuid nobody --clear-groups logger -t sshd -p auth.info 'Failed password for root from 198.51.100.66 port 22 ssh2'
done
sleep 3
if blocked 198.51.100.66; then fail 'a forged line blocks an address'; fi

echo '== failed sign-ins'
ip netns add f2b
ip link add fb0 type veth peer name fb1 netns f2b
ip addr add 198.18.9.1/24 dev fb0; ip link set fb0 up
ip netns exec f2b bash -c 'ip addr add 198.18.9.2/24 dev fb1; ip link set fb1 up; ip link set lo up'
until_ reach || fail 'SSH is not reachable'
for name in guess{1..3} 'x from 198.51.100.67 port 22' 'x from 198.51.100.67 port 22 ssh2' 'root 198.51.100.67 port 22 [preauth]' 'x from 198.51.100.67' guess4; do
    ip netns exec f2b timeout 5 ssh -o BatchMode=yes -o StrictHostKeyChecking=no -o UserKnownHostsFile=/dev/null -o ConnectTimeout=3 -l "$name" 198.18.9.1 true 2>/dev/null || true
done
until_ blocked 198.18.9.2 || fail "not blocked: $(tail -n 5 /var/log/fail2ban.log)"
if blocked 198.51.100.67; then fail 'a user name got somebody else blocked'; fi
until_ shut || fail 'blocked, but it still gets through'
[[ $(bans | jq '.recent') -ge 1 ]] || fail 'the count is wrong'

echo '== the panel and other firewall changes'
agent firewall.apply '{"rules":[],"confirm_token":"fail2bantoken1234567890abcdefghij"}' >/dev/null
shut || fail 'loading our rules lets it in again'
refused invalid ban.remove '{"address":"--all"}'
agent ban.remove '{"address":"198.18.9.2"}' >/dev/null
until_ reach || fail 'still blocked'
if blocked 198.18.9.2; then fail 'still in the list'; fi

echo '== searches for holes'
web() { ip netns exec f2b curl -s -o /dev/null -m 3 --interface "$1" "${@:3}" "http://198.18.9.1$2" 2>/dev/null || true; }
web_open() { ip netns exec f2b timeout 2 bash -c 'exec 3<>/dev/tcp/198.18.9.1/80' 2>/dev/null; }
web_shut() { ! web_open; }
for n in 3 4 5 6 7; do ip netns exec f2b ip addr add "198.18.9.$n/24" dev fb1; agent ban.remove "{\"address\":\"198.18.9.$n\"}" >/dev/null; done
for _ in {1..12}; do
    web 198.18.9.3 /missing.html
    web 198.18.9.4 /.env -H 'Accept-Language: de' # what a browser sends for a planted image
    web 198.18.9.7 /.env -X POST # a webhook
    web 198.18.9.5 /.env -H 'X-Forwarded-For: 198.51.100.7'
    web 198.18.9.6 /.env -A 'Mozilla/5.0 (compatible; Googlebot/2.1)'
    setpriv --reuid nobody --clear-groups logger -t bulwarkcp_probe '198.51.100.68'
    setpriv --reuid nobody --clear-groups logger -t bulwarkcp-api 'time=2026-12-27T10:00:00.000Z level=INFO msg="sign-in failed" address=198.51.100.69'
done
for path in /.env /.git/config '/blog/.env?x=1' /vendor/phpunit/phpunit/src/Util/PHP/eval-stdin.php /boaform/admin/formLogin; do web 198.18.9.2 "$path"; done
until_ blocked 198.18.9.2 || fail "not blocked: $(journalctl -t bulwarkcp_probe -n 3 --no-pager -o short; tail -n 5 /var/log/fail2ban.log)"
until_ web_shut || fail 'blocked, but websites still answer'
reach || fail 'SSH is closed too'
bans | jq -e '.probes and any(.bans[]; .reason == "bulwarkcp-probes")' >/dev/null || fail 'the panel does not say why'
sleep 2
for address in 198.18.9.3 198.18.9.4 198.18.9.5 198.18.9.6 198.18.9.7 198.51.100.68 198.51.100.69; do
    if blocked "$address"; then fail "$address is blocked"; fi
done

echo '== the switch'
agent ban.probes '{"enabled":false}' >/dev/null
[[ ! -e /etc/bulwarkcp/nginx/probes.conf ]] || fail 'nginx still reports'
bans | jq -e '.probes == false' >/dev/null || fail 'the panel shows it as on'
/usr/lib/bulwarkcp/bulwarkcp-agent setup >/dev/null 2>&1 || fail 'setup' # what an upgrade runs
bans | jq -e '.probes == false' >/dev/null || fail 'an upgrade switches it on again'
agent ban.probes '{"enabled":true}' >/dev/null
[[ -e /etc/bulwarkcp/nginx/probes.conf ]] || fail 'nginx does not report'
agent ban.remove '{"address":"198.18.9.2"}' >/dev/null
until_ web_open || fail 'websites are still closed'

echo '== sign-ins to the panel'
guess() { curl -s -o /dev/null --unix-socket /run/bulwarkcp-api/api.sock -H 'Content-Type: application/json' -H "X-Real-IP: $1" -H 'X-Forwarded-Proto: https' -d "{\"email\":\"nobody@example.com\",\"password\":\"$2\"}" http://localhost/api/login; }
for i in {1..12}; do guess 198.18.9.2 "wrong$i"; done
until_ blocked 198.18.9.2 || fail "not blocked: $(journalctl -u bulwarkcp-api -n 5 --no-pager)"
bans | jq -e 'any(.bans[]; .reason == "bulwarkcp-panel")' >/dev/null || fail 'the panel does not say why'
until_ web_shut || fail 'blocked, but websites still answer'
reach || fail 'SSH is closed too'
agent ban.remove '{"address":"198.18.9.2"}' >/dev/null

echo '== the server itself'
ip addr add 11.22.33.45/32 dev lo
systemctl restart bulwarkcp-agent # it looks for its addresses when it starts
until_ grep -q 11.22.33.45 /etc/fail2ban/jail.d/zzz-bulwarkcp-own.local || fail 'the agent does not add its new address'
sleep 3 # fail2ban starts again
systemctl is-active -q fail2ban || fail 'fail2ban does not start with the list of addresses'
for i in {1..7}; do
    timeout 5 ssh -o BatchMode=yes -o StrictHostKeyChecking=no -o UserKnownHostsFile=/dev/null -b 11.22.33.45 "guess$i@11.22.33.45" true 2>/dev/null || true
done
sleep 5
ip addr del 11.22.33.45/32 dev lo
if blocked 11.22.33.45; then fail 'the server blocks itself'; fi
awk '/^Pss:/ {print "memory: " int($2 / 1024) " MB"}' "/proc/$(systemctl show -P MainPID fail2ban)/smaps_rollup"
echo 'fail2ban: OK'
