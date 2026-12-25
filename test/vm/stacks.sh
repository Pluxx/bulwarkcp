#!/usr/bin/env bash
# Docker stacks: isolation, source IP, limits, delete. Runs as root inside a disposable VM. Takes about three minutes.
set -euo pipefail
source "$(dirname "$0")/fixture.sh"

one=bcptesta two=bcptestb busybox=busybox:1.38.0-musl
visitor=bcptestvisitor visitor_ip=10.99.7.2 # a network namespace that plays another machine

component docker docker
DEBIAN_FRONTEND=noninteractive apt-get install -y -q jq python3 apparmor >/dev/null # the VM image lacks it, servers have it
[[ ! -e /proc/sys/kernel/apparmor_restrict_unprivileged_userns ]] || sysctl -qw kernel.apparmor_restrict_unprivileged_userns=1 # what a normal Ubuntu 24.04 server has

equal() { [[ $2 == "$3" ]] || fail "$1: got '$2', want '$3'"; }
blocked() { local what=$1; shift; if "$@" >/dev/null 2>&1; then fail "$what is possible"; fi; }
wait_until() { local i; for ((i = 0; i < 120; i++)); do if "$@" >/dev/null 2>&1; then return 0; fi; sleep 1; done; fail "timeout: $*"; }
stack() { jq -nc --arg name "$1" '{name: $name}'; }
input() { # name compose memory start
    jq -nc --arg n "$1" --arg c "$2" --argjson m "$3" --argjson s "$4" --arg secret "$secret" \
        '{name: $n, compose: $c, start: $s, limits: {memory_mb: $m, cpu_percent: 80, tasks: 300}, env: [{name: "SECRET", value: $secret}]}'
}
apply() { agent stack.apply "$(input "$@")" >/dev/null; }
status() { agent stack.status "$(stack "$1")"; }
control() { agent stack.control "$(jq -nc --arg n "$1" --arg a "$2" '{name: $n, action: $a}')" >/dev/null; }
logs() { agent stack.logs "$(jq -nc --arg n "$1" '{name: $n, lines: 500}')" | jq -r '.lines[]'; }
inside() { # service, command: runs in the first stack
    agent stack.exec "$(jq -nc --arg n "$one" --arg s "$1" '{name: $n, service: $s, command: $ARGS.positional}' --args -- "${@:2}")" | jq -r '.lines[]'
}
as_stack() { runuser -u "c_$1" -- env HOME="/srv/stacks/$1" DOCKER_HOST="unix:///run/user/$(id -u "c_$2")/docker.sock" "${@:3}"; }

cleanup() {
    agentcall stack.delete "$(stack $one)" </dev/null >/dev/null 2>&1 || true
    agentcall stack.delete "$(stack $two)" </dev/null >/dev/null 2>&1 || true
    ip netns del $visitor 2>/dev/null || true
    [[ -z ${loopback:-} ]] || kill "$loopback" 2>/dev/null || true
}
trap cleanup EXIT
secret=x
cleanup

# shellcheck disable=SC2016 # Compose fills this in, not the shell
web='services:
  web:
    image: '$busybox'
    init: true
    restart: always
    command: [sh, -c, "mkdir -p /www; echo hello > /www/index.html; exec httpd -f -vv -p 80 -h /www"]
    environment: {SECRET: "${SECRET}"}
    ports: ["18081:80", "127.0.0.1:18082:80"]
    volumes: ["data:/data", "./shared:/shared"]
  udp:
    image: '$busybox'
    init: true
    command: [udpsvd, -vE, "0", "9000", cat]
    ports: ["18083:9000/udp"]
volumes: {data: }'
kuma='services:
  kuma:
    image: louislam/uptime-kuma:2.5.13
    restart: unless-stopped
    ports: ["13001:3001"]
    volumes: ["data:/app/data"]
volumes: {data: }'

