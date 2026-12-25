#!/usr/bin/env bash
# Files, cron and Git deploys against a running agent. Runs as root inside a test VM and exits non-zero on failure.
# Needs /usr/local/bin/agentcall (bin/agent-dev). Creates and removes the sites "alpha", "beta" and "gamma".
set -uo pipefail

if ! systemd-detect-virt --quiet --vm || [[ ! -x /usr/local/bin/agentcall || $EUID -ne 0 ]]; then
    echo 'Run this as root in a test VM only: it deletes sites and users.' >&2
    exit 2
fi

failures=0
err=$(mktemp)
ok() { printf 'ok    %s\n' "$1"; }
bad() {
    printf 'FAIL  %s\n' "$1"
    [[ -z ${2:-} ]] || printf '      %s\n' "$2"
    failures=$((failures + 1))
}
check() { # description, command…
    local what=$1
    shift
    if "$@" >/dev/null 2>&1; then ok "$what"; else bad "$what" "$*"; fi
}
op() { agentcall "$@" 2>"$err" </dev/null; }
works() { # description, op, json
    if out=$(op "$2" "$3"); then ok "$1"; else bad "$1" "$(tail -c 600 "$err")"; fi
}
refused() { # description, error code, op, json
    if out=$(op "$3" "$4"); then
        bad "$1" "accepted: ${out:0:300}"
    elif grep -q "^error $2:" "$err"; then
        ok "$1"
    else
        bad "$1" "expected $2, got $(tail -c 300 "$err")"
    fi
}
equals() { # description, expected, actual
    if [[ $2 == "$3" ]]; then ok "$1"; else bad "$1" "expected '$2', got '$3'"; fi
}
contains() { # description, part, text
    if [[ $3 == *"$2"* ]]; then ok "$1"; else bad "$1" "'$2' is not in '${3:0:500}'"; fi
}
lacks() { if [[ $3 == *"$2"* ]]; then bad "$1" "'$2' is in '${3:0:500}'"; else ok "$1"; fi; }
b64() { printf '%s' "$1" | base64 -w0; }
wait_for() { # seconds, command…
    local left=$1
    shift
    until "$@" >/dev/null 2>&1; do
        ((left-- > 0)) || return 1
        sleep 1
    done
}

clean_up() {
    if [[ -d /srv/sites/gamma ]]; then
        op site.trash '{"name":"gamma","trash_id":"20260101-filetest"}'
        op site.purge '{"name":"gamma","trash_id":"20260101-filetest"}'
    fi >/dev/null
    systemctl stop 'bulwarkcp-cron-alpha-*' 2>/dev/null
    rm -f /etc/systemd/system/bulwarkcp-cron-{alpha,beta}-* /etc/systemd/system/timers.target.wants/bulwarkcp-cron-{alpha,beta}-*
    systemctl daemon-reload
    for site in alpha beta; do
        pkill -KILL -u "s_$site" 2>/dev/null
        userdel "s_$site" 2>/dev/null
        rm -rf "/srv/sites/${site:?}"
        rm -f "/etc/bulwarkcp/ssh/keys/s_$site" "/etc/bulwarkcp/ssh/deploy/$site" "/etc/bulwarkcp/ssh/hosts/$site" "/etc/bulwarkcp/env/$site.env" "/etc/bulwarkcp/sites/$site.json"
        # also what the agent rendered: a vhost without its log folder stops nginx
        rm -rf "/etc/bulwarkcp/nginx/sites/$site.conf" "/etc/bulwarkcp/php/$site.conf" "/etc/bulwarkcp/certs/$site" \
            "/etc/tmpfiles.d/bulwarkcp-site-$site.conf" "/etc/systemd/system/bulwarkcp-site-$site."* "/etc/systemd/system/bulwarkcpsite-$site.slice"
    done
    systemctl daemon-reload
    rm -f /etc/bulwarkcp/ssh/hosts/gamma
    userdel -r git 2>/dev/null
    sed -i '/\.bulwarkcp\.test/d' /etc/hosts
    ip address delete 203.0.113.10/32 dev lo 2>/dev/null
    systemctl set-property --runtime bulwarkcp-agent MemoryMax=512M
}
trap 'clean_up; rm -f "$err"' EXIT
clean_up

