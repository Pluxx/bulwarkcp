#!/usr/bin/env bash
# Transient units: no secrets for other users, no leftovers after a cancellation, and apt is never cut off.
# Runs as root inside a disposable VM.
set -euo pipefail
source "$(dirname "$0")/fixture.sh"

command -v jq >/dev/null || apt-get install -y -q jq >/dev/null
component restic restic
component mariadb mariadb
jobs_left() { systemctl list-units --all --plain --no-legend 'bulwarkcp-job-*' | awk '{print $1}'; }
no_jobs() { [[ -z $(jobs_left) ]]; }
until_() { local i; for ((i = 0; i < ${LIMIT:-150}; i++)); do if "$@"; then return 0; fi; sleep 0.1; done; return 1; }
cancel_after() { timeout "$1" agentcall "$2" "$3" </dev/null >/dev/null 2>&1 || true; }

remove_site unita
make_site unita
repo=/var/lib/bulwarkcp-backups/units
rm -rf $repo
trap 'remove_site unita; rm -rf $repo; userdel spy 2>/dev/null || true' EXIT
id spy >/dev/null 2>&1 || useradd --system --shell /usr/sbin/nologin spy

echo '== another user sees no secrets of a running unit'
runuser -u s_unita -- dd if=/dev/urandom of=/srv/sites/unita/app/data bs=1M count=300 status=none
input='{"site":"unita","repository":"local:units","password":"UnitPassword1","env":[{"name":"AWS_SECRET_ACCESS_KEY","value":"UnitSecretKey1"}],"keep_daily":1,"keep_weekly":0,"keep_monthly":0,"keep_all":false}'
agentcall backup.run "$input" </dev/null >/dev/null 2>&1 &
backup=$!
seen=0
while kill -0 $backup 2>/dev/null; do
    for unit in $(jobs_left); do
        shown=$(runuser -u spy -- systemctl show "$unit"; runuser -u spy -- systemctl cat "$unit" 2>/dev/null || true)
        [[ $shown != *ExecStart=* ]] || seen=$((seen + 1))
        [[ $shown != *UnitPassword1* && $shown != *UnitSecretKey1* ]] || fail "a secret is visible in $unit"
    done
    processes=$(runuser -u spy -- ps -eo args)
    [[ $(grep -v agentcall <<<"$processes") != *UnitSecretKey1* ]] || fail 'a secret is in the process list'
done
wait $backup || fail 'the backup failed'
((seen > 0)) || fail 'no unit was seen, so nothing was checked'

echo '== a cancellation stops the unit and everything in it'
rm -rf $repo
cancel_after 1.5 backup.run "$input"
LIMIT=120 until_ no_jobs || fail "still there: $(jobs_left)"
if pgrep -x restic >/dev/null; then fail 'restic still runs'; fi
agent db.drop '{"engine":"mariadb","name":"unitdb","user":"unitdb"}' >/dev/null
agent db.create '{"engine":"mariadb","name":"unitdb","user":"unitdb","password":"UnitPassword_123"}' >/dev/null
echo 'SELECT SLEEP(60);' | runuser -u s_unita -- tee /srv/sites/unita/backups/slow.sql >/dev/null
begin=$SECONDS
cancel_after 2 db.import '{"engine":"mariadb","name":"unitdb","user":"unitdb","password":"UnitPassword_123","site":"unita","path":"backups/slow.sql"}'
until_ no_jobs || fail "still there: $(jobs_left)"
if pgrep -u s_unita >/dev/null; then fail 'the import still runs'; fi
((SECONDS - begin < 20)) || fail 'stopping took too long'
for wait in 0.01 0.03 0.06 0.1; do cancel_after $wait db.import '{"engine":"mariadb","name":"unitdb","user":"unitdb","password":"UnitPassword_123","site":"unita","path":"backups/slow.sql"}'; done
until_ no_jobs || fail "canceled at the start, but still there: $(jobs_left)"
agent db.drop '{"engine":"mariadb","name":"unitdb","user":"unitdb"}' >/dev/null

echo '== a stopped agent leaves no unit behind'
agentcall backup.run "$input" </dev/null >/dev/null 2>&1 &
until_ pgrep -x restic >/dev/null || fail 'restic did not start'
systemctl restart bulwarkcp-agent
until_ no_jobs || fail "still there: $(jobs_left)"
wait
until_ test -S /run/bulwarkcp/agent.sock

echo '== apt finishes although the caller has gone'
apt-get purge -y -q memcached >/dev/null 2>&1 || true
systemctl unmask -q memcached.service
installed() { [[ $(dpkg-query -W -f '${db:Status-Status}' memcached 2>/dev/null) == installed ]]; }
log=/var/log/bulwarkcp/audit.log
agentcall component.install '{"component":"memcached"}' </dev/null >/dev/null 2>&1 &
caller=$!
running() { systemctl show -p ExecStart bulwarkcp-packages.service | grep -q 'install.*memcached'; }
LIMIT=1200 until_ running || fail 'apt did not start'
kill $caller
wait $caller 2>/dev/null || true
LIMIT=1200 until_ installed || fail 'the installation was cut off'
until_ no_jobs || fail "still there: $(jobs_left)"
[[ -z $(dpkg --audit) ]] || fail 'dpkg is in the middle of something'
finished() { tail -n 3 $log | jq -e 'select(.op == "component.install" and .msg == "done" and .input.component == "memcached")' >/dev/null; }
until_ finished || fail "the audit log does not report it: $(tail -n 1 $log)"
echo 'units: OK'
