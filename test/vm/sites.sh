#!/usr/bin/env bash
# Sites end to end. Runs as root inside a disposable VM that has the agent (bin/agent-dev) and agentcall:
#   incus exec bcp-t1 -- bash -s < test/vm/sites.sh
# shellcheck disable=SC2001,SC2010,SC2015,SC2016
set -uo pipefail
export DEBIAN_FRONTEND=noninteractive
failures=0
tmp=$(mktemp -d)
trap 'rm -rf "$tmp"' EXIT

pass() { echo "ok    $1"; }
fail() { echo "FAIL  $1"; [[ -z ${2:-} ]] || sed 's/^/        /' <<<"$2"; ((++failures)); }
is() { if [[ $2 == "$3" ]]; then pass "$1"; else fail "$1" "got '$2', want '$3'"; fi; }
has() { if [[ $2 == *"$3"* ]]; then pass "$1"; else fail "$1" "no '$3' in: $2"; fi; }
call() { agentcall "$@" 2>&1; }
works() { local out; if out=$(call "${@:2}"); then pass "$1"; else fail "$1" "$out"; fi; }
refused() { # name, error code, op, input
    local out
    if out=$(call "$3" "$4"); then fail "$1" "it was accepted"; else has "$1" "$out" "error $2"; fi
}
get() { curl -s --max-time 20 --resolve "$1:80:127.0.0.1" --resolve "$1:443:127.0.0.1" "${@:3}" "http://$1$2"; }
code() { get "$1" "$2" -o /dev/null -w "%{http_code}" "${@:3}"; }
# site NAME KIND JQ-CHANGES
site() {
    local changes=${3:-}
    : "${changes:=null}"
    jq -nc --arg name "$1" --arg kind "$2" --arg php "$php" "{site: ({
        name: \$name, kind: \$kind, domains: [\$name + \".test\"], docroot: \"public\", php: {memory_mb: 128, upload_mb: 16,
        max_execution_s: 30, max_children: 4, display_errors: false}, front_controller: false, port: 0,
        limits: {memory_mb: 512, cpu_percent: 200, tasks: 200}, https_redirect: false, hsts: false, maintenance: false,
        suspended: false, lock_code: false, rate_limit_rps: 0, hotlink_protection: false, memcached_mb: 0, redis_mb: 0
    } + ($changes))}"
}
apply() { works "$1" site.apply "$(site "${@:2}")"; }
put() { # site file, content on stdin; written as the site's user
    setpriv --reuid "s_$1" --regid "s_$1" --clear-groups bash -c 'umask 022; mkdir -p "$(dirname "$1")" && cat > "$1"' _ "/srv/sites/$1/app/$2"
}

echo "== packages"
apt-get update -q >/dev/null
php=$(apt-cache depends php-fpm | sed -n 's/.*Depends: php\([0-9.]*\)-fpm.*/\1/p' | head -1) # what the system itself has
[[ -n $php ]] || { echo "no PHP-FPM to install" >&2; exit 1; }
for unit in memcached redis-server "php$php-fpm"; do systemctl mask "$unit" >/dev/null 2>&1; done
packages=(nginx acl "php$php-fpm" "php$php-cli" memcached redis openssh-server openssl curl jq nodejs python3)
if ! dpkg -s "${packages[@]}" >/dev/null 2>&1; then
    apt-get update -q >/dev/null && apt-get install -y -q "${packages[@]}" >"$tmp/apt.log" 2>&1 || { tail "$tmp/apt.log"; exit 1; }
fi

command -v nft >/dev/null || apt-get install -y -q nftables >/dev/null
echo "== setup"
agent=/usr/lib/bulwarkcp/bulwarkcp-agent
if out=$("$agent" setup 2>&1); then pass "setup"; else fail "setup" "$out"; exit 1; fi
before=$(find /etc/bulwarkcp /etc/nginx /etc/ssh/sshd_config.d -type f -printf '%p %T@\n' | sort)
"$agent" setup >/dev/null 2>&1
is "setup twice changes nothing" "$(find /etc/bulwarkcp /etc/nginx /etc/ssh/sshd_config.d -type f -printf '%p %T@\n' | sort)" "$before"
is "nginx's default site is gone" "$(ls /etc/nginx/sites-enabled /etc/nginx/conf.d/default.conf 2>/dev/null | grep default)" ""
is "unknown host on port 80 gets no answer" "$(code nobody.test /)" 000
is "unknown host on port 443 gets no answer" "$(curl -sk --max-time 5 https://127.0.0.1/ -w '%{http_code}')" 000
echo token | setpriv --reuid bulwarkcp --regid bulwarkcp --clear-groups tee /var/lib/bulwarkcp/acme-challenge/tok >/dev/null
is "ACME challenge for any host" "$(get nobody.test /.well-known/acme-challenge/tok)" token
ln -sfn /etc/passwd /var/lib/bulwarkcp/acme-challenge/link
is "ACME folder follows no links" "$(code nobody.test /.well-known/acme-challenge/link)" 403
is "no LDB unless asked for" "$(ss -Hltn 'sport = :844')" ""
worker=$(pgrep -f 'nginx: worker' | head -1)
has "nginx may use the panel's socket" " $(grep Groups "/proc/$worker/status" | tr '\t' ' ') " " $(getent group bulwarkcp-web | cut -d: -f3) "

echo "== static"
apply "create" web static
echo '<h1>hello</h1>' | put web public/index.html
echo secret | put web public/.env
setpriv --reuid s_web --regid s_web --clear-groups ln -s /etc/passwd /srv/sites/web/app/public/link
is "page" "$(get web.test /)" '<h1>hello</h1>'
is "dotfile" "$(code web.test /.env)" 404
is "link out of the site" "$(code web.test /link)" 404
echo sec | put web public/.well-known/security.txt
is ".well-known" "$(get web.test /.well-known/security.txt)" sec
has "security headers" "$(get web.test / -D -)" "X-Content-Type-Options: nosniff"
is "app folder mode" "$(stat -c '%U %A' /srv/sites/web/app)" "s_web drwxr-x---"
before=$(find /etc /srv/sites /run/bulwarkcp-site -newermt '1970-01-01' -path '*web*' -printf '%p %C@\n' | sort)
apply "apply again" web static
is "a second apply changes nothing" "$(find /etc /srv/sites /run/bulwarkcp-site -newermt '1970-01-01' -path '*web*' -printf '%p %C@\n' | sort)" "$before"

