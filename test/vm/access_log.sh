#!/usr/bin/env bash
# site.access_log with the real nginx and logrotate: no line is lost or read twice. Runs as root inside a disposable VM.
set -euo pipefail
source "$(dirname "$0")/fixture.sh"

command -v jq >/dev/null && command -v curl >/dev/null || apt-get install -y -q jq curl >/dev/null
site='{"site":{"name":"logsite","kind":"static","domains":["logsite.test"],"docroot":"public","php":{"memory_mb":128,"upload_mb":16,"max_execution_s":30,"max_children":4,"display_errors":false},"front_controller":false,"port":0,"limits":{"memory_mb":512,"cpu_percent":100,"tasks":100},"https_redirect":false,"hsts":false,"maintenance":false,"suspended":false,"lock_code":false,"rate_limit_rps":0,"hotlink_protection":false,"memcached_mb":0,"redis_mb":0}}'
/usr/lib/bulwarkcp/bulwarkcp-agent setup >/dev/null
agent site.apply "$site" >/dev/null
logs=/srv/sites/logsite/logs
trap 'rm -f /etc/nginx/sites-enabled/logsite; agent site.trash "{\"name\":\"logsite\",\"trash_id\":\"20260101-aaaaaaaa\"}" >/dev/null; agent site.purge "{\"name\":\"logsite\",\"trash_id\":\"20260101-aaaaaaaa\"}" >/dev/null' EXIT

inode=0 offset=0 all=/tmp/access_log.read
: >$all
# Prints how much came back and moves the position.
follow() {
    local out
    out=$(agent site.access_log "{\"name\":\"logsite\",\"inode\":$inode,\"offset\":$offset}")
    inode=$(jq .inode <<<"$out") offset=$(jq .offset <<<"$out")
    jq -r .data <<<"$out" | base64 -d >>$all
    bytes=$(jq -r .data <<<"$out" | base64 -d | wc -c)
}
visit() { curl -s -o /dev/null --resolve logsite.test:80:127.0.0.1 "http://logsite.test/$1"; }
visits() { seq "$1" "$2" | xargs -P 8 -I{} curl -s -o /dev/null --resolve logsite.test:80:127.0.0.1 "http://logsite.test/n{}"; }

echo '== rotation while requests come in'
visits 1 50
follow
visits 51 60
(visits 61 400) &
sleep 0.3
logrotate --force /etc/logrotate.d/bulwarkcp
wait $!
visits 401 420
for _ in 1 2 3 4; do follow; done
[[ $inode == $(stat -c %i $logs/access.log) ]] || fail 'the position is not in the new file'
[[ -f $logs/access.log.1 ]] || fail 'nothing was rotated'
for i in $(seq 420); do echo "/n$i"; done | sort >/tmp/want
grep -oE '"GET /n[0-9]+ ' $all | cut -c6- | tr -d ' ' | sort >/tmp/got
diff /tmp/want /tmp/got >/tmp/log.diff || fail "lines are missing or twice: $(head -5 /tmp/log.diff)"

echo '== a busy site comes in parts below 1 MB'
line=$(tail -n 1 $logs/access.log)
{ yes "$line" || true; } | head -c 3000000 | sed '$d' >>$logs/access.log
total=0 parts=0
while follow; ((bytes > 0)); do
    ((bytes < 1048576)) || fail "$bytes bytes at once"
    total=$((total + bytes)) parts=$((parts + 1))
done
((total > 2900000 && parts > 3 && offset == $(stat -c %s $logs/access.log))) || fail "$total bytes in $parts parts"

echo '== refusals'
refused invalid site.access_log '{"name":"../etc","inode":0,"offset":0}'
refused invalid site.access_log '{"name":"logsite","inode":0,"offset":-1}'
refused not_found site.access_log '{"name":"nosuchsite","inode":0,"offset":0}'
mv $logs/access.log $logs/real; ln -s /etc/shadow $logs/access.log
refused denied site.access_log '{"name":"logsite","inode":0,"offset":0}'
rm $logs/access.log; mv $logs/real $logs/access.log
echo 'access_log: OK'
