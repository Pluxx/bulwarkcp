#!/usr/bin/env bash
# Apps in containers: build, fetch, run, dump, ports, delete. Runs as root inside a disposable VM with 3 GB of memory and the internet
# (Docker Hub and Go modules). The code and most images come from fake_registry.py next to this file. All parts take about eight minutes:
#   bash /root/apps.sh [part…]      without names: all of them, see the end of this file
set -euo pipefail
source "$(dirname "$0")/fixture.sh"

app=bcpapp two=bcpapptwo # stacks
# The namespace plays the internet, and another machine.
code=code.bcptest.example code_ip=203.0.113.5 own_ip=203.0.113.1 stranger=bcpstranger
work=/root/bcpapps repos=/root/bcpapps/repos
builds=/var/lib/bulwarkcp-builds
base="$code/base:1"

component docker docker
if ! type jq python3 git openssl >/dev/null 2>&1 || [[ ! -e /etc/apparmor.d/rootlesskit ]]; then
    DEBIAN_FRONTEND=noninteractive apt-get install -y -q jq python3 git openssl apparmor >/dev/null
fi
[[ ! -e /proc/sys/kernel/apparmor_restrict_unprivileged_userns ]] || sysctl -qw kernel.apparmor_restrict_unprivileged_userns=1

equal() { [[ $2 == "$3" ]] || fail "$1: got '$2', want '$3'"; }
matches() { [[ $2 =~ $3 ]] || fail "$1: got '$2', want something like '$3'"; }
blocked() { local what=$1; shift; if "$@" >/dev/null 2>&1; then fail "$what is possible"; fi; }
wait_until() { local i; for ((i = 0; i < 240; i++)); do if "$@" >/dev/null 2>&1; then return 0; fi; sleep .25; done; fail "timeout: $*"; }
# says <error code> <pattern> <op> <json>: the operation fails with this code and these words.
says() {
    local out
    if out=$(agentcall "$3" "$4" </dev/null 2>&1); then fail "$3 $4 was accepted"; fi
    out=$(grep '^error ' <<<"$out") || fail "$3: no error"
    matches "$3 $4" "$out" "^error $1: .*($2)"
}
stack() { jq -nc --arg name "$1" '{name: $name}'; }
apply() { # stack, compose, start, changes
    # shellcheck disable=SC2016 # a password with a dollar sign
    agent stack.apply "$(jq -nc --arg n "$1" --arg c "$2" --argjson s "$3" --argjson more "${4:-null}" --arg secret 'p$w"1' \
        '{name: $n, compose: $c, start: $s, limits: {memory_mb: 900, cpu_percent: 200, tasks: 500}, env: [{name: "DB_PASSWORD", value: $secret}]} + $more')" >/dev/null
}
control() { agent stack.control "$(jq -nc --arg n "$app" --arg a "$1" '{name: $n, action: $a}')" >/dev/null; }
build_input() { # number, repository, changes
    jq -nc --arg n "$app" --argjson r "$1" --arg u "https://$code/$2" --argjson more "${3:-null}" \
        '{name: $n, number: $r, repository: $u, ref: "main", minutes: 5, memory_mb: 1200, disk_mb: 3072, image_mb: 200} + $more'
}
fetch_input() { jq -nc --arg n "$app" --argjson r "$1" --arg i "$2" --argjson more "${3:-null}" '{name: $n, number: $r, image: $i, image_mb: 100} + $more'; }
run_input() { jq -nc --arg n "$app" --arg s "$1" '{name: $n, service: $s, minutes: 1, command: $ARGS.positional}' --args -- "${@:2}"; }
dump_input() { jq -nc --arg n "$app" --argjson r "$1" --argjson more "${2:-null}" '{name: $n, service: "database", number: $r} + $more'; }
as_stack() { runuser -u "c_$app" -- env -C / HOME="/srv/stacks/$app" XDG_RUNTIME_DIR="/run/user/$(id -u "c_$app")" DOCKER_HOST="unix:///run/user/$(id -u "c_$app")/docker.sock" "$@"; }
visit() { ip netns exec $stranger "$@"; }
tree() { rm -rf "${work:?}/tree"; mkdir -p "${work:?}/tree"; }
repository() { # name: the folder $work/tree becomes the only commit of its branch main
    local target="${repos:?}/${1:?}.git"
    rm -rf "${repos:?}/${1:?}.git"
    git -C "$work/tree" init -q -b main 2>/dev/null
    git -C "$work/tree" add -A
    git -C "$work/tree" -c user.name=t -c user.email=t@example.com commit -q -m x
    git clone -q --bare "$work/tree" "$target"
}
dockerfile() { tree; printf '%s\n' "$@" >"$work/tree/Dockerfile"; repository hostile; } # lines of a Dockerfile
own='{"dockerfile": "Dockerfile"}' volumes='{"app_volumes": ["data"]}' login='{"username": "robot", "password": "s3cret-word"}'

no_build_left() { # what a build may leave
    local uid sub
    uid=$(id -u "b_$app") sub=$(grep "^b_$app:" /etc/subuid | cut -d: -f2)
    equal 'processes of a build' "$(ps -eo uid=,args= | awk -v u="$uid" -v s="$sub" '$1 == u || ($1 >= s && $1 < s + 65536)')" ''
    equal 'loop devices' "$(losetup -a)" ''
    if systemctl is-active --quiet bulwarkcp-build; then fail 'the unit of the build still runs'; fi
    [[ ! -e $builds/$app.busy ]] || fail 'the disk of a build that ended is still there'
}
# The firewall of the panel would hide what the table for ports does.
open_firewall() { if nft list chain inet bulwarkcp input >/dev/null 2>&1; then nft insert rule inet bulwarkcp input iifname bcpapps0 accept comment bcpapps; fi; }
close_firewall() {
    local handle
    for handle in $(nft -a list chain inet bulwarkcp input 2>/dev/null | sed -n 's/.*comment "bcpapps".* handle \([0-9]*\)$/\1/p'); do
        nft delete rule inet bulwarkcp input handle "$handle"
    done
}
stop_server() { if [[ -e $work/server.pid ]]; then kill "$(<$work/server.pid)" 2>/dev/null || true; fi; }

