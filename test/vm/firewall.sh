#!/usr/bin/env bash
# Firewall: automatic revert, killed agent, confirmation, boot. Runs as root inside a disposable VM. Takes about three minutes.
set -euo pipefail
source "$(dirname "$0")/fixture.sh"

export DEBIAN_FRONTEND=noninteractive
command -v nft >/dev/null && command -v sshd >/dev/null && command -v jq >/dev/null || apt-get install -y -q nftables openssh-server jq >/dev/null
dir=/etc/bulwarkcp/firewall
systemctl stop 'bulwarkcp-firewall-revert-*.timer' 2>/dev/null || true
systemctl disable -q bulwarkcp-firewall.service
rm -rf $dir
nft delete table inet bulwarkcp 2>/dev/null || true
nft delete table inet other 2>/dev/null || true
nft 'add table inet other; add chain inet other keep'

loaded() { nft list table inet bulwarkcp 2>/dev/null; }
has() { [[ $(loaded) == *"$1"* ]]; }
apply() { agent firewall.apply "{\"rules\":$1,\"confirm_token\":\"$2\"}" >/dev/null; }
confirm() { agent firewall.confirm "{\"confirm_token\":\"$1\"}" >/dev/null; }
pending() { agent firewall.show '{}' | jq -r .pending; }
gone() { ! loaded >/dev/null; }
wait_until() { local i; for ((i = 0; i < 75; i++)); do if "$@"; then return 0; fi; sleep 1; done; fail "timeout: $*"; }
timers() { systemctl list-timers --all --no-legend 'bulwarkcp-firewall-revert-*' | wc -l; }
one='[{"port":25565,"port_end":0,"protocol":"tcp","rate_per_minute":30,"comment":"Game"}]'
two='[{"port":2456,"port_end":2458,"protocol":"udp","sources":["203.0.113.0/24","203.0.113.9","2001:db8::/32"],"rate_per_minute":0}]'

[[ $(agent firewall.show '{}') == '{"ruleset":"","pending":false}' ]] || fail 'there is a table before the first change'
refused not_found firewall.confirm '{"confirm_token":"token-token-token-1"}'

echo '== reverts without a confirmation'
apply "$one" token-token-token-1
has 'policy drop' && has 25565 || fail 'the rules are not loaded'
nft list set inet bulwarkcp ssh_ports | grep -qw 22 || fail 'SSH is not open'
[[ $(pending) == true ]] || fail 'pending'
shown=$(agent firewall.show '{}' | jq -r .ruleset)
[[ $shown == *'dport 25565'* && $shown == *'elements = { 22 }'* && $shown != *Error* ]] || fail "firewall.show: $shown"
refused denied firewall.confirm '{"confirm_token":"token-token-token-X"}'
sleep 45
has 25565 || fail 'reverted too early'
wait_until gone
[[ $(pending) == false ]] || fail 'still pending'
refused not_found firewall.confirm '{"confirm_token":"token-token-token-1"}'

echo '== confirm persists'
apply "$one" token-token-token-2
confirm token-token-token-2
systemctl is-enabled -q bulwarkcp-firewall.service || fail 'not loaded at boot'
[[ $(timers) == 0 ]] || fail 'a timer is left'

echo '== reverts to the confirmed rules after the agent was killed'
apply "$two" token-token-token-3
has 2456-2458 || fail 'the second rules are not loaded'
stay_down=/run/systemd/system/bulwarkcp-agent.service.d/stay-down.conf
install -D -m 0644 /dev/stdin $stay_down <<<$'[Service]\nRestart=no'
systemctl daemon-reload
systemctl kill --kill-whom=main -s KILL bulwarkcp-agent
sleep 30
if systemctl is-active -q bulwarkcp-agent; then fail 'the agent runs'; fi
wait_until has 25565
if has 2456-2458; then fail 'the second rules are still loaded'; fi
rm $stay_down
systemctl daemon-reload
systemctl start bulwarkcp-agent
sleep 1

echo '== a second change replaces a pending one'
apply "$two" token-token-token-4
apply "$one" token-token-token-5
refused denied firewall.confirm '{"confirm_token":"token-token-token-4"}'
[[ $(timers) == 1 ]] || fail 'not exactly one timer'
confirm token-token-token-5

