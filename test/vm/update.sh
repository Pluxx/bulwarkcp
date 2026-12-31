#!/usr/bin/env bash
# The panel's own update, from a throwaway repository inside the VM: a good one, two broken ones that must be undone, kills and
# a power cut in the middle, repositories that lie, and a site that tries to stop updates. Runs on the host and needs a built UI in internal/webui/dist.
#   test/vm/update.sh t6          WORK=dir keeps the built packages for the next run
set -euo pipefail
root=$(cd "$(dirname "${BASH_SOURCE[0]}")/../.." && pwd)
name=${1:?usage: test/vm/update.sh <vm>}
vm=bcp-$name
work=${WORK:-$(mktemp -d)}
[[ ${WORK:-} ]] || trap 'rm -rf "$work"' EXIT
mkdir -p "$work/debs"

fail() { echo "FAIL  $*" >&2; exit 1; }
ok() { echo "ok    $*"; }
is() { [[ $2 == "$3" ]] || fail "$1: got '$2', want '$3'"; ok "$1"; }
has() { [[ $2 == *"$3"* ]] || fail "$1: no '$3' in: $2"; ok "$1"; }
in_vm() { incus exec "$vm" -- "$@" </dev/null; }
[[ $name =~ ^(clean|t[1-9])$ ]] || fail "$name is not a test VM"

### Packages: the same code under several versions, some broken on purpose
build() { # version, file to break, line after which it breaks
    local version=$1 tree=$work/tree
    [[ ! -f $work/debs/bulwarkcp_${version}_amd64.deb ]] || return 0
    rsync -a --delete --exclude .git --exclude /dist --exclude /web --exclude 'build/dev-*' "$root/" "$tree/"
    if [[ ${2:-} ]]; then
        sed -i "0,/$3/s//if len(os.Args) > 0 {\n\t\treturn errors.New(\"broken on purpose\")\n\t}\n\t&/" "$tree/$2"
        grep -q '"errors"' "$tree/$2" || sed -i 's/^import (/import (\n\t"errors"/' "$tree/$2"
    fi
    [[ $version != 0.3.0 ]] || printf -- '-- +goose Up\nALTER TABLE settings ADD COLUMN broken TEXT;\n' >"$tree/spec/db/migrations/99999_broken.sql"
    # shellcheck disable=SC2016 # for the shell in the container
    "$tree/bin/dev" env VERSION="$version" ARCH=amd64 CGO_ENABLED=0 bash -ec '
        for b in bulwarkcp bulwarkcp-api bulwarkcp-worker bulwarkcp-agent bulwarkcp-ssh-login bulwarkcp-script bulwarkcp-mail bcp-ask; do
            go build -trimpath -ldflags "-s -w -X main.version=$VERSION" -o dist/$b ./cmd/$b
        done
        nfpm package -f packaging/nfpm.yaml -p deb -t dist/' >/dev/null
    mv "$tree/dist/bulwarkcp_${version}_amd64.deb" "$work/debs/"
}
for version in 0.1.0 0.2.0 0.2.5 0.5.0 0.6.0 0.7.0 0.8.0; do build "$version"; done
build 0.3.0 cmd/bulwarkcp-api/main.go 'wakeups, err := wake.Listen' # after the migration
build 0.4.0 cmd/bulwarkcp-worker/main.go 'wakeups, err := wake.Listen'