echo '== apply'
refused not_found stack.status "$(stack $one)"
refused invalid stack.apply "$(input $one "$web" 64 true)"
# shellcheck disable=SC2016
secret='a\b"c$d ${HOME} $$ #e '"'f"
apply $one "$web" 512 false
equal 'containers without start' "$(status $one | jq '.containers | length')" 0
apply $one "$web" 512 true
apply $two "$kuma" 768 true
ids=$(status $one | jq -c '[.containers[].id] | sort')
apply $one "$web" 512 true
equal 'containers after the same input again' "$(status $one | jq -c '[.containers[].id] | sort')" "$ids"
refused invalid stack.apply "$(input $one "${web/data:\/data/missing:\/data}" 512 true)"
refused invalid stack.apply "$(input $one "${web/restart: always/privileged: true}" 512 true)"
grep -q 'data:/data' /srv/stacks/$one/compose.yaml || fail 'a refused project replaced the running one'
equal 'a variable with special characters' "$(inside web printenv SECRET)" "$secret"

echo '== isolation'
blocked "reading the other stack's folder" runuser -u c_$one -- ls /srv/stacks/$two
blocked "using the other stack's Docker" as_stack $one $two docker ps
equal 'containers of the first daemon' "$(as_stack $one $one docker ps --format '{{.Names}}' | sort | xargs)" "$one-udp-1 $one-web-1"
equal 'containers of the second daemon' "$(as_stack $two $two docker ps --format '{{.Names}}')" "$two-kuma-1"
equal '.env' "$(stat -c '%a %U' /srv/stacks/$one/.env)" "600 c_$one"
inside web touch /shared/mark >/dev/null
equal 'root of the container, seen from outside' "$(stat -c %U /srv/stacks/$one/shared/mark)" c_$one
equal 'no-new-privileges' "$(inside web grep NoNewPrivs /proc/self/status | tr -dc 01)" 1
python3 -m http.server 18099 --bind 127.0.0.1 --directory /usr/share/doc >/dev/null 2>&1 &
loopback=$!
address=$(ip -4 route get 1.1.1.1 | grep -oP 'src \K\S+')
gateway=$(ip -4 route get 1.1.1.1 | grep -oP 'via \K\S+')
wait_until curl -fs http://127.0.0.1:18099/
for target in 127.0.0.1 "$address" "$gateway" 10.0.2.2 172.17.0.1; do
    blocked "a container reaching the server's loopback through $target" \
        as_stack $one $one docker exec $one-web-1 wget -q -T 2 -O /dev/null "http://$target:18099/"
done

echo '== network'
wait_until curl -fsS "http://$address:13001/"
ip netns add $visitor
ip link add bcptest0 type veth peer name bcptest1 netns $visitor
ip addr add 10.99.7.1/24 dev bcptest0
ip link set bcptest0 up
ip -n $visitor addr add $visitor_ip/24 dev bcptest1
ip -n $visitor link set bcptest1 up
ip -n $visitor route add default via 10.99.7.1
visit() { ip netns exec $visitor "$@"; }
equal 'the page for a visitor' "$(visit curl -fsS --max-time 5 "http://$address:18081/")" hello
equal 'the port on loopback' "$(curl -fsS --max-time 5 http://127.0.0.1:18082/)" hello
blocked 'reaching a loopback port from outside' visit curl -fsS --max-time 5 "http://$address:18082/"
equal 'the UDP answer for a visitor' "$(visit python3 -c '
import socket, sys
s = socket.socket(socket.AF_INET, socket.SOCK_DGRAM)
s.settimeout(3)
s.sendto(b"ping", (sys.argv[1], 18083))
print(s.recv(100).decode())' "$address")" ping
lines=$(logs $one) # not in a pipe: "grep -q" ends early, which pipefail takes for an error
grep -q "^web.*$visitor_ip" <<<"$lines" || fail 'the TCP server does not see the IP of the visitor'
grep -q "^udp.*$visitor_ip" <<<"$lines" || fail 'the UDP server does not see the IP of the visitor'

