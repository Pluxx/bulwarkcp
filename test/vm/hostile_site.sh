#!/usr/bin/env bash
# A site that works against the panel: it stops the helpers in its files, breaks its document root before a suspension, swaps
# writable folders for links and looks for other sites in shared memory. Runs as root inside a disposable VM that has agentcall
# and PHP-FPM.
set -euo pipefail
# shellcheck source=test/vm/fixture.sh
source "$(dirname "$0")/fixture.sh"

php=$(find /usr/sbin -name 'php-fpm8.*' -printf '%f\n' | sort | tail -1); php=${php#php-fpm}
site() { # name, changes
    jq -nc --arg name "$1" --arg php "$php" "{site: ({name: \$name, kind: \"php\", domains: [\$name + \".test\"], docroot: \"public\", php_version: \$php,
        php: {memory_mb: 128, upload_mb: 16, max_execution_s: 30, max_children: 4, display_errors: true}, front_controller: false, port: 0,
        limits: {memory_mb: 512, cpu_percent: 200, tasks: 200}, https_redirect: false, hsts: false, maintenance: false, suspended: false,
        lock_code: false, rate_limit_rps: 0, hotlink_protection: false, memcached_mb: 0, redis_mb: 0} + (${2:-null}))}"
}
as() { setpriv --reuid "s_$1" --regid "s_$1" --clear-groups "${@:2}"; }
get() { curl -s --max-time 40 --resolve "$1:80:127.0.0.1" "http://$1$2"; }
seconds() { local start=$SECONDS; "$@" >/dev/null 2>&1 || true; echo $((SECONDS - start)); }
trash() { agent site.trash "{\"name\":\"$1\",\"trash_id\":\"$(date +%Y%m%d)-$(openssl rand -hex 4)\"}"; }
ok() { echo "ok    $*"; }
stoppers=()
cleanup() {
    [[ ${#stoppers[@]} == 0 ]] || kill -9 "${stoppers[@]}" 2>/dev/null || true
    for s in evil1 evil2 good; do trash "$s" >/dev/null 2>&1 || true; done
}
trap cleanup EXIT

for s in evil1 evil2 good; do agent site.apply "$(site $s)" >/dev/null || fail "create $s"; done

echo '== stopped helpers'
cat >/tmp/stopper.py <<'P'
import os, signal, sys
me = os.getuid()
while True:
    for pid in filter(str.isdigit, os.listdir("/proc")):
        try:
            with open("/proc/" + pid + "/cmdline", "rb") as f:
                if b"\0fileop\0" + sys.argv[1].encode() in f.read(): os.kill(int(pid), signal.SIGSTOP)
        except OSError: pass
P
chmod 644 /tmp/stopper.py
for s in evil1 evil2; do for _ in 1 2; do as $s python3 /tmp/stopper.py $s & stoppers+=($!); done; done
sleep 1
stopped=0
for _ in $(seq 20); do
    agentcall file.list '{"site":"evil1","path":"app"}' </dev/null >/tmp/hostile.log 2>&1 || { ! grep -q 'stopped the panel' /tmp/hostile.log || stopped=$((stopped + 1)); }
done
[[ $stopped -gt 0 ]] || fail "the test never stopped a helper: $(tail -c 500 /tmp/hostile.log)"
ok "$stopped of 20 helpers were stopped and ended at once"
for s in evil1 evil2; do
    for _ in $(seq 12); do agentcall file.list "{\"site\":\"$s\",\"path\":\"app\"}" </dev/null >/dev/null 2>&1 & done
    agentcall site.apply "$(site $s '{maintenance: true}')" </dev/null >/dev/null 2>&1 &
done
took=$(seconds agent file.list '{"site":"good","path":"app"}'); [[ $took -lt 10 ]] || fail "another site's files took $took s"
took=$(seconds agent site.apply "$(site good '{hotlink_protection: true}')"); [[ $took -lt 25 ]] || fail "another site's change took $took s"
ok 'other sites go on'

echo '== suspension'
as evil1 sh -c 'rm -rf /srv/sites/evil1/app/public && echo x >/srv/sites/evil1/app/public'
agent site.apply "$(site evil1 '{suspended: true}')" >/dev/null || fail 'the site prevents its suspension'
[[ -z $(pgrep -u s_evil1 || true) ]] || fail 'processes of the suspended site are left'
ok 'neither stopped helpers nor a broken document root prevent it'
kill -9 "${stoppers[@]}" 2>/dev/null || true
stoppers=()
sleep 1
[[ -z $(ps -eo stat,args | awk '$1 ~ /^T/ && /fileop/') ]] || fail 'a stopped helper is left'
refused conflict site.apply "$(site evil1)"
as evil1 rm /srv/sites/evil1/app/public
agent site.apply "$(site evil1)" >/dev/null || fail 'resume'

echo '== links in writable folders'
app=/srv/sites/evil1/app
as evil1 sh -c "cat >$app/public/w.php" <<'P'
<?php echo @file_put_contents($_GET['f'], 'x') ? 'WRITTEN' : 'denied';
P
locked='{lock_code: true, writable_paths: ["var", "var/cache", "up loads"]}'
agent site.apply "$(site evil1 "$locked")" >/dev/null || fail 'lock'
[[ $(get evil1.test "/w.php?f=$app/var/cache/a") == WRITTEN && $(get evil1.test "/w.php?f=$app/up%20loads/a") == WRITTEN ]] || fail 'writable folders'
[[ $(get evil1.test "/w.php?f=$app/public/x.php") == denied ]] || fail 'the code is not locked'
unit=bulwarkcp-site-evil1.service
for target in . ../backups /var/tmp public; do
    as evil1 sh -c "rm -rf '$app/var' && ln -s '$target' '$app/var'"
    systemctl reset-failed "$unit" 2>/dev/null || true
    if systemctl restart "$unit" 2>/dev/null; then fail "started with var -> $target"; fi
    [[ $(get evil1.test "/w.php?f=$app/public/x.php") != WRITTEN ]] || fail "var -> $target unlocked the code"
done
[[ $(journalctl -u "$unit" -n 50 -o cat) == *'missing or is a link'* ]] || fail 'no explanation in the journal'
refused invalid site.apply "$(site evil1 "$locked")"
as evil1 rm "$app/var"
agent site.restart '{"name":"evil1"}' >/dev/null || fail 'restart after the link is gone'
systemctl is-active -q bulwarkcp-site-evil1.socket || systemctl restart bulwarkcp-site-evil1.socket
[[ $(get evil1.test "/w.php?f=$app/var/a") == WRITTEN ]] || fail 'the folder is not back'
ok 'a link never widens access'

echo '== shared memory'
agent site.apply "$(site evil1)" >/dev/null
for s in evil1 good; do as $s sh -c "cat >/srv/sites/$s/app/public/shm.php" <<'P'
<?php
if (isset($_GET['set'])) { shell_exec('echo x >/dev/shm/probe; chmod 666 /dev/shm/probe; ipcmk -M 1024 -p 0666'); }
session_start(); $_SESSION['n'] = ($_SESSION['n'] ?? 0) + 1;
echo json_encode(['file' => trim(shell_exec('ls /dev/shm')), 'ipc' => (int) shell_exec('tail -n +2 /proc/sysvipc/shm | wc -l'), 'opcache' => opcache_get_status(false)['opcache_enabled'] ?? false, 'n' => $_SESSION['n']]);
P
done
own=$(get evil1.test '/shm.php?set=1'); other=$(get good.test /shm.php)
[[ $(jq -c '[.file,.ipc,.opcache,.n]' <<<"$own") == '["probe",1,true,1]' ]] || fail "own shared memory: $own"
[[ $(jq -c '[.file,.ipc]' <<<"$other") == '["",0]' ]] || fail "shared memory of another site: $other"
[[ ! -e /dev/shm/probe ]] || fail 'it reached the server'
ok "shared memory is private, opcache and sessions work: $own $other"

echo '== trash'
as evil1 sleep 600 &
trash evil1 >/dev/null || fail 'trash'
[[ -z $(pgrep -u s_evil1 || true) && -z $(find /etc/bulwarkcp/ssh -name s_evil1) ]] || fail 'a process or key is left'
ok 'no process and no key is left'
echo 'hostile_site: OK'
