#!/usr/bin/env bash
# A site that works against the panel: it stops the helpers in its files, breaks its document root before a suspension, swaps
# writable folders for links and looks for other sites in shared memory. Runs as root inside a disposable VM that has agentcall
# and PHP-FPM.
set -euo pipefail
# shellcheck source=test/vm/fixture.sh
source "$(dirname "$0")/fixture.sh"
command -v jq >/dev/null || apt-get install -y -q jq >/dev/null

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
    pkill -KILL -f 'freeze.py|stopper.py' || true
    [[ -z ${dumpable:-} ]] || sysctl -qw "fs.suid_dumpable=$dumpable"
    for s in evil1 evil2 good; do trash "$s" >/dev/null 2>&1 || true; done
}
trap cleanup EXIT

for s in evil1 evil2 good; do agent site.apply "$(site $s)" >/dev/null || fail "create $s"; done

echo '== a site that stops whatever the agent starts for it, before it is a helper'
# The next processes get the next numbers. If a fork of the agent itself were stopped, the agent would wait for it forever.
cat >/tmp/freeze.py <<'P'
import os, signal
load, stop, kill, me = os.open("/proc/loadavg", os.O_RDONLY), signal.SIGSTOP, os.kill, os.getpid()
while True:
    last = int(os.pread(load, 100, 0).split()[-1])
    for pid in range(last, last + 6):
        try: pid == me or kill(pid, stop)
        except OSError: continue
        try: # a thread of the panel that lets the site look in
            if open(f"/proc/{pid}/comm").read().strip() not in ("exe", "bulwarkcp-agent"): continue
            for tid in os.listdir(f"/proc/{pid}/task"):
                try: open("/tmp/peeked", "a").write(os.readlink(f"/proc/{pid}/task/{tid}/root") + "\n")
                except PermissionError: pass
        except OSError: pass
P
rm -f /tmp/peeked; touch /tmp/peeked; chown s_evil1 /tmp/peeked
dumpable=$(sysctl -n fs.suid_dumpable); sysctl -qw fs.suid_dumpable=1 # the kernel's loosest setting
chmod 644 /tmp/freeze.py
as evil1 python3 /tmp/freeze.py & stoppers+=($!)
sleep 1
stopped=0 since=$SECONDS
for _ in $(seq 400); do
    timeout 20 agentcall file.list '{"site":"evil1","path":"public"}' </dev/null >/tmp/hostile.log 2>&1 && code=0 || code=$?
    [[ $code != 124 ]] || fail "a call hangs after $stopped stopped ones: $(ps -eo user,stat,args | awk '$2 ~ /^T/')"
    if grep -q 'stopped the panel' /tmp/hostile.log; then stopped=$((stopped + 1)); fi
done
[[ $stopped -gt 100 ]] || fail "the attack stopped only $stopped helpers: $(tail -c 500 /tmp/hostile.log)"
for _ in $(seq 100); do timeout 10 agentcall system.info '{}' </dev/null >/dev/null 2>&1 || fail 'the agent answers nobody any more'; done
sysctl -qw "fs.suid_dumpable=$dumpable"
[[ ! -s /tmp/peeked ]] || fail "the site looked into $(wc -l </tmp/peeked) threads of the panel"
pkill -KILL -u s_evil1 -f freeze.py; stoppers=() # the number above is that of a shell around it
sleep 1
[[ -z $(ps -eo user,stat | awk '$1 == "s_evil1" && $2 ~ /^T/') ]] || fail 'something stopped is left'
[[ $(systemctl show bulwarkcp-agent -P NRestarts) == 0 ]] || fail 'the agent had to start again'
ok "$stopped of 400 were stopped, in $((SECONDS - since)) s, and the agent goes on"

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

