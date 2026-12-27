#!/usr/bin/env bash
# Finding and putting right what differs from the settings. Runs as root inside a disposable VM with the installed package:
#   incus exec bcp-t1 -- bash -s < test/vm/repair.sh
[[ $(hostname) == bcp-* ]] || { echo 'only for the test VMs' >&2; exit 1; }
set -euo pipefail

one=bcprepair two=bcprepairb stack=bcpimages
vhost=/etc/bulwarkcp/nginx/sites/$one.conf
fail() { echo "FAIL: $*" >&2; exit 1; }
agent() { agentcall "$1" "$2" </dev/null 2>/tmp/agentcall.log || { tail -n 8 /tmp/agentcall.log >&2; return 1; }; }
command -v jq >/dev/null || apt-get install -y -q jq >/dev/null
site() { # name, changes
    jq -nc --arg name "$1" --argjson changes "${2:-null}" '{site: ({
        name: $name, kind: "static", domains: [$name + ".test"], docroot: "public", php: {memory_mb: 128, upload_mb: 16,
        max_execution_s: 30, max_children: 4, display_errors: false}, front_controller: false, port: 0,
        limits: {memory_mb: 512, cpu_percent: 200, tasks: 200}, https_redirect: false, hsts: false, maintenance: false,
        suspended: false, lock_code: false, rate_limit_rps: 0, hotlink_protection: false, memcached_mb: 0, redis_mb: 0
    } + $changes)}'
}
found() { jq -r '.findings[]? | "\(.area) \(.name) \(.problem) \(.fixable)"'; }
of_site() { agent site.check "$(site "$@")" | found; }
of_server() { agent system.check '{}' | found; }
equal() { [[ $2 == "$3" ]] || fail "$1: got '$2', want '$3'"; echo "ok    $1"; }
cleanup() {
    local s
    for s in $one $two; do
        [[ -e /srv/sites/$s ]] || continue
        agent site.trash "{\"name\":\"$s\",\"trash_id\":\"20260101-abcdefgh\"}" >/dev/null || true
        agent site.purge "{\"name\":\"$s\",\"trash_id\":\"20260101-abcdefgh\"}" >/dev/null || true
    done
    agentcall stack.delete "{\"name\":\"$stack\"}" </dev/null >/dev/null 2>&1 || true
}
trap cleanup EXIT
cleanup

equal 'a server as setup leaves it' "$(of_server)" ''

cache='{"redis_mb": 32}'
[[ -x /usr/bin/redis-server ]] || cache=null
agent site.apply "$(site $one "$cache")" >/dev/null
agent site.apply "$(site $two)" >/dev/null
equal 'a new site' "$(of_site $one "$cache")" ''
equal 'the server with sites' "$(of_server)" ''

echo '== a site'
before=$(sha256sum "$vhost")
echo '# by hand' >>"$vhost"
chmod 0777 /srv/sites/$one/logs
runuser -u s_$one -- ln -s /etc/hostname /srv/sites/$one/logs/planted # nginx or logrotate would follow it as root
runuser -u s_$one -- sh -c "cd /srv/sites/$one/logs && mv error.log away && mkdir error.log && touch forged.log"
rm /etc/tmpfiles.d/bulwarkcp-site-$one.conf
want="file $vhost changed true
file /etc/tmpfiles.d/bulwarkcp-site-$one.conf missing true
rights /srv/sites/$one/logs wrong_rights true"
if [[ $cache != null ]]; then
    systemctl stop bulwarkcp-site-$one-redis.service
    want+=$'\n'"unit bulwarkcp-site-$one-redis.service stopped true"
fi
equal 'what is broken' "$(of_site $one "$cache")" "$want"
[[ $(tail -n 1 "$vhost") == '# by hand' ]] || fail 'the look changed the file'
equal 'the other site' "$(of_site $two)" ''
agent system.repair '{}' >/dev/null
agent site.apply "$(site $one "$cache")" >/dev/null
equal 'after the repair' "$(of_site $one "$cache")" ''
[[ ! -L /srv/sites/$one/logs/planted && -s /etc/hostname ]] || fail 'the link that the site left in the folder of root'
equal 'the logs belong to root' "$(find /srv/sites/$one/logs -mindepth 1 \( ! -user root -o -type d \))" ''
nginx -t 2>/dev/null || fail 'nginx does not accept its config any more'
equal 'the file is as before' "$(sha256sum "$vhost")" "$before"