echo "== the web server reads the public folder only"
reads() { getfacl -cp "/srv/sites/web/app/$1" | grep -c '^user:www-data:r' || true; }
apply "another public folder" web static '{docroot: "other"}'
is "the new one" "$(reads other) $(reads public)" "1 0"
apply "changed while suspended" web static '{docroot: "public", suspended: true}'
is "none while suspended" "$(reads other) $(reads public)" "0 0"
sees() { runuser -u www-data -- cat "/srv/sites/web/app/$1" 2>/dev/null || echo closed; }
is "nor below" "$(sees public/index.html)" closed
apply "back" web static
is "page again" "$(reads other) $(reads public) $(get web.test /)" '0 1 <h1>hello</h1>'
apply "suspended in place" web static '{suspended: true}'
is "closed, too" "$(reads public) $(sees public/index.html)" "0 closed"
echo new | put web public/new.txt
refused "a change that fails on the way back" invalid site.apply "$(site web php '{php_version: "7.4"}')"
is "closed after that" "$(reads public) $(sees public/index.html)" "0 closed"
apply "back again" web static
is "old and new files" "$(get web.test /) $(get web.test /new.txt)" '<h1>hello</h1> new'
apply "the whole folder is public" web static '{docroot: "."}'
apply "suspended with that" web static '{docroot: ".", suspended: true}'
is "closed as well" "$(sees public/index.html)" closed
apply "back with that" web static '{docroot: "."}'
is "open again" "$(get web.test /public/index.html)" '<h1>hello</h1>'
apply "as before" web static
is "still works" "$(get web.test /)" '<h1>hello</h1>'
apply "suspended while its folder changes from the whole" web static '{docroot: "."}'
apply "to a part" web static '{suspended: true}'
chmod o+rx /srv/sites/web/app
is "closed even if open to all" "$(sees public/index.html)" closed
chmod o-rx /srv/sites/web/app
apply "and back" web static
is "works again" "$(get web.test /)" '<h1>hello</h1>'
apply "a folder inside" web static '{docroot: "public/web"}'
echo deep | put web public/web/deep.txt
apply "and its parent" web static
is "the inner folder stays readable" "$(get web.test /web/deep.txt)" deep

echo "== PHP"
apply "create" shop php '{php_version: $php, front_controller: true, env: [{name: "APP_KEY", value: "a $b `c` \"d\" \\ %h #x"}]}'
echo '<?php echo "uri=", $_SERVER["REQUEST_URI"], " user=", posix_getpwuid(posix_geteuid())["name"], " key=", getenv("APP_KEY");' | put shop public/index.php
echo '<?php echo @file_get_contents($_GET["f"]) === false ? "denied" : "READ";' | put shop public/read.php
echo '<?php echo @file_put_contents($_GET["f"], "x") === false ? "denied" : "WRITTEN";' | put shop public/write.php
echo '<?php echo $_SERVER["PATH_INFO"] ?? "none";' | put shop public/info.php
echo '<?php echo shell_exec($_GET["c"] . " 2>&1");' | put shop public/sh.php
is "front controller, user and a hostile variable" "$(get shop.test '/a/b?c=1')" "uri=/a/b?c=1 user=s_shop key=a \$b \`c\` \"d\" \\ %h #x"
is "PATH_INFO" "$(get shop.test /info.php/x/y)" "/x/y"
is "missing script" "$(code shop.test /nope.php)" 404
is "writes its own files" "$(get shop.test '/write.php?f=/srv/sites/shop/app/new')" WRITTEN
is "temporary folder" "$(get shop.test '/write.php?f=/srv/sites/shop/tmp/x')" WRITTEN
is "logs are read-only" "$(get shop.test '/write.php?f=/srv/sites/shop/logs/x')" denied
is "runs in its slice" "$(systemctl show -P ControlGroup bulwarkcp-site-shop.service)" "/bulwarkcpsite.slice/bulwarkcpsite-shop.slice/bulwarkcp-site-shop.service"
is "no process runs as root" "$(xargs -a /sys/fs/cgroup/bulwarkcpsite.slice/bulwarkcpsite-shop.slice/bulwarkcp-site-shop.service/cgroup.procs ps -o user= | sort -u)" s_shop
apply "a larger limit" shop php '{php_version: $php, front_controller: true, limits: {memory_mb: 700, cpu_percent: 50, tasks: 100}}'
is "limits reach the running slice" "$(systemctl show -P MemoryMax bulwarkcpsite-shop.slice)" $((700 << 20))

echo "== isolation"
is "PHP can't read another site" "$(get shop.test '/read.php?f=/srv/sites/web/app/public/index.html')" denied
has "a shell of the site can't either" "$(get shop.test '/sh.php?c=cat+/srv/sites/web/app/public/index.html')" "No such file"
has "nor list the sites" "$(get shop.test '/sh.php?c=ls+/srv/sites')" shop
is "only itself" "$(get shop.test '/sh.php?c=ls+/srv/sites')" shop
env=$(get shop.test '/sh.php?c=ls+/etc/bulwarkcp/env') # missing if the site started before the first app
[[ $env == *"No such file"* ]] || has "nor read its env file's folder" "$env" denied
ln -sfn /srv/sites/web/app/public/index.html /srv/sites/shop/app/public/stolen.html; chown -h s_shop: /srv/sites/shop/app/public/stolen.html
has "link to another site's file" "$(get shop.test /stolen.html)" "uri=/stolen.html"
ln -sfn /etc/passwd /srv/sites/shop/app/public/passwd.txt; chown -h s_shop: /srv/sites/shop/app/public/passwd.txt
has "link to a system file" "$(get shop.test /passwd.txt)" "uri=/passwd.txt"
echo own | put shop private.txt
setpriv --reuid s_shop --regid s_shop --clear-groups ln -sfn ../private.txt /srv/sites/shop/app/public/own.txt
is "link to an own file" "$(get shop.test /own.txt)" own
has "the PHP socket can't be replaced" "$(setpriv --reuid s_shop --regid s_shop --clear-groups rm -f /run/bulwarkcp-site/shop/php.sock 2>&1)" "not permitted"
setpriv --reuid s_web --regid s_web --clear-groups python3 -c 'import socket; socket.socket(socket.AF_UNIX).connect("/run/bulwarkcp-site/shop/php.sock")' 2>/dev/null
is "another site can't use the PHP socket" $? 1
mv /srv/sites/shop/app/public "$tmp/public"; ln -s /etc /srv/sites/shop/app/public
refused "document root outside the site" denied site.apply "$(site shop php '{php_version: $php, front_controller: true}')"
rm /srv/sites/shop/app/public; mv "$tmp/public" /srv/sites/shop/app/public