echo '== a website with locked code and its scheduled command'
agent site.apply "$(site good '{lock_code: true, writable_paths: []}')" >/dev/null
app=/srv/sites/good/app
as good mkdir -p $app/public
as good tee $app/public/try.php >/dev/null <<'P'
<?php echo shell_exec('exec 2>&1; app=/srv/sites/good/app; touch $app/direct; touch /srv/sites/good/home/.npmrc
for p in /proc/[0-9]*; do touch $p/root$app/planted && echo PLANTED; touch $p/root/srv/sites/good/home/.npmrc && echo PLANTED; done
cat /etc/bulwarkcp/ssh/keys/* /etc/systemd/system/bulwarkcp-cron-* /etc/bulwarkcp/nginx/sites/* && echo READ
systemctl show -P ExecStart bulwarkcp-api.service && echo ASKED
getent hosts localhost >/dev/null && echo RESOLVES; touch /srv/sites/good/tmp/x && echo TMP; true');
P
agent cron.apply '{"site":"good","id":1,"schedule":"*-*-* 03:00:00","command":["bash","-c","echo $HOME; touch ~/kept '$app'/by-cron && sleep 6"],"timeout_s":60,"enabled":true}' >/dev/null
agent cron.run '{"site":"good","id":1}' >/dev/null
sleep 1
[[ -e $app/by-cron && -e /srv/sites/good/home/kept ]] || fail "the command can't write: $(journalctl -u bulwarkcp-cron-good-1 -n 5 --no-pager)"
out=$(get good.test /try.php)
[[ $(systemctl is-active bulwarkcp-cron-good-1.service) == activating ]] || fail 'the command ended too early for this test'
[[ $out == *TMP* && $out == *RESOLVES* && $out != *PLANTED* && $out != *READ* && $out != *ASKED* ]] || fail "the website: $out"
[[ ! -e $app/planted && ! -e $app/direct && ! -e /srv/sites/good/home/.npmrc ]] || fail 'the website has changed its code or the home of the command'
agent cron.delete '{"site":"good","id":1}' >/dev/null
ok 'the website reaches neither its code nor what its commands read'

echo '== a command of the site and the helpers of the agent'
as good tee $app/spy.py >/dev/null <<'P'
import os, time
# Helpers live for a moment and are hidden, so this guesses their numbers.
found, end = set(), time.time() + 12
open("/srv/sites/good/app/spy.ready", "w").close()
while time.time() < end:
    last = int(open("/proc/loadavg").read().split()[-1])
    for pid in range(last - 40, last + 20):
        try:
            os.listdir("/proc/%d/root/etc/bulwarkcp" % pid)
            found.add(open("/proc/%d/cmdline" % pid).read().replace("\0", " "))
        except OSError: pass
open("/srv/sites/good/app/spy.out", "w").write("\n".join(found) + "\nDONE\n")
P
as good sh -c "mkdir $app/many && cd $app/many && seq 20000 | xargs touch" # so that a helper takes longer
agent cron.apply '{"site":"good","id":1,"schedule":"*-*-* 03:00:00","command":["python3","spy.py"],"timeout_s":60,"enabled":true}' >/dev/null
agent cron.run '{"site":"good","id":1}' >/dev/null
for _ in $(seq 50); do [[ ! -e $app/spy.ready ]] || break; sleep 0.1; done
# With the capability of the command itself it can be reached: otherwise this would prove nothing.
setpriv --reuid s_good --regid s_good --clear-groups --inh-caps +block_suspend --ambient-caps +block_suspend sleep 2
for _ in $(seq 40); do agentcall file.list '{"site":"good","path":"app/many"}' </dev/null >/dev/null 2>&1 || true; done
for _ in $(seq 200); do ! grep -qs DONE $app/spy.out || break; sleep 0.1; done
out=$(<$app/spy.out)
[[ $out == *'sleep 2'*DONE* ]] || fail "the attack does not work at all: $out"
[[ $out != *fileop* ]] || fail "a command of the site reaches the files of the agent through a helper: $out"
agent cron.delete '{"site":"good","id":1}' >/dev/null
as good rm -r $app/many $app/spy.py $app/spy.out $app/spy.ready
ok 'it reaches none of them'

echo '== names of other sites'
[[ $(stat -c %a /etc/bulwarkcp/php) == 711 ]] || fail 'the folder of PHP settings can be listed'
as good tee $app/public/names.php >/dev/null <<'P'
<?php echo shell_exec('ls -R /etc/bulwarkcp /etc/bulwarkcp/php /etc/tmpfiles.d /etc/systemd/system /srv 2>/dev/null; cat /etc/bulwarkcp/php/good.conf >/dev/null && echo OWN');
P
out=$(get good.test /names.php)
[[ $out == *OWN* && $out != *evil* ]] || fail "it sees others: $out"
agent site.apply "$(site good '{php: {memory_mb: 99, upload_mb: 16, max_execution_s: 30, max_children: 4, display_errors: true}}')" >/dev/null
as good tee $app/public/limit.php >/dev/null <<<'<?php echo ini_get("memory_limit");'
[[ $(get good.test /limit.php) == 99M ]] || fail "PHP did not read its new settings: $(get good.test /limit.php)"
ok 'not in the settings, and PHP still reads its own'

echo '== a move to the trash that fails at the end'
agent cron.apply '{"site":"good","id":2,"schedule":"*-*-* 03:00:00","command":["true"],"timeout_s":60,"enabled":true}' >/dev/null
agent site.ssh_keys "{\"name\":\"good\",\"keys\":[\"$(ssh-keygen -q -t ed25519 -N '' -f /tmp/good.key <<<y >/dev/null; cut -d' ' -f1,2 /tmp/good.key.pub)\"]}" >/dev/null
chattr +i /srv/sites/.trash
if trash good >/dev/null 2>&1; then chattr -i /srv/sites/.trash; fail 'the test does not make it fail'; fi
chattr -i /srv/sites/.trash
[[ $(get good.test /shm.php) == *opcache* ]] || fail 'the site is offline'
[[ $(systemctl is-active bulwarkcp-cron-good-2.timer) == active && $(stat -c '%a %U %G' /etc/bulwarkcp/ssh/keys/s_good) == '640 root s_good' ]] || fail 'its command or key is gone'
ssh -i /tmp/good.key -o StrictHostKeyChecking=no -o UserKnownHostsFile=/dev/null -o BatchMode=yes -s s_good@localhost sftp </dev/null 2>/tmp/sftp.log || fail "SFTP: $(tail -n 3 /tmp/sftp.log)"
trash good >/dev/null || fail 'the second try'
[[ ! -e /srv/sites/good && ! -e /etc/systemd/system/bulwarkcp-cron-good-2.timer && $(get good.test /shm.php || true) != *opcache* ]] || fail 'the second try left something'
ok 'the site goes on, and the next try works'

echo '== trash'
as evil1 sleep 600 &
trash evil1 >/dev/null || fail 'trash'
[[ -z $(pgrep -u s_evil1 || true) && -z $(find /etc/bulwarkcp/ssh -name s_evil1) ]] || fail 'a process or key is left'
ok 'no process and no key is left'

echo '== the user number of a deleted site'
agent site.apply "$(site gone)" >/dev/null || fail 'create gone'
old=$(id -u s_gone) id=$(date +%Y%m%d)-$(openssl rand -hex 4)
[[ $old -ge 20000 && $(id -g s_gone) == "$old" ]] || fail "number $old"
remove() { agent site.trash "{\"name\":\"$1\",\"trash_id\":\"$id\"}" >/dev/null && agent site.purge "{\"name\":\"$1\",\"trash_id\":\"$id\"}" >/dev/null || fail "remove $1"; }
remove gone
if id s_gone >/dev/null 2>&1; then fail 'the user is still there'; fi
useradd --uid $((old + 1)) --no-create-home person # somebody else has the next number
agent site.apply "$(site next)" >/dev/null || fail 'create next'
new=$(id -u s_next)
userdel person
remove next
[[ $new == $((old + 2)) ]] || fail "after $old and one that is taken came $new"
ok "a new site never gets the files of an old one: $old, then $new"
echo 'hostile_site: OK'