echo '== limits'
slice=user-$(id -u c_$one).slice
cgroup=/sys/fs/cgroup/user.slice/$slice
equal 'memory, CPU and tasks' "$(cat "$cgroup/memory.max" "$cgroup/cpu.max" "$cgroup/pids.max" | xargs)" "$((512 << 20)) 80000 100000 300"
grep -q "/$slice/" "/proc/$(as_stack $one $one docker inspect -f '{{.State.Pid}}' $one-web-1)/cgroup" || fail 'the container is outside the slice'
refused failed stack.exec "$(jq -nc --arg n $one '{name: $n, service: "web", command: ["sh", "-c", "x=x; while :; do x=$x$x; done"]}')"
(($(grep -oP '^oom_kill \K.*' "$cgroup/memory.events") > 0)) || fail 'the memory limit killed nothing'
wait_until curl -fsS --max-time 2 "http://$address:13001/"
memory=$(status $one | jq .memory)
((memory > 0 && memory <= 512 << 20)) || fail "memory in status: $memory"
apply $one "$web" 400 true
equal 'the changed memory limit' "$(cat "$cgroup/memory.max")" $((400 << 20))

echo '== control'
control $one stop
equal 'states after stop' "$(status $one | jq -r '[.containers[].state] | unique | join(" ")')" exited
as_stack $one $one systemctl --version >/dev/null
runuser -u c_$one -- env XDG_RUNTIME_DIR="/run/user/$(id -u c_$one)" systemctl --user restart bulwarkcp-docker
sleep 3
equal 'states after Docker restarted' "$(status $one | jq -r '[.containers[].state] | unique | join(" ")')" exited
control $one start
control $one restart
control $one pull
equal 'states after start' "$(status $one | jq -r '[.containers[].state] | unique | join(" ")')" running

echo '== hostile project'
home=/srv/stacks/$one
service() { printf 'services:\n  %s: {image: "%s", init: true, restart: unless-stopped, command: [sh, -c, "%s"], volumes: ["%s"]%s}\n' "$@"; }
refused invalid stack.apply "$(input $one "$(service a $busybox 'sleep 1d' './d:/d", "./d/x:/x' '')" 512 true)"
apply $one "$(service a $busybox 'ln -s .. /d/x; sleep 1d' ./d:/d '')" 512 true
wait_until test -L $home/d/x
refused failed stack.apply "$(input $one "$(service b $busybox 'sleep 1d' ./d/x:/x '')" 512 true)"
[[ -z $(as_stack $one $one docker ps -q) ]] || fail 'a container of the old version can still change the path'
runuser -u c_$one -- mkdir -p $home/.docker/cli-plugins $home/.config/systemd/user/bulwarkcp-docker.service.d $home/.config/environment.d
printf '#!/bin/sh\ntouch %s/planted-plugin\n' $home >$home/.docker/cli-plugins/docker-compose
chmod 755 $home/.docker/cli-plugins/docker-compose
printf '[Service]\nExecStartPre=/usr/bin/touch %s/planted-unit\n' $home >$home/.config/systemd/user/bulwarkcp-docker.service.d/x.conf
echo PLANTED=1 >$home/.config/environment.d/x.conf
systemctl restart "user@$(id -u c_$one).service"
refused failed stack.apply "$(input $one "$(service a $busybox 'sleep 1d' ./e:/e ', ports: ["18099:80"]')" 512 true)" # held by $loopback
apply $one "$(service a $busybox 'sleep 1d' ./e:/e ', ports: ["18098:80"]')" 512 true
for path in $home/planted-plugin $home/planted-unit; do [[ ! -e $path ]] || fail "$path: a file in the home folder ran on the server"; done
if grep -qz PLANTED "/proc/$(pgrep -u c_$one -x dockerd)/environ"; then fail 'Docker got a variable from the home folder'; fi
version() { cat $home/compose.yaml "$(grep -rl --include=c_$one.json . /etc/bulwarkcp 2>/dev/null)"; }
saved=$(version)
refused conflict stack.apply "$(input $one "$(service z $busybox 'sleep 1d' ./e:/e ', ports: ["13001:80"]')" 512 true)" # of the other stack
equal 'files and ports after a refused port' "$(version)" "$saved"
refused invalid stack.apply "$(input $one "$(service z $busybox 'sleep 1d' missing:/e ', ports: ["18097:80"]')" 512 true)"
equal 'files and ports after a refused project' "$(version)" "$saved"
equal 'swap' "$(cat "$cgroup/memory.swap.max")" 0
equal 'a line for stdin' "$(agent stack.exec "$(jq -nc --arg n $one '{name: $n, service: "a", command: ["cat"], input: "hello"}')" | jq -r '.lines[]')" hello
blocked 'a crontab for the stack user' runuser -u c_$one -- sh -c 'echo "* * * * * true" | crontab -'
if [[ -e /etc/ssh/sshd_config.d/50-bulwarkcp.conf ]]; then
    settings=$(sshd -T -C user=c_$one,host=x,addr=1.2.3.4)
    grep -qx 'authorizedkeysfile none' <<<"$settings" || fail 'the stack user can sign in with keys'