echo '== lost things are not made anew'
mv /srv/sites/$two/app /srv/sites/$two/app.away
equal 'the folder of the code' "$(of_site $two)" "file /srv/sites/$two/app missing false"
agent system.repair '{}' >/dev/null
[[ ! -e /srv/sites/$two/app ]] || fail 'the repair made an empty folder'
mv /srv/sites/$two/app.away /srv/sites/$two/app

echo '== suspended'
agent site.apply "$(site $two '{"suspended": true}')" >/dev/null
equal 'a suspended site' "$(of_site $two '{"suspended": true}')" ''
equal 'suspended in the settings only' "$(of_site $one '{"suspended": true}' | grep -c "$vhost changed")" 1

echo '== the server'
ssh_before=$(find /etc/ssh -type f -exec sha256sum {} + | sort)
rules_before=$(nft list ruleset | sha256sum)
chmod 0644 /etc/bulwarkcp/panel.key
chmod 0755 /etc/bulwarkcp/certs
default=/etc/nginx/conf.d/bulwarkcp.conf
echo '# by hand' >>"$default"
systemctl disable --quiet bulwarkcp-update
systemctl disable --quiet --now nginx
now=$(of_server)
for line in 'rights /etc/bulwarkcp/panel.key wrong_rights true' 'rights /etc/bulwarkcp/certs wrong_rights true' \
    "file $default changed true" 'service bulwarkcp-update changed true' 'service nginx stopped true'; do
    grep -qxF "$line" <<<"$now" || fail "no '$line' in: $now"
done
out=$(agent system.repair '{}')
equal 'nothing is left' "$(jq '.left | length' <<<"$out")" 0
equal 'fixed on the server' "$(jq '.fixed | length' <<<"$out")" "$(wc -l <<<"$now")"
equal 'a second look' "$(of_server)" ''
equal 'the key' "$(stat -c '%a %U' /etc/bulwarkcp/panel.key)" '600 root'
systemctl is-active --quiet nginx || fail 'nginx does not run'
equal 'SSH is untouched' "$(find /etc/ssh -type f -exec sha256sum {} + | sort)" "$ssh_before"
equal 'the firewall is untouched' "$(nft list ruleset | sha256sum)" "$rules_before"

echo '== a config that nginx refuses'
echo 'nonsense;' >/etc/nginx/conf.d/zz-foreign.conf
agent system.check '{}' | jq -e '.findings[] | select(.name == "nginx: configuration" and .problem == "failed")' >/dev/null || fail 'nginx -t is no finding'
rm /etc/nginx/conf.d/zz-foreign.conf

echo '== the command line, also without the worker'
systemctl stop bulwarkcp-worker
out=$(bulwarkcp repair) || fail "repair: $out"
grep -q 'bulwarkcp-worker: stopped' <<<"$out" || fail "the worker is no finding: $out"
systemctl is-active --quiet bulwarkcp-worker && fail 'the look started the worker'
bulwarkcp repair --fix >/tmp/repair.log || true # what stays is checked below
systemctl is-active --quiet bulwarkcp-worker || { cat /tmp/repair.log >&2; fail 'the worker does not run'; }
cleanup
equal 'nothing of the sites is left' "$(getent passwd s_$one s_$two; find /srv/sites /etc/bulwarkcp /etc/systemd/system -name "*$one*")" ''