cleanup() {
    local s
    for s in $app $two; do agentcall stack.delete "$(stack "$s")" </dev/null >/dev/null 2>&1 || true; done
    stop_server
    close_firewall || true
    ip link del bcpapps0 2>/dev/null || true
    ip netns del $stranger 2>/dev/null || true
    sed -i "/$code/d" /etc/hosts
    rm -f /usr/local/share/ca-certificates/bcptest.crt "${work:?}/fill"
    update-ca-certificates >/dev/null 2>&1 || true
}
trap cleanup EXIT
cleanup
rm -rf /root/bcpapps
mkdir -p $repos $work/package
# Unpacked only: installing it would replace the busybox of the initramfs.
(cd $work/package && apt-get download -q busybox-static >/dev/null 2>&1 && dpkg-deb -x busybox-static_*.deb .) || fail 'no static busybox'
busybox=$(find $work/package -name busybox -type f -print -quit)

ip netns add $stranger
ip link add bcpapps0 type veth peer name bcpapps1 netns $stranger
ip addr add $own_ip/24 dev bcpapps0
ip link set bcpapps0 up
ip -n $stranger addr add $code_ip/24 dev bcpapps1
ip -n $stranger link set bcpapps1 up
ip -n $stranger link set lo up
echo "$code_ip $code" >>/etc/hosts
openssl req -x509 -newkey rsa:2048 -nodes -days 30 -subj "/CN=$code" -addext "subjectAltName=DNS:$code" -keyout $work/key -out $work/cert 2>/dev/null
cat $work/cert $work/key >$work/pem
cp $work/cert /usr/local/share/ca-certificates/bcptest.crt
update-ca-certificates >/dev/null 2>&1
start_server() { # variables for it
    stop_server
    ip netns exec $stranger env "$@" python3 "$(dirname "$0")/fake_registry.py" $code_ip $work/pem $repos "$busybox" >$work/server.log 2>&1 &
    echo $! >$work/server.pid
    wait_until curl -fsS "https://$code/v2/base/manifests/1"
}
start_server

project() { # release
    cat <<Y
services:
  app-a:
    image: bulwarkcp/$app:r$1
    pull_policy: never
    user: "65532:65532"
    read_only: true
    cap_drop: [ALL]
    volumes: ["data:/data"]
    ports: ["127.0.0.1:18080:8080"]
    stop_grace_period: 1s
    restart: unless-stopped
volumes: {data: }
Y
}
# shellcheck disable=SC2016 # Compose fills this in
database='services:
  database:
    image: postgres:18-alpine
    command: [postgres, -c, log_min_error_statement=panic, -c, log_error_verbosity=terse]
    user: "70:70"
    read_only: true
    cap_drop: [ALL]
    tmpfs: ["/tmp:size=16m,mode=1777,noexec,nosuid,nodev", "/var/run/postgresql:size=1m,mode=0700,uid=70,gid=70"]
    volumes: ["db:/var/lib/postgresql"]
    environment: {POSTGRES_PASSWORD: "${DB_PASSWORD}", POSTGRES_USER: app, POSTGRES_DB: app, POSTGRES_INITDB_ARGS: "--auth-host=scram-sha-256"}
    networks: [db]
    healthcheck: {test: [CMD-SHELL, "PGPASSWORD=$$POSTGRES_PASSWORD psql -h 127.0.0.1 -U app -d app -Atc \"select 1\""], interval: 5s, start_interval: 500ms, start_period: 30s}
    restart: unless-stopped
networks: {db: {internal: true}}
volumes: {db: , data: }'
sql() { agent stack.exec "$(jq -nc --arg n "$app" --arg q "$1" '{name: $n, service: "database", command: ["psql", "-U", "app", "-d", "app", "-Atc", $q]}')" | jq -r '.lines[]'; }
healthy() { [[ $(as_stack docker inspect -f '{{.State.Health.Status}}' "$app-database-1") == healthy ]]; }

# The stack exists before its first build: with a project whose image isn't there yet.
apply $app "$(project 1)" false "$volumes"

go_app() { # version
    tree
    mkdir -p "$work/tree/service/cmd/hello"
    printf 'module example.com/hello\n\ngo 1.26\n' >"$work/tree/service/go.mod"
    cat >"$work/tree/service/cmd/hello/main.go" <<G
package main

import (
	"fmt"
	"net/http"
	"os"
)

func main() {
	http.HandleFunc("/", func(w http.ResponseWriter, _ *http.Request) {
		fmt.Fprint(w, "$1 ", os.Getuid(), " ", os.WriteFile("/data/x", nil, 0o600) == nil, " ", os.WriteFile("/x", nil, 0o600) == nil)
	})
	panic(http.ListenAndServe(":8080", nil))
}
G
}