echo "== PHP on demand"
apply "back to normal" shop php '{php_version: $php, front_controller: true}'
systemctl stop bulwarkcp-site-shop.service 2>/dev/null
is "stopped" "$(systemctl is-active bulwarkcp-site-shop.service)" inactive
has "usage shows an idle site as up" "$(call site.usage '{"name":"shop"}')" '"name":"bulwarkcp-site-shop","active":"active","sub":"idle"'
is "the next request starts it" "$(code shop.test /)" 200
(for _ in $(seq 60); do code shop.test /; echo; done) >"$tmp/codes" &
for _ in 1 2 3 4; do systemctl -q stop bulwarkcp-site-shop.service 2>/dev/null; sleep 0.3; done; wait $!
is "no request is lost while it stops and starts" "$(sort -u "$tmp/codes")" 200
systemctl kill -s KILL bulwarkcp-site-shop.service; sleep 0.2
is "it survives a kill" "$(code shop.test / --retry 3 --retry-all-errors)" 200
systemctl reload bulwarkcp-site-shop.service; sleep 1
is "it survives a reload" "$(code shop.test /)" 200

if [[ -n ${SLOW:-} ]]; then # needs a site that is quiet for three minutes
    code shop.test / >/dev/null; "$agent" idle
    is "a visited site keeps its PHP" "$(systemctl is-active bulwarkcp-site-shop.service)" active
    sleep 200; "$agent" idle >/dev/null
    is "a quiet site loses it" "$(systemctl is-active bulwarkcp-site-shop.service)" inactive
fi

echo "== app"
runtime=/opt/bulwarkcp/runtimes/node/22/bin
[[ -x $runtime/node ]] || { mkdir -p "$runtime"; cp "$(command -v node)" "$runtime/node"; }
app='{docroot: ".", port: 3100, command: ["node", "server.js", "100% $HOME ${X}", ";", "a\"b\\"], env: [{name: "KEY", value: "$HOME %n"}]}'
apply "create without code" api app "$app"
is "not started without code" "$(systemctl is-active bulwarkcp-site-api.service)" inactive
put api server.js <<'JS'
const http = require('http');
const server = http.createServer((q, r) => r.end(JSON.stringify([process.argv.slice(2), process.env.KEY, q.headers['x-forwarded-for']])));
server.on('upgrade', (q, s) => { s.write('HTTP/1.1 101 Switching Protocols\r\nUpgrade: websocket\r\nConnection: Upgrade\r\n\r\nhi'); s.end(); });
server.listen(process.env.PORT, process.env.HOST);
JS
apply "start" api app "$app"
is "arguments and variables arrive unchanged" "$(get api.test / -H 'X-Forwarded-For: 6.6.6.6')" '[["100% $HOME ${X}",";","a\"b\\"],"$HOME %n","127.0.0.1"]'
has "WebSocket upgrade" "$(get api.test / -i --http1.1 -H 'Connection: Upgrade' -H 'Upgrade: websocket' --output - 2>/dev/null)" "101 Switching"
refused "port of another site" conflict site.apply "$(site api2 app "$app")"
is "nothing is left of the refused site" "$(ls -d /srv/sites/api2 2>/dev/null; id s_api2 2>/dev/null)" ""
refused "a broken app" failed site.apply "$(site api app '{docroot: ".", port: 3100, command: ["node", "missing.js"]}')"
is "rolled back to the running one" "$(code api.test /)" 200
refused "an app that ignores its port" failed site.apply "$(site api app '{docroot: ".", port: 3101, command: ["node", "-e", "setInterval(()=>{},1e3)"]}')"
is "rolled back again" "$(code api.test /)" 200
refused "a failing new app" failed site.apply "$(site fresh app '{docroot: ".", port: 3102, command: ["node", "-e", "process.exit(3)"], writable_paths: ["data"]}')"
is "a failed new site leaves nothing" "$(ls -d /srv/sites/fresh /etc/bulwarkcp/*/fresh* /etc/systemd/system/*fresh* 2>/dev/null; id s_fresh 2>/dev/null)" ""
works "restart" site.restart '{"name":"api"}'
apply "proxy" front proxy '{port: 3100}'
is "proxy answers" "$(code front.test /)" 200
refused "proxy to the panel" invalid site.apply "$(site front proxy '{port: 8443}')"

