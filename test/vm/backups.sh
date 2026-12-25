#!/usr/bin/env bash
# Backups: snapshot, delete, restore; hostile links; separation of sites. Runs as root inside a disposable VM.
set -euo pipefail
source "$(dirname "$0")/fixture.sh"

command -v jq >/dev/null || apt-get install -y -q jq >/dev/null
# The first backup comes right after the installation, as on a new server.
apt-get purge -y -q restic >/dev/null 2>&1 || true
rm -rf /var/cache/bulwarkcp-restic
agent component.install '{"component":"restic"}' >/dev/null || fail 'installation'
repo=/var/lib/bulwarkcp-backups/scenario
rm -rf $repo
remove_site baka # of a run that was cut off
remove_site bakb
make_site baka
make_site bakb
app=/srv/sites/baka/app
as_site() { runuser -u s_baka -- "$@"; }
as_site mkdir -p $app/public $app/var/cache
echo 'version 1' | as_site tee $app/public/index.php >/dev/null
as_site chmod 0640 $app/public/index.php
echo junk | as_site tee $app/var/cache/junk >/dev/null
as_site ln -sfn /etc/shadow $app/link
as_site ln -sfn public/index.php $app/inner
as_site dd if=/dev/urandom of=$app/big bs=1M count=20 status=none
echo dump | as_site tee /srv/sites/baka/backups/db.sql.gz >/dev/null
echo 'secret of b' | runuser -u s_bakb -- tee /srv/sites/bakb/app/secret >/dev/null
echo '{"name":"baka"}' >/etc/bulwarkcp/sites/baka.json
big=$(sha256sum <$app/big)

# shellcheck disable=SC2016
password='Repository "password" $1'
target() { jq -nc --arg s "$1" --arg p "$password" '{site:$s,repository:"local:scenario",password:$p}'; }
run() { target "$1" | jq -c '. + {keep_daily:7,keep_weekly:4,keep_monthly:6}'; }
restore() { target "$1" | jq -c --arg id "$2" --argjson in_place "$3" '. + {snapshot:$id,in_place:$in_place}'; }

[[ $(agent backup.list "$(target baka)") == '{"snapshots":[]}' ]] || fail 'the list is not empty at first'
first=$(agent backup.run "$(run baka)" | jq -r .snapshot)
[[ $first =~ ^[0-9a-f]{64}$ ]] || fail "snapshot id $first"
[[ $(stat -c %U:%a $repo) == root:700 ]] || fail 'the repository is open to others'
size=$(agent backup.list "$(target baka)" | jq '.snapshots[0].size')
((size > 20000000)) || fail "size $size"

restic_as_root() { RESTIC_PASSWORD=$password restic -r $repo --no-cache --no-lock "$@"; }
list=$(restic_as_root ls "$first")
grep -qx '/etc/bulwarkcp/sites/baka.json' <<<"$list" || fail 'the site settings are missing'
if grep -q junk <<<"$list"; then fail 'the cache folder was saved'; fi
[[ $(restic_as_root snapshots --json | jq -r '.[0].hostname + " " + .[0].tags[0]') == 'bulwarkcp site:baka' ]] || fail 'host or tag'

echo '== a storage on the server itself'
remote() { target baka | jq -c --arg r "$1" '.repository = $r'; }
for address in 127.0.0.1:9 localhost:9 '[::1]:9' 169.254.169.254; do refused invalid backup.list "$(remote "rest:https://$address/")"; done
echo '127.0.0.1 here.test' >>/etc/hosts
start=$SECONDS
if agentcall backup.list "$(remote rest:https://here.test:9/)" </dev/null >/tmp/here.log 2>&1; then fail 'a name of the server itself works'; fi
grep -q "can't be on the server itself" /tmp/here.log || fail "a name of the server itself: $(tail -n 3 /tmp/here.log)"
[[ $((SECONDS - start)) -lt 15 ]] || fail "a name was refused only after $((SECONDS - start)) s"
sed -i '/ here\.test$/d' /etc/hosts
# A cloud whose DNS server has the address of the metadata, as at Google: only DNS may be reached there. The second address of the name
# gets the attempt past the lookup before it, as a name does that changes in between.
ip address add 169.254.169.254/32 dev lo
cat >/tmp/metadata.py <<'P'
import socket, threading
def answer(port):
    s = socket.create_server(("169.254.169.254", port))
    while True:
        s.accept()[0].close(); print(port, flush=True)