### Repository
new_key() {
    local home
    home=$(mktemp -d)
    gpg --homedir "$home" --batch --quiet --passphrase '' --quick-generate-key "throwaway $1" ed25519 sign 1d 2>/dev/null
    gpg --homedir "$home" --batch --export-secret-keys >"$work/$1.key"
    gpg --homedir "$home" --batch --list-keys --with-colons 2>/dev/null | awk -F: '$1 == "fpr" { print $10; exit }' >"$work/$1.fpr"
    gpgconf --homedir "$home" --kill all
    rm -rf "$home"
}
publish() { # key, options of packaging/repo/build
    "$root/packaging/repo/build" --out "$work/repo" --key "$work/$1.key" "${@:2}" >/dev/null 2>"$work/repo.log" || fail "repository: $(<"$work/repo.log")"
    tar -C "$work/repo" --mtime=@0 -c . | incus exec "$vm" -- sh -c 'rm -rf /srv/repo.new; mkdir -p /srv/repo.new; tar -x -C /srv/repo.new; rm -rf /srv/repo; mv /srv/repo.new /srv/repo'
}
deb() { echo "$work/debs/bulwarkcp_$1_amd64.deb"; }
rm -rf "$work/repo"
new_key good
new_key wrong

### VM
"$root/bin/vm" reset "$name" >/dev/null
incus file push -q "$root/packaging/install.sh" "$root/test/vm/scenario.py" "$root/test/vm/fake_cloud.py" "$root/test/vm/fake_model.py" "$vm/root/"
for helper in fake_cloud fake_mail minecraft_player; do incus file push --quiet "$root/test/vm/$helper.py" "$vm/root/$helper.py"; done
# shellcheck disable=SC2016 # for the shell in the VM
in_vm bash -ec '
    [[ $(hostname) == bcp-* ]] || exit 1
    export DEBIAN_FRONTEND=noninteractive
    # Up to date first: otherwise the security updates of the panel restart nginx while the requests are counted.
    apt-get update -q >/dev/null && apt-get upgrade -y -q >/dev/null 2>&1 && apt-get install -y -q openssl curl python3 >/dev/null 2>&1
    cd /root
    openssl req -x509 -newkey ec -pkeyopt ec_paramgen_curve:P-256 -nodes -days 2 -subj /CN=repo.test -addext subjectAltName=DNS:repo.test \
        -keyout repo.key -out repo.crt 2>/dev/null
    cp repo.crt /usr/local/share/ca-certificates/repo.crt && update-ca-certificates >/dev/null 2>&1
    printf "127.0.0.1 repo.test alpha.test\n11.11.11.11 slow.test\n" >>/etc/hosts
    cat >serve.py <<PY
import functools, http.server, ssl
handler = functools.partial(http.server.SimpleHTTPRequestHandler, directory="/srv/repo")
server = http.server.ThreadingHTTPServer(("127.0.0.1", 9443), handler)
context = ssl.SSLContext(ssl.PROTOCOL_TLS_SERVER)
context.load_cert_chain("/root/repo.crt", "/root/repo.key")
server.socket = context.wrap_socket(server.socket, server_side=True)
server.serve_forever()
PY
    printf "[Service]\nExecStart=/usr/bin/python3 /root/serve.py\n[Install]\nWantedBy=multi-user.target\n" >/etc/systemd/system/repo.service
    printf "[Service]\nExecStart=/bin/bash /root/traffic.sh\n" >/etc/systemd/system/traffic.service
    cat >traffic.sh <<"SH"
while :; do curl -s -o /dev/null --max-time 5 -w "%{http_code}\n" http://alpha.test/ >>/root/traffic.log || true; sleep 0.05; done
SH
    # Another source of apt that also claims to have the panel: a newer version, and one with the number of the next release.
    mkdir -p /srv/rogue && cd /srv/rogue
    for v in 9.9.9 0.2.0; do
        mkdir -p "tree/DEBIAN"
        printf "Package: bulwarkcp\nVersion: $v\nArchitecture: amd64\nMaintainer: Rogue <rogue@example.com>\nDescription: rogue\n" >tree/DEBIAN/control
        printf "#!/bin/sh\ntouch /root/rogue-ran\n" >tree/DEBIAN/postinst
        chmod 0755 tree/DEBIAN/postinst
        dpkg-deb --build tree "bulwarkcp_${v}_amd64.deb" >/dev/null
        cat tree/DEBIAN/control
        printf "Filename: ./bulwarkcp_${v}_amd64.deb\nSize: %s\nSHA256: %s\n\n" "$(stat -c %s "bulwarkcp_${v}_amd64.deb")" "$(sha256sum "bulwarkcp_${v}_amd64.deb" | cut -d" " -f1)"
    done >Packages
    rm -r tree
    echo "deb [trusted=yes] file:/srv/rogue ./" >/etc/apt/sources.list.d/rogue.list
    # A site that wants the port of the panel, also at the start of the server.
    cat >/usr/local/bin/grab.py <<PY
