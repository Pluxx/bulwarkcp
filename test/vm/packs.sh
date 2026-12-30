#!/usr/bin/env bash
# Optional packages, from a throwaway repository and from files: what a pack may reach, broken updates, removal. Runs on the host.
#   test/vm/packs.sh t3 dist/bulwarkcp_1.2.3_amd64.deb dist/bulwarkcp-pack-llm_0.1.0_amd64.deb agentcall
# agentcall: bin/dev go build -o dist/agentcall ./tools/agentcall
set -euo pipefail
umask 022 # for the folders in the packages
root=$(cd "$(dirname "${BASH_SOURCE[0]}")/../.." && pwd)
(($# == 4)) || { sed -n 3,4p "$0" >&2; exit 1; }
name=$1 panel=$2 pack=$3 agentcall=$4
[[ $name =~ ^(test|test-ram|test-2604|test-debian|test-debian-ram|clean|debian|t[1-9])$ ]] || { echo "$name is not a test VM" >&2; exit 1; }
vm=bcp-$name
work=$(mktemp -d)
trap 'rm -rf "$work"' EXIT
in_vm() { incus exec "$vm" -- "$@" </dev/null; }

### Variants of the pack
version=$(dpkg-deb -f "$pack" Version)
[[ $version == 0.1.0 ]] || { echo 'this test changes 0.1.0 inside the program; adapt it' >&2; exit 1; }
variant() { # version, protocol, command that changes the tree
    local tree=$work/tree folder=usr/lib/bulwarkcp/packs/llm
    rm -rf "$tree"
    dpkg-deb -R "$pack" "$tree"
    sed -i "s/^Version: .*/Version: $1/; s/^Bulwarkcp-Protocol: .*/Bulwarkcp-Protocol: $2/" "$tree/DEBIAN/control"
    sed -i "s/\"version\": \"0.1.0\"/\"version\": \"$1\"/; s/\"protocol\": 1/\"protocol\": $2/" "$tree/$folder/manifest.json"
    (cd "$tree" && eval "${3:-:}")
    dpkg-deb --root-owner-group -Zgzip --build "$tree" "$work/${4:-llm-$1.deb}" >/dev/null
}
program=usr/lib/bulwarkcp/packs/llm/bulwarkcp-pack-llm
variant 0.1.1 1 "LC_ALL=C sed -i 's/0\\.1\\.0/0.1.1/g' $program"
variant 0.2.0 1 "printf '#!/bin/sh\nexit 1\n' >$program" # it doesn't answer
variant 0.3.0 1                                          # it says that it is 0.1.0
variant 0.4.0 99
variant 0.5.0 1 "printf '#!/bin/sh\ntouch /root/script-ran\n' >DEBIAN/postinst; chmod 755 DEBIAN/postinst" script.deb
variant 0.5.0 1 "chmod 4755 $program" setuid.deb
variant 0.5.0 1 "mkdir -p etc/cron.d; echo x >etc/cron.d/x" outside.deb
variant 0.5.0 1 "ln -s /etc/shadow usr/lib/bulwarkcp/packs/llm/x" link.deb
cp "$pack" "$work/llm-0.1.0.deb"

### Repository
gpg --homedir "$work" --batch --quiet --passphrase '' --quick-generate-key throwaway ed25519 sign 1d 2>/dev/null
gpg --homedir "$work" --batch --export-secret-keys >"$work/key"
fingerprint=$(gpg --homedir "$work" --batch --list-keys --with-colons 2>/dev/null | awk -F: '$1 == "fpr" { print $10; exit }')
gpgconf --homedir "$work" --kill all
publish() {
    mkdir -p "$work/in"
    local deb copies=()
    for deb; do # as they are called when they are released
        copies+=("$work/in/$(dpkg-deb -f "$deb" Package)_$(dpkg-deb -f "$deb" Version)_amd64.deb")
        cp "$deb" "${copies[-1]}"
    done
    "$root/packaging/repo/build" --out "$work/repo" --key "$work/key" "${copies[@]}" >/dev/null
    tar -C "$work/repo" --mtime=@0 -c . | incus exec "$vm" -- sh -c 'rm -rf /srv/repo; mkdir -p /srv/repo; tar -x -C /srv/repo'
}

### VM
"$root/bin/vm" reset "$name" >/dev/null
in_vm install -d /root/packs
incus file push -q "$work"/*.deb "$vm/root/packs/"
incus file push -q "$root/packaging/install.sh" "$root/test/vm/fixture.sh" "$root/test/vm/packs_inside.sh" "$vm/root/"
incus file push -q -p --mode 0755 "$agentcall" "$vm/usr/local/lib/agentcall"
# shellcheck disable=SC2016 # for the shell in the VM; the agent talks only to the panel's user
printf '#!/bin/sh\nexec setpriv --reuid bulwarkcp --regid bulwarkcp --clear-groups /usr/local/lib/agentcall "$@"\n' |
    incus file push -q --mode 0755 - "$vm/usr/local/bin/agentcall"
# shellcheck disable=SC2016 # for the shell in the VM
in_vm bash -ec '
    [[ $(hostname) == bcp-* ]] || exit 1
    export DEBIAN_FRONTEND=noninteractive
    apt-get update -q >/dev/null && apt-get install -y -q openssl curl python3 busybox-static jq >/dev/null 2>&1
    cd /root
    openssl req -x509 -newkey ec -pkeyopt ec_paramgen_curve:P-256 -nodes -days 2 -subj /CN=repo.test -addext subjectAltName=DNS:repo.test \
        -keyout repo.key -out repo.crt 2>/dev/null
    cp repo.crt /usr/local/share/ca-certificates/repo.crt && update-ca-certificates >/dev/null 2>&1
    echo "127.0.0.1 repo.test" >>/etc/hosts
    cat >serve.py <<PY
import functools, http.server, ssl
http.server.SimpleHTTPRequestHandler.protocol_version = "HTTP/1.1" # apt of Debian 13 dislikes how Python ends a TLS connection
handler = functools.partial(http.server.SimpleHTTPRequestHandler, directory="/srv/repo")
server = http.server.ThreadingHTTPServer(("127.0.0.1", 9443), handler)
context = ssl.SSLContext(ssl.PROTOCOL_TLS_SERVER)
context.load_cert_chain("/root/repo.crt", "/root/repo.key")
server.socket = context.wrap_socket(server.socket, server_side=True)
server.serve_forever()
PY
    printf "[Service]\nExecStart=/usr/bin/python3 /root/serve.py\n" >/etc/systemd/system/repo.service
    systemctl start repo'
publish "$panel" "$work/llm-0.1.0.deb"
in_vm env BULWARKCP_REPO=https://repo.test:9443 BULWARKCP_KEY_FINGERPRINT="$fingerprint" sh /root/install.sh --yes --php=8.3 >"$work/install.log" 2>&1 ||
    { tail -n 5 "$work/install.log" >&2; exit 1; }
in_vm bash /root/packs_inside.sh first
publish "$work/llm-0.1.1.deb" "$work/llm-0.4.0.deb"
in_vm bash /root/packs_inside.sh updates
publish "$work/llm-0.2.0.deb"
in_vm bash /root/packs_inside.sh broken
in_vm bash /root/packs_inside.sh end
echo 'packs: OK'