part_build() {
    local out started
    refused not_found stack.build "$(build_input 1 hello '{"name": "nosuchstack"}')"
    says invalid 'needs the deploy key' stack.build "$(build_input 1 x '{"repository": "git@github.com:a/b.git"}')"
    says conflict 'MB of memory' stack.build "$(build_input 1 hello '{"memory_mb": 16384}')"
    fallocate -l $(($(df --output=avail -B1M / | tail -n 1) - 5000))M $work/fill
    says conflict 'on the disk of the server' stack.build "$(build_input 1 hello)"
    rm -f "${work:?}/fill"
    [[ ! -e $builds/$app.img ]] || fail 'a refused build has made a disk'
    go_app one; repository hello
    started=$SECONDS
    out=$(agent stack.build "$(build_input 1 hello '{"folder": "service"}')")
    echo "      first build: $((SECONDS - started)) s, $out"
    equal 'commit' "$(jq -r .commit <<<"$out")" "$(git -C $repos/hello.git rev-parse main)"
    equal 'image' "$(jq -r .image_id <<<"$out")" "$(as_stack docker image inspect -f '{{.Id}}' bulwarkcp/$app:r1)"
    if grep -q 'sha256:.*MB /' /tmp/agentcall.log; then fail 'the log has every step of a download'; fi
    no_build_left
    [[ -e $builds/$app.img ]] || fail 'the cache is gone'
    equal 'disk' "$(stat -c '%a %U' $builds $builds/$app.img | xargs)" '700 root 600 root'
    apply $app "$(project 1)" true "$volumes"
    wait_until curl -fsS http://127.0.0.1:18080/
    equal 'the app' "$(curl -fsS http://127.0.0.1:18080/)" 'one 65532 true false'
    go_app two; repository hello
    started=$SECONDS
    agent stack.build "$(build_input 2 hello "$(jq -nc --arg c "$(git -C $repos/hello.git rev-parse main)" '{ref: $c, folder: "service", package: "./cmd/hello"}')")" >/dev/null
    echo "      with the cache: $((SECONDS - started)) s"
    grep -q CACHED /tmp/agentcall.log || fail 'the second build did not use the cache'
    # The kept disk takes the room of the cache, not all that a build may have, and stays a sound file system.
    echo "      kept disk: $(du -m $builds/$app.img | cut -f1) of $(($(stat -c %s $builds/$app.img) >> 20)) MB"
    (($(stat -c %b $builds/$app.img) * 512 < $(stat -c %s $builds/$app.img) * 2 / 3)) || fail 'the room of the build was not given back'
    e2fsck -fn $builds/$app.img >$work/fsck 2>&1 || fail "the kept disk is damaged: $(tail -n 3 $work/fsck)"
    agent stack.build "$(build_input 2 hello '{"folder": "service", "fresh": true, "disk_mb": 4096}')" >/dev/null
    if grep -q CACHED /tmp/agentcall.log; then fail 'a fresh build has used the cache'; fi
    # Without the room for its old size, a disk gets smaller, and its cache is lost.
    equal 'size of the kept disk' "$(stat -c %s $builds/$app.img)" $((4096 << 20))
    fallocate -l $(($(df --output=avail -B1M / | tail -n 1) - 2048 - 200 - 2100))M $work/fill
    agent stack.build "$(build_input 2 hello '{"folder": "service", "disk_mb": 4096}')" >/dev/null || fail 'no build with little room'
    rm -f "${work:?}/fill"
    equal 'size of the disk with little room' "$(stat -c %s $builds/$app.img)" $((3072 << 20))

    # What usually goes wrong, in plain words. The cache goes with a failure.
    says failed 'there is no branch' stack.build "$(build_input 3 hello '{"ref": "nosuch"}')"
    says invalid 'no folder nosuch' stack.build "$(build_input 3 hello '{"folder": "nosuch"}')"
    [[ ! -e $builds/$app.img ]] || fail 'the cache of a failed build is still there'
    says invalid 'no file deploy/Dockerfile' stack.build "$(build_input 3 hello '{"dockerfile": "deploy/Dockerfile"}')"
    tree; echo x >"$work/tree/README"; repository empty
    says invalid 'no go.mod' stack.build "$(build_input 3 empty)"
    no_build_left
}

# Failures of our own Dockerfile. Each one downloads the image with Go again.
part_programs() {
    go_app one; cp -r "$work/tree/service/cmd/hello" "$work/tree/service/cmd/second"; repository several
    says invalid 'Choose one: ./cmd/hello, ./cmd/second' stack.build "$(build_input 3 several '{"folder": "service"}')"
    says invalid 'no program' stack.build "$(build_input 3 several '{"folder": "service", "package": "./cmd"}')"
    go_app one; sed -i 's|^import (|import (\n	_ "github.com/bcptest-nosuch-owner/private"|' "$work/tree/service/cmd/hello/main.go"
    printf 'require github.com/bcptest-nosuch-owner/private v1.0.0\n' >>"$work/tree/service/go.mod"; repository private
    says invalid 'go mod tidy' stack.build "$(build_input 3 private '{"folder": "service"}')"
    printf 'github.com/bcptest-nosuch-owner/private v1.0.0%s h1:47DEQpj8HBSa+/TImW+5JCeuQeRkm5NMpJWZG3hSuFU=\n' '' /go.mod >"$work/tree/service/go.sum"; repository private
    says failed 'go mod vendor' stack.build "$(build_input 3 private '{"folder": "service"}')"
}

ends() { # what, code, words, changes, then the Dockerfile
    local what=$1 kind=$2 words=$3 more=$4; shift 4
    dockerfile "$@"
    says "$kind" "$words" stack.build "$(build_input 9 hostile "$(jq -c '. + {dockerfile: "Dockerfile"}' <<<"$more")")"
    no_build_left
    [[ ! -e $builds/$app.img ]] || fail "$what: the disk stayed"
    echo "      $what"
}