threading.Thread(target=answer, args=(53,), daemon=True).start()
answer(9)
P
python3 /tmp/metadata.py >/tmp/metadata.log & metadata=$!
own=$(ip -4 -o address show scope global | awk '$2 != "lo" {sub("/.*", "", $4); print $4; exit}')
printf '%s here.test\n' 169.254.169.254 "$own" >>/etc/hosts
mv /etc/resolv.conf /etc/resolv.conf.kept # often a link
{ cat /etc/resolv.conf.kept; echo 'nameserver 169.254.169.254'; } >/etc/resolv.conf
for port in 9 53; do
    if timeout 25 agentcall backup.list "$(remote rest:https://here.test:$port/)" </dev/null >/tmp/here.log 2>&1; then fail 'the metadata service is a storage'; fi
done
kill $metadata
ip address delete 169.254.169.254/32 dev lo
mv /etc/resolv.conf.kept /etc/resolv.conf
systemctl try-restart systemd-resolved # it took over the server from the file
sed -i '/ here\.test$/d' /etc/hosts
grep -q '^53$' /tmp/metadata.log || fail 'not even DNS is reached, so this proves nothing'
if grep -q '^9$' /tmp/metadata.log; then fail 'a storage reaches the metadata service'; fi

echo '== restore next to the live files'
as_site rm -r $app/public $app/big
agent backup.restore "$(restore baka "$first" false)" >/dev/null
restored=$app/.restore-${first:0:8}
[[ $(sha256sum <"$restored/app/big") == "$big" ]] || fail 'restored file differs'
[[ $(stat -c %U:%G:%a "$restored/app/public/index.php") == s_baka:s_baka:640 ]] || fail 'owner or mode'
[[ -f $restored/backups/db.sql.gz && ! -e $app/public ]] || fail 'restore into a copy folder'
[[ $(stat -c %U:%a "$restored") == s_baka:700 ]] || fail 'the copy is open to others'
agent file.list "{\"site\":\"baka\",\"path\":\".restore-${first:0:8}/app\"}" | jq -e '.entries[] | select(.name == "big")' >/dev/null || fail 'Files does not show the copy'
agent backup.run "$(run baka)" >/dev/null
if restic_as_root ls latest --tag site:baka | grep -F .restore-; then fail 'the copy was backed up again'; fi

echo '== a restore writes no more than allowed'
limited() { restore baka "$first" false | jq -c --argjson max "$1" '. + {max_bytes:$max}'; }
as_site rm -r "$restored"
refused failed backup.restore "$(limited 10000000)"
(($(du -sb "$restored" | cut -f1) < 11000000)) || fail 'the copy grew over the limit'
agent backup.restore "$(limited 60000000)" >/dev/null || fail 'a limit with enough room'
[[ $(sha256sum <"$restored/app/big") == "$big" ]] || fail 'the copy within the limit is not complete'

echo '== restore over the live files; a link in place of a folder must not lead outside'
install -d -m 0777 /tmp/outside
as_site ln -sfn /tmp/outside $app/public
echo 'newer file' | as_site tee $app/new >/dev/null
agent backup.restore "$(restore baka "${first:0:8}" true)" >/dev/null
[[ $(cat $app/public/index.php) == 'version 1' && $(sha256sum <$app/big) == "$big" ]] || fail 'restore in place'
[[ -z $(ls -A /tmp/outside) ]] || fail 'the restore followed a link'
[[ -f $app/new ]] || fail 'the restore deleted a newer file'
[[ $(readlink $app/inner) == public/index.php ]] || fail 'link'

echo '== two sites in one repository'
second=$(agent backup.run "$(run bakb)" | jq -r .snapshot)
[[ $(agent backup.list "$(target bakb)" | jq -r '.snapshots[].id') == "$second" ]] || fail 'site b sees other snapshots'
refused failed backup.restore "$(restore bakb "$first" false)"
# Of today and yesterday every snapshot stays, of the time before only what the plan keeps.
old() { restic_as_root backup -q --time "$1 03:00:00" --host bulwarkcp --tag site:baka /etc/hostname; }
old 2024-01-01
old 2024-01-02
kept=$(agent backup.list "$(target baka)" | jq -r '.snapshots[] | select(.time > "2025") | .id')
third=$(agent backup.run "$(run baka | jq -c '.keep_daily=1 | .keep_weekly=0 | .keep_monthly=0')" | jq -r .snapshot)
[[ $(agent backup.list "$(target baka)" | jq -r '.snapshots[].id' | sort) == "$(printf '%s\n' "$kept" "$third" | sort)" ]] || fail 'retention'
[[ $(agent backup.list "$(target bakb)" | jq '.snapshots | length') == 1 ]] || fail 'retention removed a snapshot of another site'

