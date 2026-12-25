#!/usr/bin/env bash
# A package upgrade outlives its caller, the agent and a re-exec of systemd; the next operation waits for it, and repairs an
# interrupted dpkg first. Upgrades glibc, systemd and vim for real. Runs as root inside a disposable VM.
set -euo pipefail
source "$(dirname "$0")/fixture.sh"

unit=bulwarkcp-packages.service
log=/tmp/apt-scenario.log
until_() { local i; for ((i = 0; i < ${LIMIT:-300}; i++)); do if "$@"; then return 0; fi; sleep 0.1; done; return 1; }
state() { systemctl show -P ActiveState $unit 2>/dev/null || true; }
upgrading() { [[ $(state) == activating && $(systemctl show -p ExecStart $unit) == *' upgrade'* ]]; }
unpacking() { upgrading && grep -q '^Unpacking' /var/log/bulwarkcp/bulwarkcp-packages.log; }
ended() { [[ $(state) =~ ^(inactive|failed)$ ]]; }
answers() { agentcall package.list '{}' </dev/null >/dev/null 2>&1; }
clean() { [[ -z $(dpkg --audit) && -z $(find /var/lib/dpkg/updates -type f) ]]; }
newest() { ! apt-get -s --with-new-pkgs upgrade | grep -E '^Inst (libc6|systemd|vim-runtime) ' >/dev/null; }
older() { # the packages of a source, one version back
    dpkg-query -W -f '${source:Package} ${Package}\n' | awk -v s="$1" '$1 == s {print $2}' | while read -r p; do
        echo "$p=$(apt-cache madison "$p" | awk -F'|' -v now="$(dpkg-query -W -f '${Version}' "$p")" '{gsub(/ /, "", $2)} $2 != now {print $2; exit}')"
    done
}
downgrade() {
    local packages
    mapfile -t packages < <(for source in "$@"; do older "$source"; done)
    DEBIAN_FRONTEND=noninteractive NEEDRESTART_MODE=l apt-get install -y -q --allow-downgrades -- "${packages[@]}" >/tmp/downgrade.log 2>&1 ||
        fail "downgrade: $(tail -n 5 /tmp/downgrade.log)"
    if newest; then fail 'nothing to upgrade'; fi
}
start() { agentcall package.upgrade '{"security_only":false}' </dev/null >$log 2>&1 & caller=$!; LIMIT=1200 until_ "$1" || fail "no upgrade: $(tail -n 5 $log)"; }
same() { [[ $(systemctl show -P MainPID $unit) == "$pid" ]] || fail "$1 ended the upgrade"; }

clean || fail 'dpkg is not clean before the test'
echo '== cancel, agent restart, agent crash and daemon-reexec during one upgrade'
downgrade glibc systemd vim
start upgrading
pid=$(systemctl show -P MainPID $unit)
kill $caller; wait $caller 2>/dev/null || true
same 'the cancellation'
begin=$(date +%s%N)
systemctl restart bulwarkcp-agent
took=$((($(date +%s%N) - begin) / 1000000))
((took < 5000)) || fail "the agent needed $took ms to restart"
echo "agent restart: $took ms"
same 'the agent restart'
systemctl kill -s KILL bulwarkcp-agent
same 'the agent crash'
systemctl daemon-reexec
same 'daemon-reexec'

echo '== the next operation waits for it'
until_ test -S /run/bulwarkcp/agent.sock
until_ systemctl is-active -q bulwarkcp-agent
upgrading || fail 'the upgrade was over too early to test anything'
sleep 0.5
agentcall package.upgrade '{"security_only":false}' </dev/null >$log 2>&1 || fail "the next operation: $(tail -n 5 $log)"
grep -q 'Waiting for work' $log || fail "it did not say that it waits: $(head -n 5 $log)"
newest || fail 'not everything is upgraded'
clean || fail 'dpkg was interrupted'

echo '== an operation that is cut off by a restart says so'
downgrade vim
start upgrading
systemctl restart bulwarkcp-agent
if wait $caller; then fail 'the cut off operation counts as done'; fi
LIMIT=1200 until_ ended
until_ answers || fail 'the agent does not answer'
newest && clean || fail 'the upgrade did not run to its end'

echo '== an interrupted dpkg is repaired first'
downgrade systemd vim
start unpacking
systemctl kill -s KILL $unit
wait $caller && fail 'a killed upgrade counts as done'
if clean; then fail 'the kill interrupted nothing'; fi
if apt-get -y install vim >/dev/null 2>&1; then echo '(apt would have managed alone)'; fi
agentcall package.upgrade '{"security_only":false}' </dev/null >$log 2>&1 || fail "after the interruption: $(tail -n 5 $log)"
grep -q 'interrupted. Finishing it with dpkg --configure -a' $log || fail "nothing about the repair: $(head -n 5 $log)"
newest || fail 'not everything is upgraded'
clean || fail 'still broken'
agentcall package.list '{"refresh":true}' </dev/null >$log 2>&1 || fail 'the list'
if grep -q interrupted $log; then fail 'it repairs what is not broken'; fi
echo 'apt: OK'