part_hostile() {
    local before
    before=$(systemctl show -p NRestarts --value bulwarkcp-agent)
    ends 'time' failed 'longer than 1 minutes' '{"minutes": 1}' "FROM $base" 'USER 0' 'RUN sleep 10000'
    ends 'disk' failed '3072 MB of disk' '{}' "FROM $base" 'USER 0' 'RUN dd if=/dev/zero of=/x bs=1M'
    ends 'memory' failed '512 MB of memory' '{"memory_mb": 512}' "FROM $base" 'USER 0' 'RUN tail /dev/zero'
    ends 'image' invalid 'larger than allowed' '{"image_mb": 20}' "FROM $base" 'USER 0' 'RUN dd if=/dev/zero of=/x bs=1M count=30'
    # shellcheck disable=SC2016
    ends 'files' invalid 'more than 200000 files' '{}' "FROM $base" 'USER 0' \
        'RUN mkdir /a && cd /a && seq 1 30000 | xargs -n 5000 touch && for i in b c d e f g; do cp -al /a /$i; done'
    ends 'missing base' failed "doesn't exist or is private|not found" '{}' "FROM $code/private/app:1"
    ends 'rate limit' failed 'error 429' '{}' "FROM $code/limited:1"
    ends 'host network' failed 'the build failed' '{}' "FROM $base" 'RUN --network=host id'
    ends 'insecure' failed 'the build failed' '{}' "FROM $base" 'RUN --security=insecure id'
    ends 'an error' failed 'the build failed: .*exit code: 7' '{}' "FROM $base" 'RUN exit 7'

    # shellcheck disable=SC2016 # for the shell of the build
    dockerfile "FROM $base" 'USER 0' 'RUN printf "\033[31mred\033[0m \033]0;title\007 end\n"' 'RUN --mount=type=bind,source=/,target=/h echo "sees $(ls -A /h | xargs)"; echo "env $(env | cut -d= -f1 | sort | xargs)"' \
        'RUN i=0; while [ $i -lt 40000 ]; do echo "line $i of a long log 0123456789012345678901234567890123456789"; i=$((i+1)); done'
    agent stack.build "$(build_input 9 hostile "$own")" >/dev/null
    if grep -q $'\x1b\|\x07' /tmp/agentcall.log; then fail 'control codes reach the log'; fi
    grep -q '[0-9] red .*end$' /tmp/agentcall.log || fail 'a line of the log is missing'
    grep -q 'sees \(Dockerfile\)\?$' /tmp/agentcall.log || fail "a build sees: $(grep sees /tmp/agentcall.log)"
    (($(stat -c %s /tmp/agentcall.log) < 400000)) || fail 'the log has no limit'
    grep -q 'The log is too long\|output clipped' /tmp/agentcall.log || fail 'nothing says that the log was cut'
    equal 'restarts of the agent' "$(systemctl show -p NRestarts --value bulwarkcp-agent)" "$before"
    no_build_left
}

# Between two builds only the cache may stay: Docker reads the rest of its folder in the network of the server.
plant() {
    local d=$work/disk
    mkdir -p $d
    mount -o loop $builds/$app.img $d
    mkdir -p $d/data/plugins/evil $d/data/containers/evil $d/buildx/instances $d/.docker
    echo evil | tee $d/data/plugins/evil/config.json $d/data/containers/evil/config.v2.json $d/buildx/current $d/.docker/config.json >/dev/null
    chown -R "b_$app:" $d/data/plugins $d/data/containers $d/buildx $d/.docker
    umount $d
}
planted() {
    local d=$work/disk
    mount -o loop,ro $builds/$app.img $d
    find $d -path '*/snapshots' -prune -o \( -name evil -o -name buildx -o -name .docker \) -print
    umount $d
}

part_network() {
    local gateway target
    # The daemon of a build is in the network of the server, its commands are not: they see none of its sockets.
    grep -q ' @' /proc/net/unix || fail 'the server has no abstract socket to look for'
    # shellcheck disable=SC2016 # for the shell of the build
    dockerfile "FROM $base" 'USER 0' 'RUN echo "sockets: $(grep -c " @" /proc/net/unix)."; echo "links: $(ls /sys/class/net | xargs)."'
    agent stack.build "$(build_input 9 hostile "$own")" >/dev/null
    grep -q 'sockets: 0\.$' /tmp/agentcall.log || fail "a build sees sockets of the server: $(grep 'sockets:' /tmp/agentcall.log)"
    plant
    [[ -n $(planted) ]] || fail 'nothing was planted'
    agent stack.build "$(build_input 9 hostile "$own")" >/dev/null || fail 'a build fails with a changed disk'
    grep -q CACHED /tmp/agentcall.log || fail 'the cache is gone, too'
    equal 'what a build has left for the next' "$(planted)" ''
    gateway=$(ip -4 route get 1.1.1.1 | grep -oP 'via \K\S+')
    python3 -m http.server 18099 --bind 0.0.0.0 --directory /usr/share/doc >/dev/null 2>&1 &
    echo $! >$work/open.pid
    wait_until curl -fsS http://127.0.0.1:18099/
    for target in 127.0.0.1:18099 "$own_ip:18099" "$gateway:80" 169.254.169.254:80 10.0.2.2:18099 '[::1]:18099'; do
        dockerfile "FROM $base" "ADD http://$target/ /x"
        says failed 'the build failed' stack.build "$(build_input 9 hostile "$own")"
        dockerfile "FROM $base" "RUN ! wget -q -T 3 -O /dev/null http://$target/"
        agent stack.build "$(build_input 9 hostile "$own")" >/dev/null || fail "a command of a build reaches $target"
    done
    dockerfile "FROM $base" 'USER 0' 'RUN wget -q -T 10 -O /dev/null http://example.com/'
    agent stack.build "$(build_input 9 hostile "$own")" >/dev/null || fail 'a build has no internet'
    kill "$(<$work/open.pid)"
}