echo '== keep_all removes nothing, although keep_daily is 1'
old 2024-01-03
before=$(agent backup.list "$(target baka)" | jq '.snapshots | length')
fourth=$(agent backup.run "$(run baka | jq -c '.keep_daily=1 | .keep_weekly=0 | .keep_monthly=0 | .keep_all=true')" | jq -r .snapshot)
list=$(agent backup.list "$(target baka)")
[[ $(jq '.snapshots | length' <<<"$list") == $((before + 1)) ]] && grep -q "$fourth" <<<"$list" || fail 'keep_all'

echo '== a site swaps folders for links while restic reads'
# Files that only root can read, in every place a link could lead to.
planted=(/etc/ssl/private/planted.key /etc/ssl/planted.key /planted.key /etc/planted.key /root/planted.key /srv/planted.key /var/lib/planted.key
    /usr/local/planted.key /srv/sites/planted.key)
for file in "${planted[@]}"; do (umask 077 && echo PLANTED >"$file"); done
rm -f $app/huge
cat >/tmp/swap.py <<'P'
import ctypes, os, sys
libc = ctypes.CDLL(None)
os.chdir(sys.argv[1])
pairs = []
for i in range(600):
    parent, name = [("/etc/ssl", "private"), ("/etc", "ssl"), ("/", "etc"), ("/srv", "sites"), ("/usr", "local"), ("/", "root"), ("/var", "lib"), ("/proc", "self")][i % 8]
    os.makedirs(f"d{i}/{name}")
    for file in "planted.key", "environ":
        with open(f"d{i}/{name}/{file}", "w") as f: f.write("own\n")
    os.symlink(parent, f"l{i}")
    pairs.append((b"d%d" % i, b"l%d" % i))
print("ready", flush=True)
while True:
    for a, b in pairs:
        libc.renameat2(-100, a, -100, b, 2)  # RENAME_EXCHANGE
P
chmod 0644 /tmp/swap.py
as_site mkdir -p $app/race
setpriv --reuid s_baka --regid s_baka --clear-groups python3 /tmp/swap.py $app/race >/tmp/swap.log &
race=$!
for _ in $(seq 100); do ! grep -q ready /tmp/swap.log || break; sleep 0.1; done
for _ in $(seq "${RACES:-8}"); do agent backup.run "$(run baka)" >/dev/null || fail 'backup during the race'; done
kill $race; wait $race 2>/dev/null || true
for id in $(restic_as_root snapshots --tag site:baka --json | jq -r '.[] | select(.time > "2025") | .id'); do
    restic_as_root dump --archive tar "$id:$app" / >/tmp/race.tar 2>/dev/null
    if grep -aq PLANTED /tmp/race.tar; then fail "files of root are in the backup: $(tar -tf /tmp/race.tar | grep -m3 planted)"; fi
    if tar -tf /tmp/race.tar | grep -E 'race/.*(shadow|panel\.key|authorized_keys|cmdline)'; then fail 'names of foreign files are in the backup'; fi
    if grep -aqF 'Repository "password"' /tmp/race.tar; then fail 'the environment of restic is in the backup'; fi
done
rm -rf /tmp/race.tar /tmp/swap.py "${planted[@]}" $app/race

echo '== secrets and refusals'
agentcall backup.run "$(run bakb)" </dev/null >/dev/null 2>&1 &
for _ in $(seq 30); do
    if ps -eo args | grep -F 'Repository "password"' | grep -vE 'grep|agentcall'; then fail 'the password is in the process list'; fi
    for unit in $(systemctl list-units --plain --no-legend 'bulwarkcp-job-*' | awk '{print $1}'); do
        if systemctl show "$unit" 2>/dev/null | grep -qF 'Repository "password"'; then fail 'the password is visible over D-Bus'; fi
    done
done
wait
refused invalid backup.run "$(run baka | jq -c '. + {env:[{name:"LD_PRELOAD",value:"/srv/sites/baka/app/x.so"}]}')"
refused not_found backup.run "$(run missing)"
refused failed backup.list "$(target baka | jq -c '.password="wrong password"')"
if grep -qF 'Repository \"password' /var/log/bulwarkcp/audit.log; then fail 'the password is in the audit log'; fi

echo '== a canceled backup ends the unit'
as_site dd if=/dev/urandom of=$app/huge bs=1M count=600 status=none
timeout 3 agentcall backup.run "$(run baka)" </dev/null >/dev/null 2>&1 || true
for _ in $(seq 25); do pgrep -x restic >/dev/null || break; sleep 1; done
if pgrep -x restic >/dev/null; then fail 'restic still runs after the cancellation'; fi
rm $app/huge
agent backup.run "$(run baka)" >/dev/null || fail 'the repository is unusable after a canceled backup'
restic_as_root check >/dev/null 2>&1 || fail 'restic check'

remove_site baka
remove_site bakb
rm -rf $repo /tmp/outside
echo 'backups: OK'
