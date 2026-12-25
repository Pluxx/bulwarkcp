#!/usr/bin/env bash
# The numbers of the log check: right, not to be forged by a site or a local user, and cheap on large logs. Runs as root inside a disposable VM.
set -euo pipefail
source "$(dirname "$0")/fixture.sh"
command -v jq >/dev/null || apt-get install -y -q jq >/dev/null
command -v sudo >/dev/null || apt-get install -y -q sudo >/dev/null
ok() { echo "ok    $*"; }

make_site loga
make_site logb
logs=/srv/sites/loga/logs
id mallory >/dev/null 2>&1 || useradd --create-home --shell /bin/bash mallory
count() { agent logs.summary "{\"hours\":${2:-24},\"sites\":[{\"id\":1,\"name\":\"loga\"},{\"id\":2,\"name\":\"logb\"}]}" >/tmp/summary.json || fail "$1"; }
number() { jq -r --arg id "$1" --argjson site "${2:-0}" '[.counts[] | select(.id == $id and (.site // 0) == $site) | .value] | if length == 1 then .[0] else "missing" end' /tmp/summary.json; }
is() { [[ $2 == "$3" ]] || fail "$1: $2 instead of $3"; }
rm -f /etc/cron.d/new-file
systemctl reset-failed breaks greedy 2>/dev/null || true
count before
declare -A before
for n in ssh_failed_sign_ins sudo_uses sudo_refusals unit_failures units_failing_again out_of_memory_kills system_timer_changes; do
    before[$n]=$(number $n)
    [[ ${before[$n]} != missing ]] || fail "$n is missing: $(cat /tmp/agentcall.log)"
done
more() { is "$1" $(($(number "$1") - before[$1])) "$2"; }

start=$(date +%s)
echo '== real events'
now=$(date -Iseconds) stamp=$(date '+%Y/%m/%d %H:%M:%S')
request() { printf '%s - - [%s] "%s" %s 12 "-" "%s" loga.test 0.004\n' "$1" "$now" "$2" "$3" "${4:-x}"; }
{
    request 203.0.113.7 'GET / HTTP/1.1' 200
    request 203.0.113.7 'GET /.env HTTP/1.1' 200
    request 203.0.113.7 'GET /%2e%2e/%2e%2e/etc/passwd HTTP/1.1' 404
    request 203.0.113.8 'POST /wp-login.php HTTP/1.1' 502
    head -c 1000000 /dev/zero | tr '\0' x
    printf '\n\xff\xfe\x00\x1b[2J\n'
} >$logs/access.log
request 203.0.113.9 'GET / HTTP/1.1' 200 | gzip >$logs/access.log.2.gz
echo "$stamp [error] 1#1: *1 open() \"/srv/x\" failed (13: Permission denied), client: 203.0.113.7, server: x" >$logs/error.log
# shellcheck disable=SC2024 # root may read it
ssh-keyscan 127.0.0.1 >/dev/null 2>&1 || true
apt-get install -y -q sshpass >/dev/null 2>&1
sshpass -p wrong ssh -o NumberOfPasswordPrompts=1 -o StrictHostKeyChecking=no -o PreferredAuthentications=password -o PubkeyAuthentication=no nobody-here@127.0.0.1 true 2>/dev/null || true
ssh -o StrictHostKeyChecking=no -o BatchMode=yes nobody-here@127.0.0.1 true 2>/dev/null || true
sudo -u mallory true
su mallory -c 'echo x | sudo -S true' >/dev/null 2>&1 || true
echo 'mallory ALL=(root) NOPASSWD: /usr/bin/true' >/etc/sudoers.d/mallory
su mallory -c 'sudo /usr/bin/true' >/dev/null
rm /etc/sudoers.d/mallory
systemd-run -q --unit=breaks -p Restart=on-failure -p RestartSec=100ms -p StartLimitBurst=4 false || true
systemd-run -q --unit=greedy --wait -p MemoryMax=20M -p MemorySwapMax=0 python3 -c 'x = b"x" * 10**8' || true
echo '# x' >/etc/cron.d/new-file