no_unit() { ! systemctl is-active --quiet bulwarkcp-build; }
free_slot() { [[ ! -e $builds/$app.busy ]]; }
agent_answers() { agentcall stack.status "$(stack $app)" </dev/null; }
in_build() { ps -eo uid=,args= | awk -v u="$(id -u "b_$app")" -v s="$(grep "^b_$app:" /etc/subuid | cut -d: -f2)" '($1 == u || ($1 >= s && $1 < s + 65536)) && /sleep 10000/ {f = 1} END {exit !f}'; }
part_ends() {
    local job uid
    dockerfile "FROM $base" 'USER 0' 'RUN echo started; sleep 10000'
    agentcall stack.build "$(build_input 9 hostile "$own")" >/dev/null 2>$work/first.log </dev/null & job=$!
    wait_until in_build
    apply $two 'services: {a: {image: "busybox:1"}}' false
    says conflict 'another app is being built' stack.build "$(build_input 9 hostile "{\"name\": \"$two\"}")"
    says conflict 'another app is being built' stack.build "$(build_input 9 hostile)"
    agent stack.status "$(stack $app)" >/dev/null || fail 'the stack is locked during a build'
    kill $job # the job was canceled
    wait $job || true
    wait_until no_unit
    wait_until free_slot
    no_build_left

    agentcall stack.build "$(build_input 9 hostile "$own")" >/dev/null 2>&1 </dev/null & job=$!
    wait_until in_build
    systemctl kill --kill-whom=main -s KILL bulwarkcp-agent
    wait $job || true
    wait_until agent_answers
    wait_until no_unit
    wait_until free_slot
    no_build_left

    agentcall stack.build "$(build_input 9 hostile "$own")" >/dev/null 2>$work/deleted.log </dev/null & job=$!
    wait_until in_build
    uid=$(id -u b_$app)
    agent stack.delete "$(stack $app)" >/dev/null
    wait $job || true
    grep -q 'being deleted' $work/deleted.log || fail "a build of a deleted app: $(tail -n 1 $work/deleted.log)"
    equal 'processes of the deleted build' "$(pgrep -u "$uid" || true)" ''
    apply $app "$(project 1)" false "$volumes"
}

sum() { sha256sum | sed 's/^/sha256:/; s/ .*//'; }
part_images() {
    local out host
    says not_found 'no image with this name' stack.fetch_image "$(fetch_input 20 "$code/app:nosuch")"
    says denied 'refused the sign-in' stack.fetch_image "$(fetch_input 20 "$code/private/app:1")"
    says denied 'refused the sign-in' stack.fetch_image "$(fetch_input 20 "$code/private/app:1" '{"username": "robot", "password": "wr0ng-word"}')"
    if grep -rq 'wr0ng-word' /var/log/bulwarkcp; then fail 'the password is in a log'; fi
    says failed 'error 429' stack.fetch_image "$(fetch_input 20 "$code/limited:1")"
    says invalid 'needs linux|processor of this server' stack.fetch_image "$(fetch_input 20 "$code/other:1")"
    says invalid 'processor of this server' stack.fetch_image "$(fetch_input 20 "$code/foreign:1")"
    says invalid '900 MB to download' stack.fetch_image "$(fetch_input 20 "$code/large:1")"
    says failed 'no registry' stack.fetch_image "$(fetch_input 20 nosuch.bcptest.example/app:1)"
    for host in localhost:5000 127.0.0.1:5000 10.0.0.1 169.254.169.254 192.168.1.1:443; do
        says invalid 'private|address|internet' stack.fetch_image "$(fetch_input 20 "$host/app:1")"
    done
    says invalid '2 images for linux' stack.fetch_image "$(fetch_input 20 "$code/twice:1")"
    says invalid 'takes 1[0-9][0-9] MB here' stack.fetch_image "$(fetch_input 20 "$code/grows:1" '{"image_mb": 20}')"
    equal 'images after refused ones' "$(as_stack docker images -q --filter reference="$code/*" --filter reference="$code/*/*" --filter reference="bulwarkcp/$app:r20" | wc -l)" 0
    out=$(agent stack.fetch_image "$(fetch_input 20 "$code/private/app:1" "$login")")
    if grep -q 's3cret-word' /tmp/agentcall.log; then fail 'the password is in the log of the job'; fi
    equal 'digest' "$(jq -r .digest <<<"$out")" "$(curl -fsS -u robot:s3cret-word "https://$code/v2/private/app/manifests/1" | sum)"
    agent stack.fetch_image "$(fetch_input 21 "$code/app:2")" >/dev/null
    agent stack.fetch_image "$(fetch_input 22 "$code/app@$(curl -fsS "https://$code/v2/app/manifests/2" | sum)")" >/dev/null
    equal 'names' "$(as_stack docker images --format '{{.Repository}}:{{.Tag}}' | grep "$app:r2." | sort | xargs)" "bulwarkcp/$app:r20 bulwarkcp/$app:r21 bulwarkcp/$app:r22"
    if grep -rqs --devices=skip 's3cret-word' /srv/stacks/$app /var/log/bulwarkcp /run/user; then fail 'the password was kept'; fi
    apply $app "$(project 20)" true "$volumes"
    wait_until curl -fsS http://127.0.0.1:18080/
    equal 'the private image' "$(curl -fsS http://127.0.0.1:18080/)" private
}