fi

echo '== YAML that two readers could understand differently'
hostile=('"\x70rivileged": true' '? privileged\n    : true' '!!str privileged: true' '<<: {privileged: true}' 'privileged: yes' 'Privileged: true' 'privileged: &a true'
    'ports: [22:22]' 'ports: [0x4001:80]' 'ports: ["0o40001:80"]' 'ports: [{target: 80, published: 1_8099}]' 'x: 1\r    privileged: true' 'privileged:\u2028 true'
    'volumes: ["v:/etc:nocopy"]' 'volumes: ["v:/etc"]' 'volumes: ["C:/x:/y"]' 'volumes: ["./e:/e:ro,exec"]' 'image: x'
    'extends: {file: /etc/hostname, service: x}' 'env_file: /etc/passwd' 'label_file: /etc/passwd')
for text in "${hostile[@]}"; do
    refused invalid stack.apply "$(input $one "$(printf 'services:\n  a:\n    image: %s\n    %b\nvolumes: {v: }\n' $busybox "$text")" 512 true)"
done
refused invalid stack.apply "$(input $one "$(printf 'include: [/etc/hostname]\nservices: {a: {image: %s}}\n' $busybox)" 512 true)"
refused invalid stack.apply "$(input $one "$(printf 'services: {a: {image: %s}}\n---\nservices: {a: {privileged: true}}\n' $busybox)" 512 true)"
equal 'files and ports after refused projects' "$(version)" "$saved"

echo '== delete'
uid=$(id -u c_$one) sub=$(grep "^c_$one:" /etc/subuid | cut -d: -f2)
if [[ -d /var/spool/cron/crontabs ]]; then install -o c_$one -g crontab -m 600 /dev/null /var/spool/cron/crontabs/c_$one; fi
for path in /tmp /var/tmp /dev/shm; do runuser -u c_$one -- mkdir -p "$path/bcptestleft/x"; done
agent stack.delete "$(stack $one)" >/dev/null
agent stack.delete "$(stack $one)" >/dev/null
if id c_$one >/dev/null 2>&1; then fail 'the user is still there'; fi
if getent group c_$one >/dev/null; then fail 'the group is still there'; fi
if grep -s "c_$one" /etc/subuid /etc/subgid; then fail 'the sub-IDs are still there'; fi
for path in /srv/stacks/$one "/run/user/$uid" "/etc/systemd/system/user-$uid.slice.d" /etc/bulwarkcp/stacks/c_$one /var/lib/systemd/linger/c_$one; do
    [[ ! -e $path ]] || fail "$path is still there"
done
left=$(find / -xdev \( -uid "$uid" -o -uid +$((sub - 1)) -uid -$((sub + 65536)) \) -print -quit 2>/dev/null)
[[ -z $left ]] || fail "a file is left: $left"
left=$(ps -eo uid=,args= | awk -v u="$uid" -v s="$sub" '$1 == u || ($1 >= s && $1 < s + 65536)')
[[ -z $left ]] || fail "a process is left: $left"
curl -fsS --max-time 5 "http://$address:13001/" >/dev/null || fail 'the other stack was hit'
refused not_found stack.logs "$(jq -nc --arg n $one '{name: $n, lines: 1}')"
for path in "/etc/systemd/system/user@$uid.service.d" /var/spool/cron/crontabs/c_$one /dev/shm/bcptestleft; do [[ ! -e $path ]] || fail "$path is still there"; done
if grep -qx c_$one /etc/cron.deny; then fail 'the user is still in cron.deny'; fi
apply $one "$web" 512 false
(($(id -u c_$one) > uid)) || fail 'a user number was used again'
echo 'stacks: ok'