echo '== traffic'
ip netns del client 2>/dev/null || true
ip link del fw0 2>/dev/null || true
ip netns add client
ip link add fw0 type veth peer name fw1 netns client
ip addr add 198.51.100.1/24 dev fw0
ip -6 addr add 2001:db8:5::1/64 dev fw0 nodad
ip link set fw0 up
ip netns exec client bash -c 'ip addr add 198.51.100.2/24 dev fw1; ip -6 addr add 2001:db8:5::2/64 dev fw1 nodad; ip link set fw1 up'
for port in 80 25565 9999; do python3 -m http.server --bind :: "$port" --directory /srv >/dev/null 2>&1 & done
# shellcheck disable=SC2046
trap 'kill $(jobs -p) 2>/dev/null; ip netns del client' EXIT
sleep 2
reach() { ip netns exec client timeout "${3:-2}" bash -c "exec 3<>/dev/tcp/$1/$2" 2>/dev/null; }
for ip in 198.51.100.1 2001:db8:5::1; do
    reach $ip 80 || fail "$ip: web is closed"
    reach $ip 25565 || fail "$ip: the opened port is closed"
    if reach $ip 9999; then fail "$ip: a port without a rule is open"; fi
    ip netns exec client ping -q -c 1 -W 2 $ip >/dev/null || fail "$ip: ping"
done
open=0
for _ in $(seq 60); do if reach 198.51.100.1 25565 0.2; then open=$((open + 1)); fi; done
((open > 0 && open < 25)) || fail "the rate limit let $open of 60 connections through"
reach 198.51.100.1 80 || fail 'the rate limit of one port closed another'

echo '== SSH only from some addresses'
systemctl start ssh.service
limited() { agent firewall.apply "{\"rules\":[{\"port\":1,\"port_end\":65535,\"protocol\":\"tcp\",\"rate_per_minute\":0}],\"ssh_sources\":$1,\"confirm_token\":\"$2\"}" >/dev/null; }
reach 198.51.100.1 22 || fail 'SSH is closed without a limit'
exec 4> >(ip netns exec client bash -c 'exec 3<>/dev/tcp/198.51.100.1/22; read -r _ <&3; read -r _; echo x >&3; timeout 5 cat <&3 >/tmp/old-session; echo "$?" >>/tmp/old-session')
sleep 1
limited '["203.0.113.0/24"]' token-token-token-7
for ip in 198.51.100.1 2001:db8:5::1; do
    if reach $ip 22; then fail "$ip: SSH is open for an address that is not listed"; fi
    reach $ip 9999 || fail "$ip: the limit of SSH closed another port"
done
echo go >&4
exec 4>&-
sleep 2
grep -q 'Invalid SSH' /tmp/old-session || fail 'an existing connection was cut'
limited '["198.51.100.2"]' token-token-token-8
reach 198.51.100.1 22 || fail 'SSH is closed for a listed address'
if reach 2001:db8:5::1 22; then fail 'SSH is open over IPv6, but only an IPv4 address is listed'; fi
limited '["203.0.113.0/24"]' token-token-token-9
if reach 198.51.100.1 22; then fail 'the third change is not active'; fi
sleep 50
wait_until reach 198.51.100.1 22 # nobody confirmed, so the lockout ends by itself
apply "$one" token-token-token-10
confirm token-token-token-10
refused invalid firewall.apply '{"rules":[],"ssh_sources":["10.0.0.1/8"],"confirm_token":"token-token-token-11"}'

echo '== boot'
cp /etc/ssh/sshd_config /tmp/sshd_config
sed -i 's/^#\?Port .*/Port 2222/' /etc/ssh/sshd_config
nft delete table inet bulwarkcp
rm -rf /run/sshd # as after a boot
systemctl restart bulwarkcp-firewall.service
has 25565 || fail 'the boot unit loads nothing'
nft list set inet bulwarkcp ssh_ports | grep -q 2222 || fail 'the new SSH port is closed after a boot'
cp /tmp/sshd_config /etc/ssh/sshd_config
nft list chain inet other keep >/dev/null || fail 'another table was removed'
refused invalid firewall.apply '{"rules":[{"port":90,"port_end":80,"protocol":"tcp","rate_per_minute":0}],"confirm_token":"token-token-token-6"}'

nft delete table inet other
nft delete table inet bulwarkcp
systemctl disable -q bulwarkcp-firewall.service
systemctl stop bulwarkcp-firewall.service
rm -rf $dir
echo 'firewall: OK'