# A small download that unpacks to more than the server has.
part_bomb() {
    start_server BOMB=3000
    fallocate -l $(($(df --output=avail -B1M / | tail -n 1) - 2600))M $work/fill
    says failed 'free on the disk' stack.fetch_image "$(fetch_input 29 "$code/bomb:1" '{"image_mb": 20}')"
    rm -f "${work:?}/fill"
    start_server
}

sees_run() { [[ -n $(as_stack docker ps -q --filter label=com.docker.compose.oneoff=True) ]]; }
sees_no_run() { [[ -z $(as_stack docker ps -aq --filter label=com.docker.compose.oneoff=True) ]]; }
part_run() {
    local out
    agent stack.fetch_image "$(fetch_input 30 "$code/app:1")" >/dev/null
    apply $app "$(project 30)" true "$volumes"
    # shellcheck disable=SC2016
    out=$(agent stack.run "$(run_input app-a sh -c 'echo "$0 $1"; id -u; echo err >&2; exit 7' 'a$b' '${HOME}')")
    equal 'exit code' "$(jq .exit_code <<<"$out")" 7
    # shellcheck disable=SC2016
    equal 'lines' "$(jq -c '.lines | sort' <<<"$out")" '["65532","a$b ${HOME}","err"]'
    equal 'a program that is missing' "$(agent stack.run "$(run_input app-a nosuch)" | jq '.exit_code > 0')" true
    says failed 'longer than 1 minutes' stack.run "$(run_input app-a sh -c 'trap "" TERM; while :; do sleep 1; done')"
    equal 'containers of commands' "$(as_stack docker ps -aq --filter label=com.docker.compose.oneoff=True)" ''
    agentcall stack.run "$(run_input app-a sh -c 'trap "" TERM; while :; do sleep 1; done')" >/dev/null 2>&1 </dev/null & out=$!
    wait_until sees_run
    kill $out
    wait_until sees_no_run
    equal 'lines of a long output' "$(agent stack.run "$(run_input app-a seq 1 100000)" | jq -c '[(.lines | length), .lines[-1]]')" '[300,"100000"]'
    refused not_found stack.run "$(run_input app-a true | jq -c '.name = "nosuchstack"')"
    equal 'a service that is missing' "$(agentcall stack.run "$(run_input nosuch true)" 2>&1 </dev/null | grep -c 'nosuch')" 1
    equal 'the app itself still runs' "$(curl -fsS http://127.0.0.1:18080/)" one
}

# Volumes of the app before it has ever run, with an image whose folder belongs to root.
part_volumes() {
    local volume=/srv/stacks/$app/.local/share/docker/volumes/${app}_data/_data
    agent stack.delete "$(stack $app)" >/dev/null
    refused invalid stack.apply "$(jq -nc --arg n $app --arg c "$database" '{name: $n, compose: $c, start: false, app_volumes: ["nosuch"], limits: {memory_mb: 900, cpu_percent: 200, tasks: 500}}')"
    apply $app "$database" false "$volumes"
    [[ -d $volume ]] || fail 'the volume is not there'
    dockerfile "FROM $base" 'USER 0' 'RUN mkdir /data; echo seed >/data/seed' 'USER 65532' 'CMD ["sleep", "10000"]'
    agent stack.build "$(build_input 1 hostile "$own")" >/dev/null
    apply $app "$(project 1)" false "$volumes"
    equal 'a migration that writes' "$(agent stack.run "$(run_input app-a sh -c 'echo 1 >/data/m && unlink /data/m')" | jq .exit_code)" 0
    equal 'a second one' "$(agent stack.run "$(run_input app-a sh -c 'echo 1 >/data/m && ls -A /data')" | jq -c '[.exit_code, .lines]')" '[0,["m"]]'
    apply $app "$(project 1)" true "$volumes"
    if grep -i 'volume.*already exists' /tmp/agentcall.log; then fail 'Compose takes the volume for a foreign one'; fi
    equal 'the running app' "$(as_stack docker exec $app-app-a-1 sh -c 'echo 2 >/data/n && ls /data | xargs')" 'm n'
    # What the app has arranged itself stays.
    as_stack docker exec $app-app-a-1 sh -c 'mkdir /data/d; chmod 700 /data; ln -s /etc /data/link'
    apply $app "$(project 1)" true "$volumes"
    equal 'mode of the volume' "$(stat -c %a "$volume")" 700
    equal 'project of the volume' "$(as_stack docker volume inspect -f '{{index .Labels "com.docker.compose.project"}}' ${app}_data)" $app
    # Only the database: the app's containers go, the volume stays.
    apply $app "$database" true "$volumes"
    equal 'containers' "$(as_stack docker ps -a --format '{{.Names}}')" "$app-database-1"
    [[ -e $volume/m ]] || fail 'the data of the app is gone'
    wait_until healthy
    # An emptied cluster, as before a restore.
    control stop
    equal 'emptying the stopped database' "$(agent stack.run "$(run_input database rm -rf -- /var/lib/postgresql/18)" | jq .exit_code)" 0
    equal 'what is left of the cluster' "$(agent stack.run "$(run_input database ls -A /var/lib/postgresql)" | jq -c '[.exit_code, .lines]')" '[0,[]]'
    equal 'exit code of a failure there' "$(agent stack.run "$(run_input database ls /nosuch)" | jq .exit_code)" 1
    control start
    wait_until healthy
}