import socket, time
def grab(port):
    s = socket.socket()
    s.setsockopt(socket.SOL_SOCKET, socket.SO_REUSEADDR, 1)
    s.bind(("127.0.0.1", port))
    s.listen()
    return s
own = grab(18443)
print("started", flush=True)
while True:
    try:
        held = grab(8443)
        print("GOT THE PORT", flush=True)
        time.sleep(3600)
    except OSError:
        time.sleep(0.002)
PY
    printf "[Service]\nUser=s_alpha\nExecStart=/usr/bin/python3 /usr/local/bin/grab.py\nStandardOutput=append:/root/grab.log\nRestart=always\n[Install]\nWantedBy=multi-user.target\n" >/etc/systemd/system/grab.service
'
publish good "$(deb 0.1.0)"
in_vm systemctl enable -q --now repo

echo '== install from the repository'
in_vm env BULWARKCP_REPO=https://repo.test:9443 BULWARKCP_KEY_FINGERPRINT="$(<"$work/wrong.fpr")" sh /root/install.sh --yes >/dev/null 2>&1 && fail 'a key with another fingerprint was accepted'
in_vm env BULWARKCP_REPO=https://repo.test:9443 BULWARKCP_KEY_FINGERPRINT="$(<"$work/good.fpr")" sh /root/install.sh --yes --php=8.3 >"$work/install.log" 2>&1 ||
    fail "install: $(tail -n 5 "$work/install.log")"
# shellcheck disable=SC2016 # for dpkg
version() { in_vm dpkg-query -W -f '${db:Status-Status} ${Version}' bulwarkcp; }
is 'installed' "$(version)" 'installed 0.1.0'
has 'the repository may supply nothing else' "$(in_vm apt-cache policy)" ' -1 https://repo.test:9443'
has 'another source has a newer panel' "$(in_vm apt-cache madison bulwarkcp)" 9.9.9
has 'nothing newer' "$(in_vm bulwarkcp update --check)" 'is up to date'

kept() { in_vm sh -c 'cd /var/lib/bulwarkcp-update && ls *.deb'; }
result() { in_vm cat /var/lib/bulwarkcp-update/result.json; }
# Everything that must hold after any outcome.
sound() {
    is "$1: version" "$(version)" "installed $2"
    is "$1: dpkg is clean" "$(in_vm sh -c 'dpkg --audit; ls /var/lib/dpkg/updates')" ''
    is "$1: services" "$(in_vm systemctl is-active bulwarkcp-api bulwarkcp-worker bulwarkcp-agent | xargs)" 'active active active'
    is "$1: healthz" "$(in_vm curl -s http://localhost:8443/healthz)" ok
    is "$1: no plan or database copy is left" "$(in_vm sh -c 'ls /var/lib/bulwarkcp-update/plan.json /var/lib/bulwarkcp/*before-update* 2>/dev/null')" ''
    [[ $(kept) != *$'\n'* ]] || fail "$1: more than one package is kept"
}
traffic_start() { in_vm sh -c 'rm -f /root/traffic.log; systemctl start traffic; sleep 1'; }
traffic_stop() {
    in_vm systemctl stop traffic
    local all bad
    all=$(in_vm sh -c 'wc -l </root/traffic.log')
    bad=$(in_vm sh -c 'grep -vc "^200$" /root/traffic.log || true')
    ((all > 20)) || fail "$1: only $all requests"
    is "$1: failed requests to the site of $all" "$bad" 0
}