command -v docker >/dev/null || { echo 'PASS, without the images of stacks: no Docker here'; exit 0; }
echo '== images of a stack'
docker_of() { runuser -u "c_$stack" -- env HOME="/srv/stacks/$stack" DOCKER_HOST="unix:///run/user/$(id -u "c_$stack")/docker.sock" docker "$@"; }
pinned=
apply_stack() { # command of the container
    agent stack.apply "$(jq -nc --arg n $stack --arg command "$1" --arg pinned "$pinned" '{name: $n, start: true, env: [], limits: {memory_mb: 256, cpu_percent: 80, tasks: 200},
        compose: ({services: {web: {image: "busybox:stable", init: true, command: ["sh", "-c", $command]}}}
            | if $pinned == "" then . else .services.pinned = {image: $pinned, init: true, command: ["sleep", "9999"]} end | tojson)}')" >/dev/null
}
use_old() { # the name of today's image for an old one, as if nobody had pulled for a long time
    docker_of pull -q busybox:1.35 >/dev/null
    docker_of tag busybox:1.35 busybox:stable
    docker_of rmi busybox:1.35 >/dev/null # only the name
    agent stack.control "{\"name\":\"$stack\",\"action\":\"start\"}" >/dev/null
}
has_image() { docker_of image inspect "$1" >/dev/null 2>&1; }
image_id() { docker_of image inspect --format '{{.Id}}' busybox:stable; }
image_state() { agent stack.images "{\"name\":\"$stack\"}" | jq -r '.images[] | select(.image == "'"${1:-busybox:stable}"'").state'; }
version() { docker_of exec "$stack-${1:-web}-1" busybox | sed -n '1s/^BusyBox v\(1\.[0-9]*\).*/\1/p'; }
apply_stack 'sleep 9999'
new=$(image_id)
equal 'a fresh image' "$(image_state)" current
use_old
old=$(image_id)
[[ $old != "$new" ]] || fail 'the old image is the new one'
equal 'an old one runs' "$(version)" 1.35
equal 'an old image' "$(image_state)" newer
out=$(agent stack.update "{\"name\":\"$stack\"}")
equal 'updated' "$(jq -c '[.changed, .went_back]' <<<"$out")" '[["busybox:stable"],false]'
equal 'afterwards' "$(image_state)" current
equal 'the new image runs' "$(image_id) $(docker_of inspect --format '{{.Image}}' $stack-web-1)" "$new $new"
if has_image "$old"; then fail 'the old image is still there'; fi
equal 'nothing more to do' "$(agent stack.update "{\"name\":\"$stack\"}" | jq -c .changed)" '[]'

use_old
pinned=$(docker_of image inspect --format '{{index .RepoDigests 0}}' busybox:stable)
apply_stack 'sleep 9999'
equal 'an image given by its digest' "$(image_state "$pinned")" pinned
agent stack.update "{\"name\":\"$stack\"}" >/dev/null
equal 'the pinned image stays' "$(version pinned) $(image_id)" "1.35 $new"

use_old
apply_stack 'busybox | head -n 1 | grep -q "v1\.35" || exit 3; sleep 9999'
out=$(agent stack.update "{\"name\":\"$stack\"}")
equal 'a version that stops at once' "$(jq -c '[.changed, .went_back]' <<<"$out")" '[["busybox:stable"],true]'
equal 'the old one is back' "$(version) $(image_id)" "1.35 $old"
if has_image "$new"; then fail 'the image that does not work is still there'; fi
echo '== the agent dies in the middle of an update'
open=/var/lib/bulwarkcp-updating/$stack
use_old
apply_stack 'sleep 9999'
agentcall stack.update "{\"name\":\"$stack\"}" </dev/null >/tmp/update.log 2>&1 &
for ((i = 0; i < 90; i++)); do grep -q 'Waiting until' /tmp/update.log && break; sleep 0.5; done
equal 'the new image was started' "$(image_id)" "$new"
[[ -s $open ]] || fail 'the agent does not remember the update'
kill -KILL "$(systemctl show --property=MainPID --value bulwarkcp-agent)" # what systemd does when the time for the end is up
wait || true
for ((i = 0; i < 90; i++)); do [[ -e $open ]] || break; sleep 1; done
equal 'the next agent went back' "$(version) $(image_id)" "1.35 $old"
[[ ! -e $open ]] || fail 'the update is still open'

agent stack.control "{\"name\":\"$stack\",\"action\":\"stop\"}" >/dev/null
if agentcall stack.update "{\"name\":\"$stack\"}" </dev/null >/dev/null 2>&1; then fail 'updated a stopped stack'; fi
echo PASS