dump() { agent stack.dump "$(dump_input "$1" '{"keep": 3}')"; }
part_dump() {
    local dumps=/srv/stacks/$app/.bulwarkcp/dumps n
    apply $app "$database" true
    wait_until healthy
    says not_found 'no saved database of release 99' stack.load_dump "$(dump_input 99)"
    sql 'create table t (x int); insert into t select generate_series(1, 1000)' >/dev/null
    (($(dump 1 | jq .size) > 500)) || fail 'an empty dump'
    equal 'the file' "$(stat -c '%a %U' $dumps $dumps/r1.dump | xargs)" "700 c_$app 600 c_$app"
    sql 'drop table t; create table later (y int)' >/dev/null
    as_stack docker exec -d $app-database-1 psql -U app -d app -c 'select pg_sleep(1000)' # somebody is still connected
    agent stack.load_dump "$(dump_input 1)" >/dev/null
    equal 'rows after the load' "$(sql 'select count(*) from t')" 1000
    equal 'a table from after the dump' "$(sql "select to_regclass('later') is null")" t
    equal 'databases' "$(sql "select string_agg(datname, ' ' order by datname) from pg_database where not datistemplate")" 'app postgres'
    # A broken file changes nothing.
    sql 'insert into t values (0)' >/dev/null
    for n in 100 '-200'; do
        head -c "$n" $dumps/r1.dump >$dumps/r2.dump
        chown c_$app: $dumps/r2.dump
        says failed 'live one is unchanged' stack.load_dump "$(dump_input 2)"
        equal 'rows after a broken dump' "$(sql 'select count(*) from t')" 1001
    done
    equal 'databases after a broken dump' "$(sql "select count(*) from pg_database where not datistemplate")" 2
    for n in 3 4 5; do dump $n >/dev/null; done
    equal 'dumps that are kept' "$(find $dumps -type f -printf '%f\n' | sort | xargs)" 'r3.dump r4.dump r5.dump'
    dump 2 >/dev/null
    equal 'the newest dump has a low number' "$(find $dumps -type f -printf '%f\n' | sort | xargs)" 'r2.dump r4.dump r5.dump'
    # shellcheck disable=SC2016
    if grep -rqsF 'p$w' /var/log/bulwarkcp /tmp/agentcall.log; then fail 'the password of the database is in a log'; fi
    control stop
    says conflict 'is not running' stack.dump "$(dump_input 6 '{"keep": 3}')"
    [[ ! -e $dumps/r6.dump && ! -e $dumps/part ]] || fail 'a failed dump left a file'
}

part_prune() {
    local n dumps=/srv/stacks/$app/.bulwarkcp/dumps out left kept
    # A fetch that ended early leaves an image with a digest only. The project names its database like that, too.
    left=$code/app@$(curl -fsS "https://$code/v2/app/manifests/1" | sum) kept=$code/base@$(curl -fsS "https://$code/v2/base/manifests/1" | sum)
    apply $app "services: {app-a: {image: \"$kept\", command: [sleep, '600']}}" false
    as_stack docker pull -q "$left" >/dev/null
    as_stack docker pull -q "$kept" >/dev/null
    for n in $(as_stack docker images --format '{{.Repository}}:{{.Tag}}' | grep "^bulwarkcp/$app:" || true); do as_stack docker rmi "$n" >/dev/null; done
    agent stack.prune "$(jq -nc --arg n $app '{name: $n, keep: [42]}')" >/dev/null
    blocked 'a leftover image' as_stack docker image inspect "$left"
    as_stack docker image inspect "$kept" >/dev/null || fail 'an image of the project was deleted'
    as_stack docker rmi "$kept" >/dev/null
    for n in 40 41 42; do agent stack.fetch_image "$(fetch_input $n "$code/app:1")" >/dev/null; done
    agent stack.fetch_image "$(fetch_input 43 "$code/private/app:1" "$login")" >/dev/null
    dockerfile "FROM $base" 'CMD ["true"]'; agent stack.build "$(build_input 44 hostile "$own")" >/dev/null
    as_stack docker tag bulwarkcp/$app:r40 mine:1
    as_stack docker tag bulwarkcp/$app:r40 bulwarkcp/other:r1
    apply $app "$(project 43)" true "$volumes"
    install -d -o c_$app -g c_$app -m 700 $dumps
    for n in 41 42; do install -o c_$app -g c_$app -m 600 /dev/null $dumps/r$n.dump; done
    out=$(agent stack.prune "$(jq -nc --arg n $app '{name: $n, keep: [42]}')")
    equal 'images' "$(as_stack docker images --format '{{.Repository}}:{{.Tag}}' | grep -v postgres | sort | xargs)" "bulwarkcp/$app:r42 bulwarkcp/$app:r43 bulwarkcp/other:r1 mine:1"
    [[ -e $dumps/r42.dump && ! -e $dumps/r41.dump ]] || fail 'the wrong dump was deleted'
    (($(jq .freed <<<"$out") > 0)) || fail "freed: $out"
    agent stack.prune "$(jq -nc --arg n $app '{name: $n, keep: [42], forget_dumps: [42, 77]}')" >/dev/null
    [[ ! -e $dumps/r42.dump ]] || fail 'a forgotten dump is still there'
    as_stack docker image inspect bulwarkcp/$app:r42 >/dev/null || fail 'an image went with its dump'
    install -o c_$app -g c_$app -m 600 /dev/null $dumps/r42.dump
    # The database was deleted: no copy of its data stays, not even an unfinished one. The images do.
    install -o c_$app -g c_$app -m 600 /dev/null $dumps/part
    agent stack.prune "$(jq -nc --arg n $app '{name: $n, keep: [42], drop_dumps: true}')" >/dev/null
    equal 'dumps after the database was deleted' "$(find $dumps -type f)" ''
    as_stack docker image inspect bulwarkcp/$app:r42 >/dev/null || fail 'an image went with the dumps'
}