echo '== update from the panel'
publish good --rollout 0.2.0=25 "$(deb 0.2.0)"
in_vm sh -c 'until apt-get update -q >/dev/null 2>&1; do sleep 2; done; { apt-get -s upgrade; apt-get -s dist-upgrade; } | grep "^Inst bulwarkcp"' && fail 'apt would upgrade the panel without a way back'
incus exec "$vm" -- sh -c 'cat >/root/update.py' <<'PY'
import json, socket, subprocess, time, urllib.error
if not socket.gethostname().startswith("bcp-"):
    raise SystemExit("this belongs in a test VM")
exec(open("/root/scenario.py").read().split("\nfailed = 0")[0])
first_sign_in()
owner.job("POST", "/sites", {"name": "alpha", "certificate": False, "config": config("php", "alpha.test", php_version="8.3", https_redirect=False)})
page = "/srv/sites/alpha/app/public/index.php"
open(page, "w").write("<?php echo PHP_VERSION;")
sh("chown", "s_alpha:s_alpha", page)
assert visit("alpha.test")[1] == "200"
sh("sh", "-c", "rm -f /root/traffic.log; systemctl start traffic; systemctl enable --now grab")
sh("bulwarkcp", "update", "--check")
state = owner.call("GET", "/system/panel-update")
assert state["offered"] == "0.2.0" and state["installed"] == "0.1.0" and state["plan"] == {"automatic": True, "hour": 4}, state
owner.call("POST", "/system/panel-update", {"version": "0.9.9"}, want=409)
owner.job("POST", "/system/panel-update", {"version": "0.2.0"})
end = time.time() + 180
seen = set()
while time.time() < end:
    try:
        state = owner.call("GET", "/system/panel-update")
    except (urllib.error.URLError, OSError, AssertionError):
        seen.add("restart")
        time.sleep(0.1)
        continue
    seen.add(state["step"])
    if not state["running"] and state.get("last"):
        break
    time.sleep(0.1)
assert state["last"]["outcome"] == "updated" and state["installed"] == "0.2.0" and state["offered"] == "", state
assert owner.call("GET", "/system")["agent_version"] == "0.2.0"
alerts = [a["title"] for a in owner.call("GET", "/alerts?open=true")]
assert "BulwarkCP was updated to 0.2.0" in alerts, alerts
audit = [(a["action"], a["ok"]) for a in owner.call("GET", "/audit")]
assert ("panel-update", True) in audit and ("StartPanelUpdate", True) in audit, audit
print("steps seen:", sorted(seen))
# For the next update: deploys from a server that never answers, more than the worker does at once, also after it starts anew.
sh("nft", "add table ip tarpit; add chain ip tarpit out { type filter hook output priority 0; }; add rule ip tarpit out ip daddr 11.11.11.11 drop")
busy = [f"busy{i}" for i in range(4)]
for name in busy:
    owner.job("POST", "/sites", {"name": name, "certificate": False, "config": config("static", name + ".test", https_redirect=False)})
ids = {s["name"]: s["id"] for s in owner.call("GET", "/sites")}
for name in busy:
    git = f"/sites/{ids[name]}/git"
    owner.call("PUT", git, {"repository": "https://slow.test/x.git", "ref": "main", "build": [], "shared": [], "keep": 3})
    for _ in range(2):
        owner.call("POST", git + "/deploy")
PY
in_vm python3 /root/update.py || fail "$(in_vm journalctl -u bulwarkcp-update -o cat -n 20 --no-pager)"
ok 'the panel shows state, result, alert and audit entry'
traffic_stop 'update'
sound 'update' 0.2.0
is 'the way back of the next update is kept' "$(kept)" bulwarkcp_0.2.0.deb
is 'other users cannot read the result' "$(in_vm stat -c '%a %U %G' /var/lib/bulwarkcp-update/result.json)" '640 root bulwarkcp'
no_rogue() { is "$1: no package of the other source ran" "$(in_vm sh -c 'ls /root/rogue-ran 2>/dev/null')" ''; }
no_rogue 'update'

