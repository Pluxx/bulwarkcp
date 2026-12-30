#!/usr/bin/env bash
# The one line of the README: install.sh through a pipe, with a release from a GitHub that this VM plays itself. 3 minutes.
#   test/vm/install_from_github.sh [vm] [package.deb]     default: the VM in RAM or, when memory is short, test; newest package in dist/
set -euo pipefail
root=$(cd "$(dirname "${BASH_SOURCE[0]}")/../.." && pwd)
name=${1:-$("$root/bin/vm" pick)}
package=${2:-$(find "$root/dist" -maxdepth 1 -name 'bulwarkcp_*_amd64.deb' -printf '%T@ %p\n' | sort -n | tail -1 | cut -d' ' -f2-)}
[[ -f $package ]] || { echo "no package; run: bin/dev task deb" >&2; exit 1; }
[[ $name =~ ^(test|test-ram|test-2604|test-debian|test-debian-ram|t[1-9])$ ]] || { echo "$name is not a test VM" >&2; exit 1; }
vm=bcp-$name
"$root/bin/vm" reset "$name" ready >/dev/null
incus file push --quiet "$package" "$vm/root/${package##*/}"
incus file push --quiet "$root/packaging/install.sh" "$vm/root/install.sh"
incus exec "$vm" --env "PACKAGE=${package##*/}" -- bash -s <<'VM'
set -euo pipefail
[[ $(hostname) == bcp-* ]] || exit 1
cd /root
fail() { echo "FAIL  $*" >&2; exit 1; }
version=$(dpkg-deb --field "$PACKAGE" Version)
repo=/root/github/Pluxx/bulwarkcp
latest=$repo/releases/latest/download tagged=$repo/releases/download/v$version
mkdir -p "$latest" "$tagged" "$repo/main/packaging"
cp install.sh "$repo/main/packaging/install.sh"
cp "$PACKAGE" "$latest/" && cp "$PACKAGE" "$tagged/"
echo pack >"$latest/bulwarkcp-pack-llm_0.1.0_amd64.deb"
(cd "$latest" && sha256sum -- * >SHA256SUMS && cp SHA256SUMS "$tagged/")

openssl req -x509 -newkey ec -pkeyopt ec_paramgen_curve:P-256 -nodes -days 2 -subj /CN=github.com \
    -addext subjectAltName=DNS:github.com,DNS:raw.githubusercontent.com -keyout tls.key -out tls.crt 2>/dev/null
cp tls.crt /usr/local/share/ca-certificates/github-test.crt && update-ca-certificates >/dev/null 2>&1
# In a network of its own, because the panel needs port 443 here.
ip netns add github
ip link add github0 type veth peer name eth0 netns github
ip addr add 203.0.113.1/30 dev github0 && ip link set github0 up
ip -n github addr add 203.0.113.2/30 dev eth0 && ip -n github link set eth0 up
echo '203.0.113.2 github.com raw.githubusercontent.com' >>/etc/hosts
cat >serve.py <<'PY'
import functools, http.server, ssl
server = http.server.ThreadingHTTPServer(("203.0.113.2", 443), functools.partial(http.server.SimpleHTTPRequestHandler, directory="/root/github"))
context = ssl.SSLContext(ssl.PROTOCOL_TLS_SERVER)
context.load_cert_chain("/root/tls.crt", "/root/tls.key")
server.socket = context.wrap_socket(server.socket, server_side=True)
server.serve_forever()
PY
systemd-run --quiet --unit=github-test --property=NetworkNamespacePath=/run/netns/github /usr/bin/python3 /root/serve.py
for _ in $(seq 50); do curl -fsS -o /dev/null https://github.com/ 2>/dev/null && break; sleep 0.1; done

line() { curl -fsSL https://raw.githubusercontent.com/Pluxx/bulwarkcp/main/packaging/install.sh | env "$@"; }
refused() { # what, expected message, command
    local what=$1 want=$2 out
    shift 2
    ! out=$("$@" 2>&1) || fail "$what: accepted"
    [[ $out == *"$want"* ]] || fail "$what: $(tail -3 <<<"$out")"
    ! dpkg -s bulwarkcp >/dev/null 2>&1 || fail "$what: installed all the same"
    echo "ok    $what"
}
refused 'a version that is none' 'must look like' line BULWARKCP_VERSION=../../x sh
refused 'a release that is missing' 'there is no release' line BULWARKCP_VERSION=9.9.9 sh
refused 'half a repository' 'plain https address' line BULWARKCP_KEY_FINGERPRINT=AB sh
printf x >>"$tagged/$PACKAGE"
refused 'a damaged package' 'is damaged' line "BULWARKCP_VERSION=$version" sh
head -c 6000 install.sh >half.sh
half() { sh <half.sh; }
refused 'half a script' '' half

line sh -s -- --yes --php=8.4 --auto-updates=false >install.log 2>&1 || { tail -20 install.log >&2; fail 'the line of the README'; }
[[ $(dpkg-query -W -f '${Version}' bulwarkcp) == "$version" ]] || fail 'another version is installed'
systemctl is-active --quiet bulwarkcp-api bulwarkcp-worker bulwarkcp-agent || fail 'the panel does not run'
[[ -z $(find /tmp -maxdepth 2 -name 'bulwarkcp_*.deb') ]] || fail 'the download is left'
echo "ok    the line of the README installs $version"
VM