part_ports() {
    local compose port state=/etc/bulwarkcp/firewall/stacks/c_$app.json
    open_firewall
    says invalid 'name a port of the server' stack.apply "$(jq -nc --arg n $app '{name: $n, compose: "services: {a: {image: x, ports: [\"127.0.0.1::80\"]}}", start: false, limits: {memory_mb: 900, cpu_percent: 200, tasks: 500}}')"
    compose="$(printf 'services:\n  a:\n    image: bulwarkcp/%s:r50\n    user: "65532"\n    stop_grace_period: 0s\n    ports: ["127.0.0.1:18080:8080", "18081:8080", "127.0.0.1:18082:8080"]\n' $app)"
    ip -6 addr add 2001:db8:77::1/64 dev bcpapps0 nodad 2>/dev/null || true
    ip -n $stranger -6 addr add 2001:db8:77::5/64 dev bcpapps1 nodad 2>/dev/null || true
    agent stack.fetch_image "$(fetch_input 50 "$code/app:1")" >/dev/null
    apply $app "$compose" true
    wait_until curl -fsS http://127.0.0.1:18080/
    wait_until visit curl -fsS -m 5 http://$own_ip:18081/
    equal 'a public port' "$(visit curl -fsS -m 5 http://$own_ip:18081/)" one
    for port in 18080 18082; do blocked "port $port from outside" visit curl -fsS -m 5 "http://$own_ip:$port/"; done
    # Rootless Docker publishes only over IPv4 here, so other programs listen there.
    for port in 18080 18081; do
        python3 -c 'import http.server as h, socket, sys
class S(h.ThreadingHTTPServer): address_family = socket.AF_INET6
S.server_bind = lambda s: (s.socket.setsockopt(socket.IPPROTO_IPV6, socket.IPV6_V6ONLY, 1), s.socket.bind(s.server_address))
S(("::", int(sys.argv[1])), h.SimpleHTTPRequestHandler).serve_forever()' $port >/dev/null 2>&1 & echo $! >$work/six-$port.pid
        wait_until curl -fsS "http://[::1]:$port/"
    done
    visit curl -fsS -m 5 -o /dev/null 'http://[2001:db8:77::1]:18081/' || fail 'a public port is closed over IPv6'
    blocked 'a loopback port over IPv6' visit curl -fsS -m 5 'http://[2001:db8:77::1]:18080/'
    kill "$(<$work/six-18080.pid)" "$(<$work/six-18081.pid)"
    # An answer to a connection of this server may arrive at the same number.
    visit python3 -m http.server 18090 --directory /usr/share/doc >/dev/null 2>&1 & echo $! >$work/away.pid
    wait_until curl -fsS http://$code_ip:18090/
    nft insert rule inet bulwarkcp_local input iif != lo ct direction original meta l4proto tcp th dport 18095 reject # as for a port of a stack
    equal 'a connection from this port' "$(curl -sS -m 5 -o /dev/null -w '%{http_code}' --interface $own_ip --local-port 18095 http://$code_ip:18090/)" 200
    kill "$(<$work/away.pid)"
    apply $app "${compose/127.0.0.1:18082/18082}" true
    wait_until visit curl -fsS -m 5 http://$own_ip:18082/
    apply $app "$compose" true
    wait_until curl -fsS http://127.0.0.1:18082/
    blocked 'a port that is no longer public' visit curl -fsS -m 5 http://$own_ip:18082/
    # A state from an earlier version, which didn't know the difference.
    jq -c 'del(.loopback)' $state >$work/state
    cat $work/state >$state
    /usr/lib/bulwarkcp/bulwarkcp-agent setup >/dev/null 2>&1
    equal 'ports that setup has learned' "$(jq -c '[.loopback[].port] | sort | unique' $state)" '[18080,18082]'
    blocked 'a loopback port after an update' visit curl -fsS -m 5 http://$own_ip:18082/
}

part_delete() {
    local uid path build_uid
    dockerfile "FROM $base" 'CMD ["true"]'
    agent stack.build "$(build_input 60 hostile "$own")" >/dev/null
    build_uid=$(id -u b_$app)
    [[ -e $builds/$app.img ]] || fail 'there is no cache to delete'
    # What a crash can leave.
    touch $builds/$app.busy $builds/nosuchapp.img
    systemctl restart bulwarkcp-agent
    wait_until test ! -e $builds/$app.busy
    wait_until test ! -e $builds/nosuchapp.img
    [[ -e $builds/$app.img ]] || fail 'the sweep has deleted the cache of an app that exists'
    uid=$(id -u c_$app)
    agent stack.delete "$(stack $app)" >/dev/null
    agent stack.delete "$(stack $app)" >/dev/null
    for path in /srv/stacks/$app $builds/$app.img /etc/bulwarkcp/firewall/stacks/c_$app.json "/run/user/$uid"; do [[ ! -e $path ]] || fail "$path is still there"; done
    if grep -E "^[bc]_$app:" /etc/passwd /etc/group /etc/subuid /etc/subgid; then fail 'a user is still there'; fi
    if nft list table inet bulwarkcp_local | grep -E "\b($uid|$build_uid)\b"; then fail 'a rule is still there'; fi
    apply $app "$(project 1)" false
    agent stack.build "$(build_input 61 hostile "$own")" >/dev/null
    (($(id -u b_$app) > build_uid)) || fail 'a user number was used again'
}

if [[ $# -eq 0 ]]; then set -- build programs hostile network ends images bomb run volumes dump prune ports delete; fi
for part; do
    echo "== $part"
    began=$SECONDS
    "part_$part"
    echo "      $((SECONDS - began)) s"
done
echo 'apps: ok'