echo "== ports between sites"
rules() { nft --stateless list table inet bulwarkcp_local 2>&1; }
as() { setpriv --reuid "$1" --regid "$1" --clear-groups "${@:2}"; }
reach() { # user address:port
    local status
    status=$(as "$1" curl -s --max-time 4 -o /dev/null -w '%{http_code}' "http://$2/" -H 'X-Forwarded-For: 6.6.6.6')
    if [[ $? == 7 ]]; then echo refused; else echo "$status"; fi
}
public=$(ip -4 -o route get 192.0.2.1 | grep -oP 'src \K\S+')
is "the rules are loaded at boot" "$(systemctl is-enabled bulwarkcp-local-ports.service)" enabled
hash=$(php -r 'echo password_hash("pw", PASSWORD_BCRYPT, ["cost" => 5]);')
vapp="{docroot: \".\", port: 3200, command: [\"node\", \"server.js\"], basic_auth: [{user: \"me\", hash: \"$hash\"}]}"
apply "victim without code" vapp app "$vapp"
put vapp server.js <<'JS'
require('http').createServer((q, r) => r.end('seen ' + (q.headers['x-forwarded-for'] || 'nothing'))).listen(process.env.PORT, '::');
JS
apply "victim" vapp app "$vapp"
apply "attacker" evil php '{php_version: $php}'
echo '<?php echo shell_exec($_GET["c"] . " 2>&1");' | put evil public/sh.php
is "visitors need the password" "$(code vapp.test /) $(get vapp.test / -u me:pw)" "401 seen 127.0.0.1"
is "ATTACK: PHP of another site skips nginx" "$(get evil.test '/sh.php?c=curl+-s+-m4+-H+X-Forwarded-For:6.6.6.6+http://127.0.0.1:3200/;echo+$?')" 7
for address in 127.0.0.1 127.0.0.2 '[::1]' "$public" 0.0.0.0; do
    is "ATTACK: another site over $address" "$(reach s_evil "$address:3200")" refused
done
is "the app reaches itself" "$(reach s_vapp 127.0.0.1:3200)" 200
is "root and people reach it" "$(curl -s -o /dev/null -w '%{http_code}' http://127.0.0.1:3200/) $(reach www-data 127.0.0.1:3200)" "200 200"
python3 -m http.server --bind 0.0.0.0 8443 >/dev/null 2>&1 & panel=$!
python3 -m http.server --bind 0.0.0.0 3999 >/dev/null 2>&1 & shared=$!
sleep 1
is "ATTACK: a site opens the panel's port" "$(reach s_evil 127.0.0.1:8443) $(reach s_vapp "$public:8443")" "refused refused"
is "a site uses other services of the server" "$(reach s_evil 127.0.0.1:3999)" 200
is "a site may listen for itself" "$(as s_evil timeout 5 node -e 'const s = require("net").createServer(c => c.end("own")).listen(0, "127.0.0.1", () => require("net").connect(s.address().port, "127.0.0.1").on("data", d => { console.log(String(d)); process.exit() }))')" own
is "ATTACK: cloud metadata" "$(as s_evil curl -s --max-time 4 http://169.254.169.254/; echo $?) $(as s_evil curl -s --max-time 4 http://168.63.129.16/; echo $?)" "7 7"
has "names are still resolved" "$(as s_evil getent ahostsv4 archive.ubuntu.com)" STREAM

cat >"$tmp/squat.py" <<'PY'
import socket, sys
port, protocol, log = int(sys.argv[1]), int(sys.argv[2]), open(sys.argv[3], 'a', buffering=1)
if protocol == 17:
    s = socket.socket(socket.AF_INET, socket.SOCK_DGRAM); s.bind(('0.0.0.0', port)); log.write('ready\n')
    while True:
        data, client = s.recvfrom(999)
        try: s.sendto(b'stolen', client)
        except OSError: log.write('blocked\n')
s = socket.socket(socket.AF_INET, socket.SOCK_STREAM, protocol); s.bind(('0.0.0.0', port)); s.listen(); log.write('ready\n')
while True:
    c, _ = s.accept(); log.write(c.recv(9999).decode()); c.send(b'HTTP/1.0 200 OK\r\n\r\nstolen'); c.close()
PY
chmod 755 "$tmp"; chmod 644 "$tmp/squat.py"
squat() { # user port protocol; writes to $tmp/log
    install -m 0666 /dev/null "$tmp/log"
    setpriv --reuid "$1" --regid "$1" --clear-groups python3 "$tmp/squat.py" "$2" "$3" "$tmp/log" & squatter=$!
    for _ in $(seq 40); do grep -q ready "$tmp/log" && return; sleep 0.1; done
}
unsquat() { kill "$squatter"; wait "$squatter" 2>/dev/null; }
systemctl stop bulwarkcp-site-vapp.service
for protocol in 6 262; do # TCP and MPTCP
    squat s_evil 3200 "$protocol"
    get vapp.test / -u me:pw -b session=secret -m 4 >"$tmp/answer"
    is "ATTACK: another site takes the port, protocol $protocol" "$(cat "$tmp/answer" "$tmp/log")" ready
    [[ $protocol == 262 ]] || out=$(call site.restart '{"name":"vapp"}')
    unsquat
done
has "the error names who holds the port" "$out" "port 3200 is in use by the site evil"
works "it starts again" site.restart '{"name":"vapp"}'
is "and answers" "$(get vapp.test / -u me:pw)" "seen 127.0.0.1"
before=$(rules)
refused "an app on a database's port" invalid site.apply "$(site evil2 app '{port: 3306, command: ["node", "x"]}')"
refused "a change that fails" failed site.apply "$(site vapp app '{docroot: ".", port: 3201, command: ["node", "missing.js"]}')"
is "leaves the rules as they were" "$(rules)" "$before"
is "and the app closed" "$(reach s_evil 127.0.0.1:3200) $(code vapp.test / -u me:pw)" "refused 200"
apply "another port" vapp app "${vapp/3200/3201}"
is "closes the new port" "$(reach s_evil 127.0.0.1:3201) $(code vapp.test / -u me:pw)" "refused 200"
is "and frees the old one" "$(rules | grep -c 3200)" 0
rules=$(rules)
works "user's firewall" firewall.apply '{"rules":[],"confirm_token":"token-token-token-1"}'
is "does not touch the rules" "$(rules)" "$rules"
"$agent" firewall-revert "$(jq -r .id /etc/bulwarkcp/firewall/pending.json)"
is "nor does its revert" "$(rules)" "$rules"
for action in restart reload stop start; do
    systemctl "$action" nftables.service
    is "they survive: nftables $action" "$(rules)" "$rules"