echo '== forged ones'
su mallory -c 'for i in 1 2 3 4 5 6 7 8 9; do
    logger -t sshd "Failed password for root from 203.0.113.99 port 1 ssh2"
    logger -t sudo "root : user NOT in sudoers ; TTY=x ; COMMAND=x"
    logger -t kernel "Out of memory: Killed process 1 (x)"
    printf "MESSAGE_ID=d9b373ed55a64feb8242e02dbe79a49c\nUNIT=x.service\nMESSAGE=x\n_PID=1\n" | logger --journald
done'
journalctl --sync
sleep 1
count events
is requests "$(number requests 1)" 5
is 4xx "$(number responses_4xx 1)" 1
is 5xx "$(number responses_5xx 1)" 1
is busiest "$(number busiest_source_percent 1)" 60
is hidden "$(number attack_hidden_files_ok 1)" 1
is traversal "$(number attack_path_traversal 1)/$(number attack_path_traversal_ok 1)" 1/0
is login "$(number attack_login_guessing 1)" 1
is permission "$(number errors_permission 1)" 1
is 'an empty log' "$(number requests 2)" 0
more ssh_failed_sign_ins 2
more sudo_uses 2
more sudo_refusals 1
more unit_failures "$(journalctl -q -o cat --since "@$start" _PID=1 MESSAGE_ID=d9b373ed55a64feb8242e02dbe79a49c UNIT=breaks.service + _PID=1 MESSAGE_ID=d9b373ed55a64feb8242e02dbe79a49c UNIT=greedy.service | wc -l)"
more units_failing_again 1
more out_of_memory_kills 1
more system_timer_changes 1
[[ $(jq -r '.truncated // false' /tmp/summary.json) == false ]] || fail 'truncated'
[[ $(jq -r '[.. | strings] | unique | map(select(test("^[a-z0-9_]+$") | not)) | length' /tmp/summary.json) == 0 ]] || fail 'text of a log got out'
ok 'counted, without the forged ones'

echo '== a site with other things than logs'
chown s_logb:s_logb /srv/sites/logb/logs
rm -f /srv/sites/logb/logs/*
su -s /bin/sh s_logb -c 'mkfifo /srv/sites/logb/logs/access.log; ln -s /etc/shadow /srv/sites/logb/logs/error.log'
count hostile
is 'nothing about it' "$(number requests 2)" missing
is 'the other one is counted' "$(number requests 1)" 5
chown root:s_logb /srv/sites/logb/logs # as after a mistake
count hostile
is 'nothing about it' "$(number requests 2)" missing
ok 'left out'

echo '== large logs'
request 203.0.113.7 'GET /a/page.html?x=1 HTTP/1.1' 200 'Mozilla/5.0 (X11; Linux x86_64)' >/tmp/line
python3 -c 'import sys
line = open("/tmp/line", "rb").read() * 8000
with open(sys.argv[1], "wb") as f:
    while f.tell() < 1 << 30: f.write(line)' $logs/access.log
start=$SECONDS
count large & job=$!
sleep 4
systemctl list-units --plain --no-legend 'bulwarkcp-*' | grep -i summary || true
unit=$(systemctl list-units --plain --no-legend 'run-*' 'bulwarkcp-*' | awk '/logs-summary/ { print $1; exit }')
[[ -z $unit ]] || systemctl show "$unit" -p Nice -p CPUWeight -p IOSchedulingClass -p MemoryPeak -p User
wait $job
echo "      1 GB in $((SECONDS - start)) s, $(number requests 1) requests, truncated: $(jq -r '.truncated // false' /tmp/summary.json)"
rm -f $logs/access.log
userdel -r mallory 2>/dev/null
rm -f /etc/cron.d/new-file
systemctl reset-failed breaks greedy 2>/dev/null || true
remove_site loga; remove_site logb
echo 'logs_summary: OK'