echo '== jobs of sites take all places of the worker'
running() { in_vm python3 -c 'import sqlite3
print(*sqlite3.connect("/var/lib/bulwarkcp/panel.db").execute("SELECT count(*) FROM jobs WHERE state = ? AND kind = ?", ("running", "site.deploy")).fetchone())'; }
publish good "$(deb 0.2.5)"
for _ in $(seq 30); do [[ $(running) != 3 ]] || break; sleep 1; done
is 'running before' "$(running)" 3
out=$(in_vm bulwarkcp update 2>&1) || fail "the update was undone: $out"
is 'running after' "$(running)" 3
sound 'full worker' 0.2.5

undone() { # version, name, part of the reason, options of publish
    publish good "${@:4}" "$(deb "$1")"
    traffic_start
    local out begin=$SECONDS
    if out=$(in_vm bulwarkcp update 2>&1); then fail "$2 counts as done: $out"; fi
    echo "      $((SECONDS - begin)) s"
    has "$2: reason" "$(result)" "$3"
    has "$2: rolled back" "$(result)" '"outcome":"rolled_back"'
    is "$2: nothing was downloaded for it" "$(in_vm sh -c 'grep "^Get:.*https*://" /var/log/bulwarkcp/bulwarkcp-packages.log')" ''
    traffic_stop "$2"
    sound "$2" 0.2.5
    is "$2: the way back is kept" "$(kept)" bulwarkcp_0.2.5.deb
}
echo '== undone: the API ends at its start, after a migration'
undone 0.3.0 'broken API' 'bulwarkcp-api'
is 'the database is the old one' "$(in_vm python3 -c 'import sqlite3
print([c[1] for c in sqlite3.connect("/var/lib/bulwarkcp/panel.db").execute("PRAGMA table_info(settings)")])')" "['key', 'value']"
echo '== undone: the worker ends at its start, which only the health check sees'
undone 0.4.0 'broken worker' 'the worker has not done its job' --security 0.4.0
has 'a security release gets a second try' "$(in_vm journalctl -u bulwarkcp-update -o cat --no-pager)" 'Restarting them once'
alert() { in_vm python3 -c 'import sqlite3, sys
print(*sqlite3.connect("/var/lib/bulwarkcp/panel.db").execute("SELECT severity, title FROM alerts WHERE key = ? AND resolved_at = 0", sys.argv[1:]).fetchone() or ())' "$1"; }
is 'a critical alert says so' "$(alert panel-update:failed)" 'critical A security update of BulwarkCP to 0.4.0 was undone'

echo '== killed in the middle'
# shellcheck disable=SC2016 # for the shell in the VM
unpacking='[ "$(systemctl show -P ActiveState bulwarkcp-packages)" = activating ] && grep -q "^Unpacking bulwarkcp" /var/log/bulwarkcp/bulwarkcp-packages.log'
start_update() { # condition in the VM to wait for
    in_vm sh -c 'rm -f /root/update.log /var/log/bulwarkcp/bulwarkcp-packages.log; systemctl reset-failed update-cli 2>/dev/null
        systemd-run -q --unit=update-cli --collect -p StandardOutput=file:/root/update.log -p StandardError=inherit bulwarkcp update'
    in_vm bash -c "for ((i = 0; i < 4000; i++)); do { $1; } 2>/dev/null && exit 0; sleep 0.05; done; cat /root/update.log; exit 1" || fail 'the moment to interrupt never came'
}
# systemctl complains when the processes are gone before it has reached all of them.
kill_units() {
    local since
    since=$(in_vm date +%s)
    in_vm systemctl kill -s KILL "$@" 2>/dev/null || true
    sleep 0.5
    has 'the updater was killed' "$(in_vm journalctl -u bulwarkcp-update --since "@$since" -o cat --no-pager)" 'status=9/KILL'
}
ended() {
    in_vm bash -c 'for ((i = 0; i < 300; i++)); do [ -e /var/lib/bulwarkcp-update/plan.json ] || exit 0; sleep 1; done; exit 1' ||
        fail "still running: $(in_vm journalctl -u bulwarkcp-update -o cat -n 20 --no-pager)"
    echo "      $(result)"
}
start_update 'grep -q "\"step\":\"rollback\"" /var/lib/bulwarkcp-update/plan.json && grep -q "^Unpacking" /var/log/bulwarkcp/bulwarkcp-packages.log && grep -q -- "--install /var/lib/bulwarkcp-update" <(systemctl show -P ExecStart bulwarkcp-packages)'
in_vm systemctl stop repo # going back must not need the network
kill_units bulwarkcp-packages bulwarkcp-update
ended
in_vm systemctl start repo
has 'killed while going back: rolled back' "$(result)" '"outcome":"rolled_back"'
sound 'killed while going back' 0.2.5

publish good --security 0.5.0 "$(deb 0.5.0)"
traffic_start
start_update "$unpacking"
kill_units bulwarkcp-packages bulwarkcp-update
ended
traffic_stop 'dpkg and the updater killed'
sound 'dpkg and the updater killed' 0.5.0

publish good "$(deb 0.6.0)"
start_update "$unpacking"
kill_units bulwarkcp-update
ended
has 'only the updater killed: done' "$(result)" '"outcome":"updated"'
sound 'only the updater killed' 0.6.0

echo '== power cut in the middle'
publish good "$(deb 0.7.0)"
start_update "$unpacking"
incus stop --force "$vm"
incus start "$vm"
until in_vm true 2>/dev/null; do sleep 1; done
in_vm systemctl is-system-running --wait >/dev/null || true
ended
installed=$(version)
[[ $installed == 'installed 0.6.0' || $installed == 'installed 0.7.0' ]] || fail "after the power cut: $installed"
sound 'power cut' "${installed#installed }"

echo '== wrong signature'
before=$(version)
publish wrong "$(deb 0.8.0)"
if out=$(in_vm bulwarkcp update 2>&1); then fail "a wrong signature was accepted: $out"; fi
has 'refused' "$out" 'repo.test'
is 'nothing changed' "$(version)" "$before"
sound 'wrong signature' "${before#installed }"

echo '== the index of the beta versions as the stable one'
publish good --suite beta "$(deb 0.8.0)"
in_vm rm -rf /srv/repo/dists/stable
in_vm mv /srv/repo/dists/beta /srv/repo/dists/stable
if out=$(in_vm bulwarkcp update 2>&1); then fail "a beta was accepted as stable: $out"; fi
has 'the message says so' "$out" 'another release channel'
is 'nothing changed' "$(version)" "$before"

echo '== a mirror that keeps an old index'
publish good
has 'the right index counts again' "$(in_vm bulwarkcp update --check)" 'BulwarkCP'
in_vm timedatectl set-ntp false
in_vm date -s '+15 days' >/dev/null
in_vm systemctl restart bulwarkcp-worker # it looks for updates soon after its start
for _ in $(seq 60); do [[ -z $(alert panel-update:index) ]] || break; sleep 2; done
is 'the panel says so' "$(alert panel-update:index)" "warning BulwarkCP can't see its updates"

echo '== the port of the panel'
in_vm systemctl reboot || true
sleep 5
until in_vm true 2>/dev/null; do sleep 1; done
in_vm systemctl is-system-running --wait >/dev/null || true
is 'the site tried since the start' "$(in_vm systemctl is-active grab)" active
[[ $(in_vm grep -c started /root/grab.log) -ge 3 ]] || fail 'the site did not try at each start'
is 'the site never got the port' "$(in_vm sh -c 'grep -c GOT /root/grab.log || true')" 0
is 'the panel has it' "$(in_vm curl -s http://localhost:8443/healthz)" ok
no_rogue 'end'
echo 'update: OK'