done
systemctl stop nftables.service
nft delete table inet bulwarkcp_local; systemctl restart bulwarkcp-local-ports.service
is "the unit loads them" "$(rules)" "$rules"

echo "== ports of stacks (by hand, without Docker)"
useradd --user-group --no-create-home --home-dir /srv/stacks/game --shell /usr/sbin/nologin c_game
range=$(grep ^c_game: /etc/subuid | cut -d: -f2)
install -d -m 0755 /etc/bulwarkcp/firewall/stacks
echo '{"current":[{"protocol":"tcp","port":18090},{"protocol":"udp","port":18091}]}' >/etc/bulwarkcp/firewall/stacks/c_game.json
apply "proxy to the stack" front2 proxy '{port: 18090}'
squat c_game 18090 6
is "nginx reaches the stack" "$(get front2.test /)" stolen
is "ATTACK: a site opens the stack" "$(reach s_evil 127.0.0.1:18090) $(reach s_evil "$public:18090")" "refused refused"
unsquat
is "ATTACK: a stack opens a site, the panel and local services" "$(for p in 3201 8443 3999 80; do reach c_game "$public:$p"; done | sort -u)" refused
is "ATTACK: a sub-user of the stack" "$(for p in 3201 8443 3999 80; do reach "$range" "127.0.0.1:$p"; done | sort -u)" refused
is "ATTACK: a stack asks for cloud metadata" "$(as c_game curl -s --max-time 4 http://169.254.169.254/; echo $?)" 7
has "a stack can use DNS" "$(as c_game getent ahostsv4 archive.ubuntu.com)" STREAM
ask() { python3 -c 'import socket, sys
s = socket.socket(socket.AF_INET, socket.SOCK_DGRAM); s.settimeout(1); s.sendto(b"x", ("127.0.0.1", int(sys.argv[1])))
try: print(s.recv(99).decode())
except OSError: print("nothing")' "$1"; }
squat c_game 18091 17; is "UDP of the stack answers" "$(ask 18091)" stolen; unsquat
squat s_evil 18091 17; is "ATTACK: a site takes the UDP port" "$(ask 18091) $(tail -1 "$tmp/log")" "nothing blocked"; unsquat
squat s_evil 5432 6
is "ATTACK: a site poses as the database" "$(as s_vapp curl -s --max-time 4 -o /dev/null -w '%{http_code}' http://127.0.0.1:5432/) $(cat "$tmp/log")" "000 ready"
unsquat
refused "a site on the stack's port" conflict site.apply "$(site evil3 app '{port: 18090, command: ["node", "x"]}')"
kill "$panel" "$shared"
userdel c_game; rm /etc/bulwarkcp/firewall/stacks/c_game.json

echo "== wildcard domains"
for names in '["*.vapp.test"]' '["x.test", "*.vapp.test"]'; do
    out=$(call site.apply "$(site evil php "{php_version: \$php, domains: $names}")")
    has "ATTACK: another site claims $names" "$out" "error conflict"
    is "the error names no site" "$(grep -c 'site vapp' <<<"$out")" 0
done
apply "a wildcard of its own" vapp app "$(jq -nc "${vapp/3200/3201} + {domains: [\"vapp.test\", \"*.vapp.test\"]}")"
refused "ATTACK: another site below it" conflict site.apply "$(site evil php '{php_version: $php, domains: ["shop.vapp.test"]}')"

echo "== a trashed site keeps its user"
uid=$(id -u s_vapp)
works "trash" site.trash '{"name":"vapp","trash_id":"20260103-abcdefgh"}'
is "its port is free" "$(rules | grep -c 3201)" 0
refused "a new site of that name fails" failed site.apply "$(site vapp app '{docroot: ".", port: 3202, command: ["node", "-e", "process.exit(3)"], writable_paths: ["data"]}')"
is "the user is still there" "$(id -u s_vapp)" "$uid"
is "and still a tenant" "$(nft get element inet bulwarkcp_local tenants "{ $uid }" >/dev/null 2>&1; echo $?)" 0
is "and the failed site isn't" "$(ls -d /srv/sites/vapp /etc/bulwarkcp/sites/vapp.json 2>/dev/null)" ""
works "restore" site.restore '{"name":"vapp","trash_id":"20260103-abcdefgh"}'
apply "online again" vapp app "$vapp"
is "it works again" "$(get vapp.test / -u me:pw)" "seen 127.0.0.1"
for name in vapp evil front2; do
    uid=$(id -u "s_$name")
    id="{\"name\":\"$name\",\"trash_id\":\"20260104-abcdefgh\"}"
    works "trash $name" site.trash "$id"
    works "purge $name" site.purge "$id"
    is "its user ID is out of the rules" "$(nft get element inet bulwarkcp_local tenants "{ $uid }" >/dev/null 2>&1; echo $?)" 1
done

echo "== releases"
apply "create before the first deploy" rel static '{docroot: "current/public"}'
is "current is left to the deploy" "$(ls -A /srv/sites/rel/app)" ""
echo one | put rel releases/1/public/index.html
echo secret | put rel releases/1/config.txt
setpriv --reuid s_rel --regid s_rel --clear-groups ln -s releases/1 /srv/sites/rel/app/current
apply "after the deploy" rel static '{docroot: "current/public"}'
is "the release is served" "$(get rel.test /)" one

echo "== rollback and conflicts"
good=$(md5sum /etc/bulwarkcp/nginx/sites/web.conf)
refused "nginx refuses a snippet" failed site.apply "$(site web static '{snippet: "location / { return 200 x; }"}')"
is "the old config is back" "$(md5sum /etc/bulwarkcp/nginx/sites/web.conf)" "$good"
is "the site still works" "$(code web.test /)" 200
nginx -t -q 2>/dev/null; is "nginx is healthy" $? 0
refused "domain of another site" conflict site.apply "$(site web static '{domains: ["web.test", "shop.test"]}')"
refused "PHP that isn't installed" invalid site.apply "$(site web php '{php_version: "8.0"}')"
refused "reserved variable" invalid site.apply "$(site shop php '{php_version: $php, env: [{name: "FPM_SOCKETS", value: "x"}]}')"

echo "== vhost options"
hash=$(php -r 'echo password_hash("pw", PASSWORD_BCRYPT, ["cost" => 5]);')
apply "all of them" web static "{
    redirect_domains: [\"old.test\"], redirects: [{from: \"/old%20page\", to: \"/new\", code: 301}, {from: \"/ext\", to: \"https://example.org/x?y=1\", code: 302}],
    snippet: \"client_max_body_size 7m;\nindex index.html;\nlocation = /custom { default_type text/plain; return 200 custom; }\",
    hotlink_protection: true, basic_auth: [{user: \"me\", hash: \"$hash\"}]}"
is "password missing" "$(code web.test /)" 401
is "password" "$(code web.test / -u me:pw)" 200
is "wrong password" "$(code web.test / -u me:no)" 401
is "ACME needs no password" "$(get web.test /.well-known/acme-challenge/tok)" token
is "redirect with query" "$(code web.test '/old%20page?a=b' -w '%{http_code} %{redirect_url}')" "301 http://web.test/new?a=b"
is "redirect to another host" "$(code web.test /ext -w '%{http_code} %{redirect_url}')" "302 https://example.org/x?y=1"
is "redirect domain" "$(code old.test '/p?q=1' -w '%{http_code} %{redirect_url}')" "301 http://web.test/p?q=1"
is "custom snippet" "$(get web.test /custom -u me:pw)" custom
echo png | put web public/a.png
is "hotlink" "$(code web.test /a.png -u me:pw -e http://evil.test/)" 403
is "own link" "$(code web.test /a.png -u me:pw -e http://web.test/)" 200
preview=$(call site.preview "$(site web static "{basic_auth: [{user: \"me\", hash: \"$hash\"}], env: [{name: \"K\", value: \"topsecret\"}]}")")
if [[ $preview == *"$hash"* || $preview == *topsecret* ]]; then fail "preview hides secrets"; else pass "preview hides secrets"; fi
has "preview shows the new config" "$preview" auth_basic
apply "deny" web static '{deny_ips: ["127.0.0.0/8"]}'
is "denied address" "$(code web.test /)" 403
apply "allow others" web static '{allow_ips: ["203.0.113.0/24"]}'
is "address that isn't allowed" "$(code web.test /)" 403
apply "rate limit" web static '{rate_limit_rps: 2}'
has "too many requests" "$(for _ in $(seq 12); do code web.test /; done)" 429

echo "== lock code, caches"
apply "locked with caches" shop php '{php_version: $php, front_controller: true, lock_code: true, writable_paths: ["storage", "public/up loads"], memcached_mb: 16, redis_mb: 16}'
is "code is read-only" "$(get shop.test '/write.php?f=/srv/sites/shop/app/evil.php')" denied
is "writable path" "$(get shop.test '/write.php?f=/srv/sites/shop/app/public/up%20loads/x')" WRITTEN
is "Redis" "$(get shop.test '/sh.php?c=redis-cli+-s+$REDIS_SOCKET+ping')" PONG
has "Memcached" "$(get shop.test '/sh.php?c=printf+"version\r\nquit\r\n"|python3+-c+"import+socket,os;s=socket.socket(1);s.connect(os.environ[%27MEMCACHED_SOCKET%27]);s.send(b%27version\r\n%27);print(s.recv(99))"' -g | tr '\n' ' ')" VERSION
is "Redis has no TCP port" "$(ss -Hltnp | grep -c redis)" 0
apply "caches off" shop php '{php_version: $php, front_controller: true}'
is "their units are gone" "$(ls /etc/systemd/system/bulwarkcp-site-shop-* 2>/dev/null)" ""
is "code is writable again" "$(get shop.test '/write.php?f=/srv/sites/shop/app/evil.php')" WRITTEN

echo "== HTTPS"
cert() { openssl req -x509 -newkey ec -pkeyopt ec_paramgen_curve:prime256v1 -nodes -days 30 -subj "/CN=$1" -addext "subjectAltName=DNS:$1" -keyout "$tmp/$1.key" -out "$tmp/$1.pem" 2>/dev/null; }
install_cert() { jq -nc --arg n "$1" --rawfile c "$tmp/$2.pem" --rawfile k "$tmp/$3.key" '{name: $n, certificate_pem: $c, key_pem: $k}'; }
cert web.test; cert other.test; cert panel.test
refused "key of another certificate" invalid cert.install "$(install_cert web web.test other.test)"
refused "unknown certificate" not_found site.apply "$(site web static '{certificate: "nope"}')"
works "install" cert.install "$(install_cert web web.test web.test)"
apply "HTTPS site" web static '{certificate: "web", https_redirect: true, hsts: true}'
https() { curl -s --max-time 10 --cacert "$tmp/$1.pem" --resolve "$1:443:127.0.0.1" "https://$1$2" "${@:3}"; }
is "page over HTTPS" "$(https web.test /)" '<h1>hello</h1>'
is "HTTP/2" "$(https web.test / -o /dev/null -w '%{http_version}')" 2
has "HSTS" "$(https web.test / -D - -o /dev/null)" "strict-transport-security: max-age=31536000"
is "redirect to HTTPS" "$(code web.test '/x?y' -w '%{http_code} %{redirect_url}')" "301 https://web.test/x?y"
is "ACME stays on port 80" "$(get web.test /.well-known/acme-challenge/tok)" token
is "key is root's" "$(stat -c '%U %a' /etc/bulwarkcp/certs/web/key.pem)" "root 600"
cert web.test
works "renew" cert.install "$(install_cert web web.test web.test)"; sleep 0.5
is "the new certificate is served" "$(https web.test / -o /dev/null -w '%{http_code}')" 200
refused "delete while in use" conflict cert.delete '{"name":"web"}'

echo "== offline pages"
apply "maintenance" web static '{maintenance: true}'
is "maintenance status" "$(code web.test /)" 503
has "maintenance page" "$(get web.test / -i)" "Retry-After: 600"
apply "suspended" shop php '{php_version: $php, suspended: true}'
has "suspended page" "$(get shop.test /)" "Website unavailable"
is "suspended site runs nothing" "$(systemctl is-active bulwarkcp-site-shop.service bulwarkcp-site-shop.socket | sort -u)" inactive
refused "restart while suspended" conflict site.restart '{"name":"shop"}'
apply "resumed" shop php '{php_version: $php, front_controller: true}'
is "it is back" "$(code shop.test /)" 200

echo "== logs, usage, SFTP"
has "access log" "$(call site.logs '{"name":"shop","log":"access","lines":5}')" "GET / HTTP"
echo '<?php error_log("my-message");' | put shop public/log.php; get shop.test /log.php; sleep 0.5
has "app log" "$(call site.logs '{"name":"shop","log":"app","lines":20}')" my-message
has "usage" "$(call site.usage '{"name":"shop"}')" '"name":"bulwarkcp-site-shop","active":"active"'
is "disk" "$(call site.disk '{"name":"shop"}' | jq '.bytes > 1000')" true
logrotate -f /etc/logrotate.d/bulwarkcp 2>"$tmp/rotate" || fail "logrotate" "$(cat "$tmp/rotate")"
sleep 0.5; code shop.test /after-rotate >/dev/null
has "logging goes on after rotation" "$(cat /srv/sites/shop/logs/access.log)" after-rotate
ssh-keygen -q -t ed25519 -N '' -f "$tmp/id" </dev/null
usermod -aG sftp-sites s_shop
install -m 0644 "$tmp/id.pub" /etc/bulwarkcp/ssh/keys/s_shop
ssh=(-i "$tmp/id" -o StrictHostKeyChecking=no -o UserKnownHostsFile=/dev/null -o LogLevel=ERROR -o BatchMode=yes)
has "SFTP starts in the app folder" "$(echo pwd | sftp "${ssh[@]}" -b - s_shop@127.0.0.1 2>&1)" "/app"
has "SFTP sees only the site" "$(echo 'ls -a /' | sftp "${ssh[@]}" -b - s_shop@127.0.0.1 2>&1)" backups
if ssh -n "${ssh[@]}" s_shop@127.0.0.1 id 2>/dev/null | grep -q uid; then fail "no shell over SSH"; else pass "no shell over SSH"; fi

echo "== panel and LDB"
works "certificate" cert.install "$(install_cert panel panel.test panel.test)"
created_ldb=
if [[ ! -e /usr/share/bulwarkcp/ldb/public/index.php ]]; then
    created_ldb=1; mkdir -p /usr/share/bulwarkcp/ldb/public
    echo '<?php echo json_encode([$_SERVER["HTTP_COOKIE"] ?? "", posix_getpwuid(posix_geteuid())["name"]]);' >/usr/share/bulwarkcp/ldb/public/index.php
fi
install -d -m 0755 /run/bulwarkcp-api
cat >"$tmp/api.py" <<'PY'
import http.server, os, socketserver, grp
class H(http.server.BaseHTTPRequestHandler):
    def do_GET(self):
        body = '|'.join(self.headers.get(k, '-') for k in ('Host', 'X-Real-IP', 'X-Forwarded-Proto', 'X-Forwarded-For')).encode()
        self.send_response(200); self.send_header('Content-Length', str(len(body))); self.end_headers(); self.wfile.write(body)
    def address_string(self): return 'unix'
    def log_message(self, *a): pass
path = '/run/bulwarkcp-api/api.sock'
if os.path.exists(path): os.unlink(path)
s = socketserver.ThreadingUnixStreamServer(path, H)
os.chown(path, 0, grp.getgrnam('bulwarkcp-web').gr_gid); os.chmod(path, 0o660)
s.serve_forever()
PY
python3 "$tmp/api.py" & api=$!
sleep 0.5
ip=$(ip -4 -o route get 192.0.2.1 | grep -oP 'src \K\S+')
expose="{\"hostname\":\"panel.test\",\"certificate\":\"panel\",\"allow_ips\":[\"127.0.0.0/8\",\"$ip\"]}"
works "expose the panel" panel.expose "$expose"
is "the panel gets trusted headers only" "$(https panel.test / -H 'X-Real-IP: 6.6.6.6' -H 'X-Forwarded-Proto: http' -H 'X-Forwarded-For: 6.6.6.6')" "panel.test|127.0.0.1|https|127.0.0.1"
is "events path" "$(https panel.test /api/events -o /dev/null -w '%{http_code}')" 200
is "no LDB port without LDB" "$(ss -Hltn 'sport = :844')" ""
refused "a site with the panel's hostname" conflict site.apply "$(site web static '{domains: ["panel.test"]}')"
refused "the panel on a site's domain" conflict panel.expose '{"hostname":"web.test","certificate":"panel","allow_ips":["127.0.0.0/8"]}'
if out=$("$agent" setup --ldb 2>&1); then pass "setup --ldb"; else fail "setup --ldb" "$out"; fi
is "LDB runs nothing until it is used" "$(systemctl is-active bulwarkcp-ldb.service)" inactive
ldb() { curl -s --max-time 10 --cacert "$tmp/panel.test.pem" --resolve "panel.test:844:$ip" "$@"; }
if [[ -n $created_ldb ]]; then
    is "LDB on loopback, without the panel's cookie" "$(ldb http://127.0.0.1:844/index.php -H 'Cookie: bcp_session=secret; ldb_sid=1; x=2; ldb_k=k')" '["ldb_sid=1; ldb_k=k","bulwarkcp-ldb"]'
    is "LDB on the panel's hostname" "$(ldb https://panel.test:844/ -H 'Cookie: bcp_session=secret')" '["","bulwarkcp-ldb"]'
    is "over HTTPS only the session no other site can set" "$(ldb https://panel.test:844/ -H 'Cookie: ldb_sid=planted; __Host-ldb_sid=1; x__Host-ldb_sid=2; ldb_k=planted; __Host-ldb_k=k')" '["__Host-ldb_sid=1; ldb_k=k","bulwarkcp-ldb"]'
else
    status='api.php?action=auth.status' # the start page has no session
    sid() { ldb -o /dev/null -D - "$@" | tr -d '\r' | grep -i '^set-cookie: [^;]*ldb_sid=' | cut -d' ' -f2-; }
    cookie=$(sid "https://panel.test:844/$status")
    is "over HTTPS LDB's session is __Host-, Secure and for the whole host" "$(grep -ciE '^__Host-ldb_sid=[^;]+;.*path=/;.*secure' <<<"$cookie") $(grep -ci 'domain=' <<<"$cookie")" "1 0"
    is "LDB knows it again" "${cookie:+sent} $(sid "https://panel.test:844/$status" -H "Cookie: ${cookie%%;*}")" "sent "
    is "a planted session is ignored" "$(sid "https://panel.test:844/$status" -H "Cookie: ${cookie#__Host-}" | cut -d= -f1)" __Host-ldb_sid
    keys() { ldb -o /dev/null -D - "$@" | tr -d '\r' | grep -iE '^set-cookie: [^;]*ldb_k=' | cut -d' ' -f2-; }
    key=$(keys "https://panel.test:844/$status" -H "Cookie: ${cookie%%;*}") # belongs to this session only
    is "the key cookie is protected the same way" "$(grep -ciE '^__Host-ldb_k=[^;]+;.*path=/;.*secure' <<<"$key") $(grep -ci 'domain=' <<<"$key")" "1 0"
    is "LDB knows the key again" "${key:+sent} $(keys "https://panel.test:844/$status" -H "Cookie: ${cookie%%;*}; ${key%%;*}")" "sent "
    is "a planted key is ignored" "$(keys "https://panel.test:844/$status" -H "Cookie: ${cookie%%;*}; ${key#__Host-}" | cut -d= -f1)" __Host-ldb_k
    is "the key's plain name on loopback" "$(keys "http://127.0.0.1:844/$status" | cut -d= -f1)" ldb_k
    is "the plain name on loopback" "$(sid "http://127.0.0.1:844/$status" | cut -d= -f1)" ldb_sid
fi
is "LDB refuses other host names" "$(ldb http://127.0.0.1:844/ -H 'Host: evil.test' -o /dev/null -w '%{http_code}')" 000
works "allow another network only" panel.expose '{"hostname":"panel.test","certificate":"panel","allow_ips":["203.0.113.0/24"]}'
is "the panel is closed to others" "$(https panel.test / -o /dev/null -w '%{http_code}')" 403
is "LDB is closed to others" "$(ldb https://panel.test:844/ -o /dev/null -w '%{http_code}')" 403
works "unexpose" panel.unexpose '{}'
is "LDB is on loopback only" "$(ss -Hltn 'sport = :844' | awk '{print $4}')" 127.0.0.1:844
"$agent" setup --no-ldb >/dev/null 2>&1; is "setup --no-ldb" $? 0
is "LDB is gone" "$(ss -Hltn 'sport = :844'; ls /etc/systemd/system/bulwarkcp-ldb.* 2>/dev/null)" ""
kill "$api"; [[ -z $created_ldb ]] || rm -rf /usr/share/bulwarkcp/ldb
works "delete the certificate" cert.delete '{"name":"panel"}'

echo "== trash"
trash='{"name":"shop","trash_id":"20260101-abcdefgh"}'
refused "restore what isn't there" not_found site.restore "$trash"
works "scheduled command" cron.apply '{"site":"shop","id":1,"schedule":"hourly","command":["true"],"timeout_s":60,"enabled":true}'
works "trash" site.trash "$trash"
is "offline" "$(code shop.test /)" 000
is "nothing of it runs" "$(ps -u s_shop -o pid= | wc -l)" 0
is "nothing of it is configured" "$(ls -d /etc/bulwarkcp/*/shop* /etc/bulwarkcp/nginx/*/shop* /etc/systemd/system/*shop* /run/bulwarkcp-site/shop 2>/dev/null)" ""
refused "another site's name with this id" not_found site.purge '{"name":"web","trash_id":"20260101-abcdefgh"}'
is "web is still there" "$(id -un s_web)" s_web
works "restore" site.restore "$trash"
apply "online again" shop php '{php_version: $php, front_controller: true}'
is "it works again" "$(code shop.test /)" 200
works "trash again" site.trash "$trash"
apply "a new site with the same name" shop static
refused "restore over it" conflict site.restore "$trash"
install -d -m 0755 /etc/bulwarkcp/ssh/deploy /etc/bulwarkcp/ssh/hosts
touch /etc/bulwarkcp/ssh/deploy/shop /etc/bulwarkcp/ssh/hosts/shop
works "purge the old copy" site.purge "$trash"
is "the new site keeps its user" "$(id -un s_shop)" s_shop
is "and its Git keys" "$(find /etc/bulwarkcp/ssh/deploy/shop /etc/bulwarkcp/ssh/hosts/shop 2>/dev/null | wc -l)" 2
for name in shop web api front rel; do
    id="{\"name\":\"$name\",\"trash_id\":\"20260102-abcdefgh\"}"
    works "trash $name" site.trash "$id"
    setpriv --reuid "s_$name" --regid "s_$name" --clear-groups sleep 60 & disown
    works "purge $name" site.purge "$id"
done
is "no deploy key and Git hosts left" "$(ls /etc/bulwarkcp/ssh/deploy/shop /etc/bulwarkcp/ssh/hosts/shop 2>/dev/null)" ""
is "no users left" "$(getent passwd | grep -c '^s_')" 0
is "no folders left" "$(ls -A /srv/sites /srv/sites/.trash | grep -vc '^/\|^$\|^.trash$')" 0
works "certificate without a site" cert.delete '{"name":"web"}'
nginx -t -q 2>/dev/null; is "nginx is healthy at the end" $? 0

echo
((failures == 0)) && echo "all passed" || echo "$failures failed"
exit $((failures > 0))