packages=()
command -v git >/dev/null || packages+=(git)
command -v php >/dev/null || packages+=(php-cli)
command -v python3 >/dev/null || packages+=(python3)
command -v curl >/dev/null || packages+=(curl)
command -v setfacl >/dev/null || packages+=(acl)
[[ -x /usr/sbin/nginx ]] || packages+=(nginx)
[[ -x /usr/sbin/sshd ]] || packages+=(openssh-server)
if ((${#packages[@]})); then
    apt-get update -q >/dev/null && DEBIAN_FRONTEND=noninteractive apt-get install -yq "${packages[@]}" >/dev/null || exit 1
fi

for site in alpha beta; do
    useradd --system --user-group --home-dir "/srv/sites/$site" --shell /usr/sbin/nologin "s_$site"
    install -d -m 0755 /srv/sites "/srv/sites/$site"
    install -d -o "s_$site" -g "s_$site" -m 0750 "/srv/sites/$site/app"
    install -d -o "s_$site" -g "s_$site" -m 0700 "/srv/sites/$site/tmp" "/srv/sites/$site/backups"
    install -d -o root -g "s_$site" -m 0750 "/srv/sites/$site/logs"
done
install -d -m 0755 /etc/bulwarkcp /etc/bulwarkcp/env /etc/bulwarkcp/sites
as() { setpriv --reuid "s_$1" --regid "s_$1" --clear-groups "${@:2}"; }
A=/srv/sites/alpha/app
B=/srv/sites/beta/app
as beta sh -c "umask 077; echo 'beta secret' > $B/secret.txt"

echo '# files'
works 'write a file' file.write "{\"site\":\"alpha\",\"path\":\"a.txt\",\"offset\":0,\"final\":true,\"data\":\"$(b64 hello)\"}"
etag=$(sed 's/.*"etag":"\([0-9a-f]*\)".*/\1/' <<<"$out")
equals 'the site user owns it' 's_alpha:s_alpha 644' "$(stat -c '%U:%G %a' $A/a.txt)"
works 'read it' file.read '{"site":"alpha","path":"a.txt","offset":0,"length":100}'
contains 'the content arrives' "$(b64 hello)" "$out"
chmod 0600 $A/a.txt
works 'overwrite with etag' file.write "{\"site\":\"alpha\",\"path\":\"a.txt\",\"offset\":0,\"final\":true,\"etag\":\"$etag\",\"data\":\"$(b64 second)\"}"
equals 'the mode stays' 600 "$(stat -c %a $A/a.txt)"
refused 'an old etag' conflict file.write "{\"site\":\"alpha\",\"path\":\"a.txt\",\"offset\":0,\"final\":true,\"etag\":\"$etag\",\"data\":\"$(b64 third)\"}"
works 'mkdir' file.mkdir '{"site":"alpha","path":"dir/sub"}'
works 'mkdir again changes nothing' file.mkdir '{"site":"alpha","path":"dir/sub"}'
works 'rename' file.rename '{"site":"alpha","from":"a.txt","to":"dir/b.txt"}'
works 'list' file.list '{"site":"alpha","path":"dir"}'
contains 'the list has the file' '"name":"b.txt"' "$out"
works 'search' file.search '{"site":"alpha","path":".","text":"second"}'
contains 'search finds the line' 'dir/b.txt:1:second' "$out"
works 'archive' file.archive '{"site":"alpha","path":"dir"}'
works 'extract' file.extract '{"site":"alpha","path":"dir.zip"}'
equals 'the copy has the content' second "$(cat $A/dir-1/dir/b.txt)"
works 'chmod' file.chmod '{"site":"alpha","path":"dir/b.txt","mode":"640"}'
refused 'setuid bits' invalid file.chmod '{"site":"alpha","path":"dir/b.txt","mode":"4755"}'
refused 'delete the app folder' invalid file.delete '{"site":"alpha","path":"."}'
works 'delete' file.delete '{"site":"alpha","path":"dir-1"}'
refused 'delete it again' not_found file.delete '{"site":"alpha","path":"dir-1"}'
refused 'a site that does not exist' not_found file.list '{"site":"nosuch","path":"."}'
refused 'a site named like a system user' not_found file.list '{"site":"root","path":"."}'

echo '# links and hostile content'
as alpha ln -s /etc/shadow $A/shadow
as alpha ln -s /srv/sites/beta/app $A/beta
as alpha ln -s ../../beta/app/secret.txt $A/relative
as alpha mkfifo $A/pipe
as alpha ln -s /proc/1/environ $A/proc
for name in shadow beta/secret.txt relative proc; do
    refused "read through $name" denied file.read "{\"site\":\"alpha\",\"path\":\"$name\",\"offset\":0,\"length\":100}"
    refused "write through $name" denied file.write "{\"site\":\"alpha\",\"path\":\"$name\",\"offset\":0,\"final\":true,\"data\":\"eA==\"}"
    refused "chmod through $name" denied file.chmod "{\"site\":\"alpha\",\"path\":\"$name\",\"mode\":\"777\"}"
done
refused 'list through a link' denied file.list '{"site":"alpha","path":"beta"}'
refused 'delete through a link' denied file.delete '{"site":"alpha","path":"beta/secret.txt"}'
refused 'extract into another site' denied file.extract '{"site":"alpha","path":"beta/x.zip"}'
refused 'read a pipe without hanging' invalid file.read '{"site":"alpha","path":"pipe","offset":0,"length":100}'
refused 'a path with ..' invalid file.read '{"site":"alpha","path":"../../beta/app/secret.txt","offset":0,"length":100}'
refused 'an absolute path' invalid file.read '{"site":"alpha","path":"/etc/shadow","offset":0,"length":100}'
refused 'a name with a line break' invalid file.mkdir '{"site":"alpha","path":"a\nb"}'
works 'a name that looks like an option' file.mkdir '{"site":"alpha","path":"-rf"}'
works 'search stays inside' file.search '{"site":"alpha","path":".","text":"secret"}'
lacks 'no text of the other site' 'beta secret' "$out"
works 'the link itself can be deleted' file.delete '{"site":"alpha","path":"shadow"}'
check '/etc/shadow is still there' test -s /etc/shadow

python3 - $A <<'PY'
import struct, sys, zipfile
base = sys.argv[1]
with zipfile.ZipFile(base + '/slip.zip', 'w') as z: z.writestr('../../beta/app/evil', 'x')
with zipfile.ZipFile(base + '/link.zip', 'w') as z:
    i = zipfile.ZipInfo('l'); i.create_system = 3; i.external_attr = 0o120777 << 16; z.writestr(i, '/etc')
with zipfile.ZipFile(base + '/bomb.zip', 'w', zipfile.ZIP_DEFLATED) as z:
    with z.open('zeros', 'w', force_zip64=True) as f:
        for _ in range(200): f.write(b'\0' * (1 << 20))
with zipfile.ZipFile(base + '/many.zip', 'w') as z:
    for i in range(100001): z.writestr(str(i), '')
# Three million entries: reading the directory alone needs more memory than the helper may use.
n = 3000000
entry = struct.pack('<IHHHHHHIIIHHHHHII', 0x02014b50, 20, 20, 0, 0, 0, 0, 0, 0, 0, 1, 0, 0, 0, 0, 0, 0) + b'a'
with open(base + '/huge.zip', 'wb') as f:
    f.write(entry * n)
    f.write(struct.pack('<IQHHIIQQQQ', 0x06064b50, 44, 45, 45, 0, 0, n, n, len(entry) * n, 0))
    f.write(struct.pack('<IIQI', 0x07064b50, 0, len(entry) * n, 1))
    f.write(struct.pack('<IHHHHIIH', 0x06054b50, 0, 0, 0xffff, 0xffff, 0xffffffff, 0xffffffff, 0))
PY
agent=$(systemctl show -p MainPID --value bulwarkcp-agent)
chown s_alpha:s_alpha $A/huge.zip
refused 'extract huge.zip' failed file.extract '{"site":"alpha","path":"huge.zip"}'
lacks 'the crash report is not shown' goroutine "$(cat "$err")"
equals 'the agent survives it' "$agent" "$(systemctl show -p MainPID --value bulwarkcp-agent)"
cp $A/huge.zip $B/ && chown s_beta:s_beta $B/huge.zip
crowd() { # how many extractions per site
    local jobs=()
    for _ in $(seq "$1"); do
        for site in alpha beta; do
            agentcall file.extract "{\"site\":\"$site\",\"path\":\"huge.zip\"}" >/dev/null 2>&1 </dev/null &
            jobs+=($!)
        done
    done
    wait "${jobs[@]}"
}
crowd 5
equals 'and many of them at once' "$agent" "$(systemctl show -p MainPID --value bulwarkcp-agent)"
kills() { sed -n 's/^oom_kill //p' /sys/fs/cgroup/system.slice/bulwarkcp-agent.service/memory.events; }
before=$(kills)
systemctl set-property --runtime bulwarkcp-agent MemoryMax=80M
crowd 3
systemctl set-property --runtime bulwarkcp-agent MemoryMax=512M
check 'with too little memory the kernel ends helpers' test "$(kills)" -gt "$before"
equals 'but not the agent' "$agent" "$(systemctl show -p MainPID --value bulwarkcp-agent)"
works 'which still answers' file.list '{"site":"alpha","path":"."}'
rm -f "${A:?}/huge.zip" "${B:?}/huge.zip"
for name in slip link bomb many; do
    chown s_alpha:s_alpha "$A/$name.zip"
    refused "extract $name.zip" invalid file.extract "{\"site\":\"alpha\",\"path\":\"$name.zip\"}"
    check "$name.zip left nothing" test ! -e "$A/$name"
    rm -f "${A:?}/$name.zip"
done

# The site swaps a folder for a link to another site while the agent works in it.
as alpha mkdir $A/swap $A/real
as alpha sh -c "echo own > $A/real/secret.txt"
as alpha python3 - $A <<'PY' &
import os, sys
os.chdir(sys.argv[1])
os.symlink('/srv/sites/beta/app', 'evil')
while True:
    try:
        os.rename('swap', 'spare'); os.rename('evil', 'swap'); os.rename('swap', 'evil'); os.rename('spare', 'swap')
    except OSError: pass
PY
racer=$!
leaked=0
for _ in $(seq 60); do
    op file.write '{"site":"alpha","path":"swap/planted","offset":0,"final":true,"data":"eA=="}' >/dev/null
    out=$(op file.read '{"site":"alpha","path":"swap/secret.txt","offset":0,"length":100}')
    [[ $out != *"$(b64 'beta sec')"* ]] || leaked=1
done
pkill -KILL -u s_alpha python3
wait $racer 2>/dev/null
equals 'a swapped folder leaks nothing' 0 $leaked
check 'and nothing was planted' test ! -e $B/planted
for name in swap spare evil real beta relative pipe proc -rf dir dir.zip; do rm -rf "${A:?}/$name"; done

echo '# scan'
as alpha mkdir -p $A/wp-content/uploads
as alpha sh -c "printf '%s' '<?php system(\$_GET[\"c\"]);' > $A/wp-content/uploads/x.php; printf '<?php echo 1;' > $A/index.php; cp /bin/true $A/suid; chmod 4755 $A/suid"
works 'scan' site.scan '{"name":"alpha"}'
contains 'finds the shell' 'wp-content/uploads/x.php: runs commands from a web request' "$out"
contains 'finds the setuid file' 'suid: runs with the rights' "$out"
lacks 'leaves normal code alone' 'index.php' "$out"
as alpha python3 -c "
import os
os.mkdir('$A/a-crowd')
for i in range(210000): os.mknod('$A/a-crowd/%d' % i)"
works 'a crowded folder does not stop the scan' site.scan '{"name":"alpha"}'
contains 'which still finds the shell' 'wp-content/uploads/x.php: runs commands' "$out"
works 'and it can be listed' file.list '{"site":"alpha","path":"a-crowd"}'
contains 'in part' '"truncated":true' "$out"
rm -rf "${A:?}/a-crowd"
rm -rf "${A:?}/wp-content" "${A:?}/suid"

echo '# clone'
as alpha sh -c "mkdir $A/public; echo new > $A/public/page; ln -s $A/public $A/abs; echo KEY=1 > $A/.env; ln -s /etc/passwd $A/out"
works 'clone' site.clone_files '{"from":"alpha","to":"beta"}'
equals 'the target user owns the copy' s_beta "$(stat -c %U $B/public/page)"
equals 'links point into the copy' new "$(cat $B/abs/page)"
check 'the environment file came along' test -f $B/.env
check 'a link to outside did not' test ! -L $B/out
equals 'the old content is kept' 'beta secret' "$(cat $B/.before-clone-*/secret.txt)"
as alpha sh -c "mkdir $A/closed; chmod 000 $A/closed"
refused 'a folder that cannot be read ends the clone' failed site.clone_files '{"from":"alpha","to":"beta"}'
equals 'and the target stays as it was' "1 new" "$(ls -d $B/.before-clone-* | wc -l) $(cat $B/public/page)"
check 'without leftovers' bash -c "! ls -d $B/.bcp-*"
rmdir $A/closed
refused 'a clone onto itself' invalid site.clone_files '{"from":"alpha","to":"alpha"}'

echo '# keys'
key="ssh-ed25519 AAAAC3NzaC1lZDI1NTE5AAAAIOMqqnkVzrm0SdG6UOoqKLsabgH5C9okWi0dh2l9GKJl me@example"
works 'set SFTP keys' site.ssh_keys "{\"name\":\"alpha\",\"keys\":[\"$key\"]}"
equals 'root owns the key file' 'root 640' "$(stat -c '%U %a' /etc/bulwarkcp/ssh/keys/s_alpha)"
contains 'the user is in the SFTP group' sftp-sites "$(id -nG s_alpha)"
works 'set them again' site.ssh_keys "{\"name\":\"alpha\",\"keys\":[\"$key\"]}"
works 'remove them' site.ssh_keys '{"name":"alpha","keys":[]}'
check 'the file is gone' test ! -e /etc/bulwarkcp/ssh/keys/s_alpha
lacks 'the user left the group' sftp-sites "$(id -nG s_alpha)"
refused 'a key with options' invalid site.ssh_keys "{\"name\":\"alpha\",\"keys\":[\"command=\\\"x\\\" $key\"]}"

echo '# cron'
printf 'GREETING="hi there"\n' >/etc/bulwarkcp/env/alpha.env
chmod 0600 /etc/bulwarkcp/env/alpha.env
as alpha tee $A/args.php >/dev/null <<'PHP'
#!/usr/bin/env php
<?php echo json_encode([array_slice($argv, 1), getenv('GREETING'), getcwd(), @file_put_contents('/etc/x', '')]), "\n"; exit((int) ($argv[2] ?? 0));
PHP
chmod 0755 $A/args.php
cron() { # id, schedule, command, timeout, enabled
    printf '{"site":"alpha","id":%s,"schedule":"%s","command":%s,"timeout_s":%s,"enabled":%s}' "$@"
}
finished() { [[ $(op cron.status "{\"site\":\"alpha\",\"id\":$1}") =~ \"result\":\"(success|exit-code|timeout)\" ]]; }
hostile='a \"b\" \\ %n $HOME ${X} ; '"'q'"' %% $$'
works 'create' cron.apply "$(cron 1 '*-*-* 03:00' "[\"args.php\",\"$hostile\",\"3\",\";\"]" 60 true)"
works 'run now' cron.run '{"site":"alpha","id":1}'
check 'it finishes' wait_for 15 finished 1
works 'status' cron.status '{"site":"alpha","id":1}'
contains 'exit code' '"result":"exit-code","exit_code":3' "$out"
lacks 'the next run is known' '"next_run":""' "$out"
log=$(journalctl -u 'bulwarkcp-cron-alpha-*' -o cat --no-pager)
contains 'arguments arrive unchanged' "[\"$hostile\",\"3\",\";\"]" "$log"
contains 'the environment is there' '"hi there"' "$log"
contains 'the system is read-only' 'alpha\/app",false]' "$log"
works 'apply again' cron.apply "$(cron 1 '*-*-* 03:00' '["php","-v"]' 60 true)"
works 'a schedule with a time zone' cron.apply "$(cron 1 'Mon..Fri 08:00 Europe/Berlin' '["php","-v"]' 60 true)"
for schedule in '*:*:*' '*:*:0/30' '*:0:0,1'; do
    refused "more often than once a minute: $schedule" invalid cron.apply "$(cron 2 "$schedule" '["php"]' 60 true)"
done
works 'every minute' cron.apply "$(cron 2 '*:*' '["php","-r","echo getmyuid();"]' 60 true)"
check 'the timer starts it' wait_for 65 finished 2
works 'switch it off' cron.apply "$(cron 2 '*:*' '["php","-v"]' 60 false)"
check 'the timer is off' bash -c '! systemctl is-active bulwarkcp-cron-alpha-2.timer && ! systemctl is-enabled bulwarkcp-cron-alpha-2.timer'
works 'a long command' cron.apply "$(cron 3 'daily' '["sleep","30"]' 2 false)"
works 'runs although it is off' cron.run '{"site":"alpha","id":3}'
refused 'but not twice at once' conflict cron.run '{"site":"alpha","id":3}'
check 'the time limit ends it' wait_for 15 finished 3
works 'status of one that is off' cron.status '{"site":"alpha","id":3}'
contains 'the time limit is reported' '"result":"timeout"' "$out"
works 'a short command' cron.apply "$(cron 3 'daily' '["true"]' 2 false)"
works 'run it' cron.run '{"site":"alpha","id":3}'
check 'success is known although it is off' wait_for 10 bash -c 'agentcall cron.status "{\"site\":\"alpha\",\"id\":3}" </dev/null | grep -q success'
refused 'a schedule in the past' invalid cron.apply "$(cron 4 '2020-01-01 00:00' '["php"]' 60 true)"
refused 'nonsense as schedule' invalid cron.apply "$(cron 4 'sometimes' '["php"]' 60 true)"
refused 'a command that does not exist' not_found cron.apply "$(cron 4 'daily' '["nosuch"]' 60 true)"
refused 'a command outside' invalid cron.apply "$(cron 4 'daily' '["/usr/sbin/reboot"]' 60 true)"
check 'refused commands leave no unit' bash -c '! ls /etc/systemd/system/bulwarkcp-cron-alpha-4.*'
for id in 1 2 3 3; do works "delete $id" cron.delete "{\"site\":\"alpha\",\"id\":$id}"; done
check 'no units are left' bash -c '! ls /etc/systemd/system/ /etc/systemd/system/timers.target.wants | grep bulwarkcp-cron-alpha'
refused 'status of a deleted one' not_found cron.status '{"site":"alpha","id":1}'

echo '# deploy'
# A Git server on this machine: user "git" accepts only the deploy key.
useradd -m -s /bin/bash git
# A documentation address, because deploys cannot reach private ones.
ip address add 203.0.113.10/32 dev lo
printf '203.0.113.10 git.bulwarkcp.test\n127.0.0.1 private.bulwarkcp.test\n' >>/etc/hosts
systemctl start ssh
works 'deploy key' site.deploy_key '{"name":"alpha"}'
public=$(sed 's/.*"public_key":"\([^"]*\)".*/\1/' <<<"$out")
works 'deploy key again' site.deploy_key '{"name":"alpha"}'
contains 'the key stays the same' "$public" "$out"
equals 'only root reads the private key' 'root 600' "$(stat -c '%U %a' /etc/bulwarkcp/ssh/deploy/alpha)"
install -d -o git -m 0700 /home/git/.ssh
echo "$public" >/home/git/.ssh/authorized_keys
chown git /home/git/.ssh/authorized_keys
install -d -o git /home/git/repo /home/git/repo/public
gitas() { setpriv --reuid git --regid git --init-groups env HOME=/home/git git -C /home/git/repo -c user.name=t -c user.email=t@example "$@"; }
gitas init -q -b main
commit() { # artisan code, name of the commit's tag
    echo "<?php $1" >/home/git/repo/artisan
    echo "$2" >/home/git/repo/public/version
    gitas add -A && gitas commit -qm "$2" && gitas tag "$2"
}
deploy() { # ref, release
    printf '{"name":"alpha","repository":"git@git.bulwarkcp.test:repo","ref":"%s","release":"%s","build":["artisan-optimize"],"shared":["storage",".env"],"keep":2}' "$1" "$2"
}
echo '* export-ignore' >/home/git/repo/.gitattributes # must not leave files out of a deploy
commit 'file_put_contents("built", getenv("GREETING").getenv("HOME")); echo "building\n";' one
rm -rf "${A:?}/current"
works 'first deploy over SSH' site.deploy "$(deploy main 20260101000001)"
contains 'the commit is reported' "$(gitas rev-parse HEAD)" "$out"
contains 'the build output is streamed' building "$(cat "$err")"
equals 'it is active' one "$(cat $A/current/public/version)"
equals 'the build had the environment' 'hi there/srv/sites/alpha/home' "$(cat $A/current/built)"
check 'no .git in the release' test ! -e $A/current/.git
check 'the key is not left in the site' bash -c '! grep -rlq "OPENSSH PRIVATE" /srv/sites/alpha'
as alpha sh -c "echo data > $A/current/storage/file"
hosts=/etc/bulwarkcp/ssh/hosts/alpha
equals 'the server key is remembered by root' 'root 600 git.bulwarkcp.test' "$(stat -c '%U %a' $hosts) $(cut -d' ' -f1 $hosts | sort -u)"
cp $hosts /root/hosts.saved
sed 's/^github.com/git.bulwarkcp.test/;/^git\.bulwarkcp/!d' /etc/bulwarkcp/ssh/known_hosts >$hosts
refused 'a server with another key' failed site.deploy "$(deploy main 20260101000002)"
mv /root/hosts.saved $hosts
refused 'a Git server on this machine' invalid site.deploy "$(deploy main 20260101000002 | sed 's/git\.bulwarkcp/private.bulwarkcp/')"
contains 'the reason is clear' 'private networks are not supported' "$(cat "$err")"

echo '# the site attacks its own deploy'
hostile_git() { # what a site can prepare: git would run this if it worked in the site's folder
    as alpha sh -c "mkdir -p $1/hooks && printf '#!/bin/sh\ntouch $A/owned\n' | tee $1/hooks/post-checkout $1/hooks/reference-transaction $A/evil >/dev/null
        chmod +x $1/hooks/* $A/evil && printf '[core]\nrepositoryformatversion=0\nfsmonitor=$A/evil\nsshCommand=$A/evil\nhooksPath=$1/hooks\n' >$1/config"
}
hostile_git $A/releases/20260101000002/.git
hostile_git $A/.git
for home in home tmp; do as alpha cp $A/.git/config /srv/sites/alpha/$home/.gitconfig; done
sed -i 's/^ssh-/command="sleep 6; exec git-upload-pack repo" ssh-/' /home/git/.ssh/authorized_keys
agentcall site.deploy "$(deploy one 20260101000002)" >/root/deploy.out 2>&1 </dev/null &
running=$!
fetcher() { pgrep -f '^/usr/lib/bulwarkcp/bulwarkcp-agent deploy-fetch'; }
wait_for 5 fetcher
sleep 1
pid=$(fetcher | tail -1)
key_path=$(find "/proc/$pid/root/run/credentials" -name deploy_key 2>/dev/null)
check 'the key is in the running service' grep -q 'OPENSSH PRIVATE' "$key_path"
unit=$(basename "$(dirname "$key_path")")
check 'its user is not the site' test "$(stat -c %U "/proc/$pid")" != s_alpha
contains 'it cannot reach private networks' 127.0.0.0/8 "$(systemctl show -p IPAddressDeny "$unit")"
# shellcheck disable=SC2016
stolen=$(as alpha sh -c 'cat /run/credentials/*/* /etc/bulwarkcp/ssh/deploy/* /proc/*/root/run/credentials/*/* /proc/*/environ
    grep -rl "OPENSSH PRIVATE" /tmp /var/tmp /srv/sites/alpha /run' 2>/dev/null | tr -d '\0')
lacks 'the site finds no key' 'OPENSSH PRIVATE' "$stolen"
lacks 'and no service environment' deploy_key "$stolen"
check 'nor can it look into the service' bash -c "! setpriv --reuid s_alpha --regid s_alpha --clear-groups ls /proc/$pid/fd /run/credentials/$unit"
check 'the site can be asked for its key meanwhile' timeout 3 agentcall site.deploy_key '{"name":"alpha"}'
wait $running
check 'the deploy itself works' grep -q '"commit"' /root/deploy.out
check 'nothing of the site ran' test ! -e $A/owned
check 'the prepared folder is gone' test ! -e $A/releases/20260101000002/.git
check 'the service cleaned up' bash -c '! ls /var/tmp | grep -q fetch- && ! ls -d /var/tmp/systemd-private-*run-*'

echo '# waiting requests'
agentcall site.deploy "$(deploy one 20260101000003)" >/root/deploy.out 2>&1 </dev/null &
running=$!
wait_for 5 fetcher
waiting=()
for _ in $(seq 70); do
    timeout 2 agentcall site.ssh_keys '{"name":"alpha","keys":[]}' >/dev/null 2>&1 </dev/null &
    waiting+=($!)
done
wait "${waiting[@]}"
check 'clients that left give their places back' timeout 2 agentcall file.list '{"site":"beta","path":"."}'
check 'while the deploy still runs' kill -0 $running
wait $running
check 'and it finishes' grep -q '"commit"' /root/deploy.out
sed -i 's/^command="[^"]*" //' /home/git/.ssh/authorized_keys
rm -rf "${A:?}/.git" "${A:?}/evil" /root/deploy.out
works 'back to the first release' site.rollback '{"name":"alpha","release":"20260101000002"}'
rm -rf "${A:?}/releases/20260101000003" "${A:?}/releases/20260101000001"

commit 'exit(1);' broken
refused 'a failed build' failed site.deploy "$(deploy main 20260101000012)"
equals 'leaves the active release alone' one "$(cat $A/current/public/version)"
check 'and removes the new one' test ! -e $A/releases/20260101000012
commit 'echo 1;' three
works 'deploy a tag' site.deploy "$(deploy three 20260101000013)"
equals 'shared data stays' data "$(cat $A/current/storage/file)"
works 'deploy a commit id' site.deploy "$(deploy "$(gitas rev-parse one)" 20260101000014)"
works 'releases' site.releases '{"name":"alpha"}'
equals 'old ones are removed' '{"releases":["20260101000014","20260101000013"],"current":"20260101000014"}' "$out"
works 'rollback' site.rollback '{"name":"alpha","release":"20260101000013"}'
equals 'the older one is active' three "$(cat $A/current/public/version)"
refused 'rollback to nothing' not_found site.rollback '{"name":"alpha","release":"20260101000001"}'
refused 'the same release twice' conflict site.deploy "$(deploy three 20260101000013)"
equals 'still active' three "$(cat $A/current/public/version)"
refused 'an unknown branch' failed site.deploy "$(deploy nosuch 20260101000015)"
refused 'a key the server does not know' failed site.deploy "$(deploy main 20260101000016 | sed 's/alpha/beta/')"

commit 'sleep(300);' slow
timeout 8 agentcall site.deploy "$(deploy main 20260101000017)" >/dev/null 2>&1 </dev/null
check 'a canceled deploy stops its processes' wait_for 20 bash -c '! pgrep -u s_alpha -f artisan'
check 'and removes its release' wait_for 20 test ! -e $A/releases/20260101000017
works 'the site is not blocked afterwards' site.rollback '{"name":"alpha","release":"20260101000014"}'
works 'deploy over HTTPS' site.deploy '{"name":"beta","repository":"https://github.com/octocat/Hello-World.git","ref":"master","release":"20260101000001","keep":1}'

echo '# deploy into a running site'
check 'setup' /usr/lib/bulwarkcp/bulwarkcp-agent setup
site() { # kind, docroot, command, port
    printf '{"site":{"name":"gamma","kind":"%s","domains":["gamma.example.com"],"docroot":"%s","command":%s,"port":%s,' "$1" "$2" "$3" "$4"
    printf '"php":{"memory_mb":64,"upload_mb":8,"max_execution_s":30,"max_children":2,"display_errors":false},"front_controller":false,'
    printf '"limits":{"memory_mb":256,"cpu_percent":100,"tasks":64},"https_redirect":false,"hsts":false,"maintenance":false,"suspended":false,'
    printf '"lock_code":false,"rate_limit_rps":0,"hotlink_protection":false,"memcached_mb":0,"redis_mb":0}}'
}
page() { curl -s -m 5 -H 'Host: gamma.example.com' http://127.0.0.1/version; }
gamma() { printf '{"name":"gamma","repository":"git@git.bulwarkcp.test:repo","ref":"%s","release":"%s","keep":1}' "$1" "$2"; }
works 'a static site' site.apply "$(site static current/public '[]' 0)"
works 'its deploy key' site.deploy_key '{"name":"gamma"}'
sed 's/.*"public_key":"\([^"]*\)".*/\1/' <<<"$out" >>/home/git/.ssh/authorized_keys
works 'the first deploy' site.deploy "$(gamma one 20260101000001)"
equals 'nginx serves it' one "$(page)"
works 'the next deploy' site.deploy "$(gamma three 20260101000002)"
equals 'nginx serves the new release' three "$(page)"
works 'clone over it' site.clone_files '{"from":"gamma","to":"alpha"}'
works 'and back' site.clone_files '{"from":"alpha","to":"gamma"}'
equals 'nginx reads the cloned files' three "$(page)"
works 'an app' site.apply "$(site app current '["php","-S","127.0.0.1:3999","-t","public"]' 3999)"
wait_for 10 bash -c 'curl -sf http://127.0.0.1:3999/version'
equals 'it answers' three "$(page)"
gitas rm -rqf public && gitas commit -qm 'no public folder' && gitas tag dead
refused 'a release that does not start' failed site.deploy "$(gamma dead 20260101000003)"
equals 'the previous one runs again' three "$(page)"
works 'releases of the app' site.releases '{"name":"gamma"}'
equals 'only the working one is left' '{"releases":["20260101000002"],"current":"20260101000002"}' "$out"

rm -rf "${A:?}/releases" "${A:?}/shared" "${A:?}/current"
as alpha ln -s /srv/sites/beta/app $A/releases
refused 'releases linked to another site' denied site.releases '{"name":"alpha"}'
refused 'deploy into it' denied site.deploy "$(deploy main 20260101000018)"
check 'nothing arrived there' test ! -e $B/20260101000008

echo
if ((failures)); then
    echo "$failures failed"
    exit 1
fi
echo 'All passed.'
